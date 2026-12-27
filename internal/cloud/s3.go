package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/layercache/layercache/internal/access"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"
)

// One budget across all projects in the process. Oversized S3 parts take the
// entire budget, so they run alone rather than making large caches unsupported.
const stagingBufferBudget = int64(256 << 20)

// R2 reserves 5 MiB below the S3 single-request ceiling. Multipart copy
// uses equally sized ranges except the final part and stays below 10,000 parts.
const singleObjectRequestLimit = 5<<30 - 5<<20
const copyPartBytes = 128 << 20
const maxCopyParts = 10_000

var stagingBuffers = semaphore.NewWeighted(stagingBufferBudget)

type s3BlobStore struct {
	client    *minio.Client
	bucket    string
	namespace string
	// Presigned URLs are issued only with the pool's static key. Chain or
	// temporary credentials could expire before the URL does.
	presign bool
}

func newS3BlobStore(ctx context.Context, config Config, namespace string) (*s3BlobStore, error) {
	endpoint, _ := url.Parse(config.S3Endpoint)
	var creds *credentials.Credentials
	if config.S3AccessKey != "" {
		creds = credentials.NewStaticV4(config.S3AccessKey, config.S3SecretKey, "")
	} else {
		creds = credentials.NewChainCredentials([]credentials.Provider{
			&credentials.EnvAWS{},
			&credentials.FileAWSCredentials{},
			&credentials.IAM{Region: config.S3Region},
		})
	}
	transport, err := minio.DefaultTransport(endpoint.Scheme == "https")
	if err != nil {
		return nil, err
	}
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	lookup := minio.BucketLookupAuto
	if config.S3PathStyle {
		lookup = minio.BucketLookupPath
	}
	client, err := minio.New(endpoint.Host, &minio.Options{
		Creds: creds, Secure: endpoint.Scheme == "https", Region: config.S3Region,
		BucketLookup: lookup, Transport: transport, MaxRetries: 3,
	})
	if err != nil {
		return nil, err
	}
	exists, err := client.BucketExists(ctx, config.S3Bucket)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errors.New("configured cloud S3 bucket does not exist")
	}
	return &s3BlobStore{
		client: client, bucket: config.S3Bucket, namespace: namespace, presign: config.S3AccessKey != "",
	}, nil
}

func (storage *s3BlobStore) PresignGet(ctx context.Context, key string, expires time.Duration) (*url.URL, error) {
	if !storage.presign {
		return nil, ErrDirectTransferUnavailable
	}
	return storage.client.PresignedGetObject(ctx, storage.bucket, key, expires, nil)
}

func (storage *s3BlobStore) PresignPut(
	ctx context.Context,
	key string,
	digest [32]byte,
	size int64,
	expires time.Duration,
) (*url.URL, http.Header, error) {
	if !storage.presign || size > singleObjectRequestLimit {
		return nil, nil, ErrDirectTransferUnavailable
	}
	// Both headers are signed: storage rejects any other body or length.
	header := http.Header{}
	header.Set("x-amz-checksum-sha256", base64.StdEncoding.EncodeToString(digest[:]))
	header.Set("Content-Length", strconv.FormatInt(size, 10))
	location, err := storage.client.PresignHeader(ctx, http.MethodPut, storage.bucket, key, expires, nil, header)
	if err != nil {
		return nil, nil, err
	}
	return location, header, nil
}

func (storage *s3BlobStore) Stage(
	ctx context.Context,
	key string,
	body io.Reader,
	maximum int64,
	mediaType string,
) (stagedBlob, error) {
	if maximum < 0 || maximum == int64(^uint64(0)>>1) {
		return stagedBlob{}, errors.New("invalid staged blob size limit")
	}
	// Unknown-length PutObject defaults to a 528 MiB part, even for tiny bodies.
	// Plan against admission instead, preserving S3's 5 TiB object ceiling.
	_, partSize, _, err := minio.OptimalPartInfo(max(16<<20, min(maximum+1, 5<<40)), 0)
	if err != nil {
		return stagedBlob{}, err
	}
	weight := min(partSize, stagingBufferBudget)
	if err := stagingBuffers.Acquire(ctx, weight); err != nil {
		return stagedBlob{}, err
	}
	defer stagingBuffers.Release(weight)
	hasher := sha256.New()
	input := &stagingInput{body: body}
	limited := &io.LimitedReader{R: input, N: maximum + 1}
	reader := io.TeeReader(limited, hasher)
	info, err := storage.client.PutObject(ctx, storage.bucket, key, reader, -1, minio.PutObjectOptions{
		ContentType: mediaType,
		PartSize:    uint64(partSize),
		UserMetadata: map[string]string{
			"layercache-namespace": storage.namespace,
			"layercache-state":     "staged",
		},
	})
	if input.terminalErr != nil {
		if err == nil {
			_ = storage.Delete(context.WithoutCancel(ctx), key)
		}
		return stagedBlob{}, input.terminalErr
	}
	if err != nil {
		return stagedBlob{}, err
	}
	if info.Size > maximum {
		_ = storage.Delete(context.WithoutCancel(ctx), key)
		return stagedBlob{}, ErrQuota
	}
	return stagedBlob{
		Key: key, Digest: hex.EncodeToString(hasher.Sum(nil)), Size: info.Size, MediaType: mediaType,
	}, nil
}

// The SDK accepts exact io.ErrUnexpectedEOF as a normal final multipart part.
// Wrap actual input failures and keep them across reads: io.ReadFull can discard
// an error returned alongside enough bytes to fill its buffer.
type stagingInput struct {
	body        io.Reader
	terminalErr error
}

func (input *stagingInput) Read(buffer []byte) (int, error) {
	if input.terminalErr != nil {
		return 0, input.terminalErr
	}
	count, err := input.body.Read(buffer)
	if err != nil && err != io.EOF {
		input.terminalErr = fmt.Errorf("read cloud staged input: %w", err)
		err = input.terminalErr
	}
	return count, err
}

func needsMultipartCopy(ctx context.Context, size int64) bool {
	if size > singleObjectRequestLimit {
		return true
	}
	// R2 can finish a whole Xcode archive copy after the 30s response
	// deadline, leaving a blob without a committed entry. Bound each copy
	// while keeping the existing publication deadline and project lock.
	if size <= copyPartBytes {
		return false
	}
	claims, ok := access.ClaimsFromContext(ctx)
	return ok && claims.Fleet != nil && claims.Integration == "turbo" && claims.Fleet.NativeKey != ""
}

func (storage *s3BlobStore) Commit(ctx context.Context, staged stagedBlob, destination string) error {
	// A copy can survive a lost reply or a PostgreSQL rollback. Publish its
	// revision atomically with the bytes, even for an identical digest/ETag.
	revision, err := randomToken("copy-")
	if err != nil {
		return err
	}
	metadata := map[string]string{
		"layercache-revision":  revision,
		"layercache-namespace": storage.namespace,
		"layercache-state":     "committed",
		"sha256":               staged.Digest,
		"size":                 strconv.FormatInt(staged.Size, 10),
	}
	if needsMultipartCopy(ctx, staged.Size) {
		return storage.commitMultipart(ctx, staged, destination, metadata)
	}
	_, err = storage.client.CopyObject(ctx, minio.CopyDestOptions{
		Bucket: storage.bucket, Object: destination, ReplaceMetadata: true,
		UserMetadata: metadata, ContentType: staged.MediaType,
	}, minio.CopySrcOptions{Bucket: storage.bucket, Object: staged.Key})
	return err
}

func (storage *s3BlobStore) commitMultipart(ctx context.Context, staged stagedBlob, destination string, metadata map[string]string) error {
	source, err := storage.client.StatObject(ctx, storage.bucket, staged.Key, minio.StatObjectOptions{})
	if err != nil {
		return err
	}
	if source.Size != staged.Size || source.ETag == "" {
		return ErrCorrupt
	}
	core := minio.Core{Client: storage.client}
	options := minio.PutObjectOptions{UserMetadata: metadata, ContentType: staged.MediaType}
	upload, err := core.NewMultipartUpload(ctx, storage.bucket, destination, options)
	if err != nil {
		return err
	}
	finished := false
	defer func() {
		if !finished {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			_ = core.AbortMultipartUpload(cleanup, storage.bucket, destination, upload)
		}
	}()
	partBytes := max(int64(copyPartBytes), (staged.Size+maxCopyParts-1)/maxCopyParts)
	parts := make([]minio.CompletePart, (staged.Size+partBytes-1)/partBytes)
	group, copies := errgroup.WithContext(ctx)
	group.SetLimit(4)
	for index := range parts {
		if copies.Err() != nil {
			break
		}
		group.Go(func() error {
			start := int64(index) * partBytes
			length := min(partBytes, staged.Size-start)
			part, err := core.CopyObjectPart(copies, storage.bucket, staged.Key, storage.bucket, destination, upload, index+1, start, length, nil)
			if err == nil {
				parts[index] = part
			}
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// R2 has no UploadPartCopy source precondition. The staging key is owned by
	// this upload, and we check its version again before making the copy visible.
	current, err := storage.client.StatObject(ctx, storage.bucket, staged.Key, minio.StatObjectOptions{})
	if err != nil {
		return err
	}
	if current.Size != source.Size || current.ETag != source.ETag {
		return ErrCorrupt
	}
	_, err = core.CompleteMultipartUpload(ctx, storage.bucket, destination, upload, parts, minio.PutObjectOptions{})
	finished = err == nil
	return err
}

const missingBlobRevision = "missing"

func (storage *s3BlobStore) Open(
	ctx context.Context,
	key string,
	expectedDigest string,
	expectedSize int64,
) (io.ReadCloser, string, error) {
	info, err := storage.Stat(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return nil, missingBlobRevision, ErrCorrupt
	}
	if err != nil {
		return nil, "", err
	}
	if info.Size != expectedSize || info.Digest != "" && info.Digest != expectedDigest {
		return nil, info.Revision, ErrCorrupt
	}
	object, err := storage.client.GetObject(ctx, storage.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, "", err
	}
	return &verifiedObject{
		body: object, hash: sha256.New(), expectedDigest: expectedDigest, expectedSize: expectedSize,
	}, info.Revision, nil
}

func (storage *s3BlobStore) Stat(ctx context.Context, key string) (blobInfo, error) {
	return storage.stat(ctx, key, false)
}

// StatChecksum also asks storage for the object's stored SHA-256 checksum.
// Backends that kept none report an empty SHA256.
func (storage *s3BlobStore) StatChecksum(ctx context.Context, key string) (blobInfo, error) {
	return storage.stat(ctx, key, true)
}

func (storage *s3BlobStore) stat(ctx context.Context, key string, checksum bool) (blobInfo, error) {
	options := minio.StatObjectOptions{}
	options.Checksum = checksum
	info, err := storage.client.StatObject(ctx, storage.bucket, key, options)
	if err != nil {
		if s3NotFound(err) {
			return blobInfo{}, ErrNotFound
		}
		return blobInfo{}, err
	}
	digest := info.Metadata.Get("X-Amz-Meta-Sha256")
	if digest == "" {
		digest = info.UserMetadata["sha256"]
	}
	result := blobInfo{Key: info.Key, Digest: digest, Size: info.Size, LastModified: info.LastModified.UTC()}
	revision := info.Metadata.Get("X-Amz-Meta-Layercache-Revision")
	if revision == "" {
		revision = info.UserMetadata["layercache-revision"]
	}
	// Include provider identity for archives created before revision metadata.
	result.Revision = fmt.Sprintf("object:%q:%q:%q:%d", revision, info.VersionID, info.ETag, info.LastModified.UnixNano())
	if checksum && info.ChecksumSHA256 != "" {
		decoded, err := base64.StdEncoding.DecodeString(info.ChecksumSHA256)
		if err != nil || len(decoded) != sha256.Size {
			// A multipart or otherwise composite checksum is not a digest of
			// the object; it proves nothing either way.
			return result, nil
		}
		result.SHA256 = hex.EncodeToString(decoded)
	}
	return result, nil
}

func (storage *s3BlobStore) Delete(ctx context.Context, key string) error {
	err := storage.client.RemoveObject(ctx, storage.bucket, key, minio.RemoveObjectOptions{})
	if s3NotFound(err) {
		return nil
	}
	return err
}

func (storage *s3BlobStore) List(ctx context.Context, prefix string) <-chan blobListResult {
	results := make(chan blobListResult)
	go func() {
		defer close(results)
		for object := range storage.client.ListObjects(ctx, storage.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
			result := blobListResult{Info: blobInfo{
				Key: object.Key, Size: object.Size, LastModified: object.LastModified.UTC(),
			}}
			if object.Err != nil {
				result.Err = object.Err
			}
			select {
			case results <- result:
			case <-ctx.Done():
				return
			}
		}
	}()
	return results
}

func s3NotFound(err error) bool {
	if err == nil {
		return false
	}
	response := minio.ToErrorResponse(err)
	return response.StatusCode == http.StatusNotFound || response.Code == "NoSuchKey" || response.Code == "NoSuchObject"
}

type verifiedObject struct {
	body           io.ReadCloser
	hash           hash.Hash
	expectedDigest string
	expectedSize   int64
	read           int64
}

func (object *verifiedObject) Read(buffer []byte) (int, error) {
	count, err := object.body.Read(buffer)
	if count > 0 {
		object.read += int64(count)
		_, _ = object.hash.Write(buffer[:count])
	}
	if err == io.EOF {
		actual := hex.EncodeToString(object.hash.Sum(nil))
		if object.read != object.expectedSize || !strings.EqualFold(actual, object.expectedDigest) {
			return count, ErrCorrupt
		}
	}
	return count, err
}

func (object *verifiedObject) Close() error {
	return object.body.Close()
}

func (object *verifiedObject) String() string {
	return fmt.Sprintf("verified S3 object (%d bytes read)", object.read)
}

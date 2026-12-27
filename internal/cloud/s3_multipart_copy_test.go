package cloud

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/layercache/layercache/internal/access"
	"github.com/minio/minio-go/v7"
)

func TestMultipartCopyScope(t *testing.T) {
	ctx := context.Background()
	xcode := access.WithClaims(ctx, access.Claims{Integration: "turbo", Fleet: &access.FleetScope{NativeKey: "archive"}})
	gradle := access.WithClaims(ctx, access.Claims{Integration: "gradle", Fleet: &access.FleetScope{}})
	turbo := access.WithClaims(ctx, access.Claims{Integration: "turbo"})
	if needsMultipartCopy(xcode, copyPartBytes) || !needsMultipartCopy(xcode, copyPartBytes+1) {
		t.Fatal("only split Fleet Xcode archives larger than a copy part")
	}
	for _, other := range []context.Context{ctx, gradle, turbo} {
		if needsMultipartCopy(other, singleObjectRequestLimit) || !needsMultipartCopy(other, singleObjectRequestLimit+1) {
			t.Fatal("non-Xcode copy threshold changed")
		}
	}
}

func TestCommitLargeS3ObjectCopiesRangesAndAbortsOnFailure(t *testing.T) {
	t.Run("above single request limit", func(t *testing.T) {
		checkMultipartCopy(t, context.Background(), 6_261_055_330)
	})
	t.Run("Fleet Xcode archive", func(t *testing.T) {
		ctx := access.WithClaims(context.Background(), access.Claims{
			Integration: "turbo", Fleet: &access.FleetScope{NativeKey: "archive"},
		})
		checkMultipartCopy(t, ctx, 1_836_328_709)
	})
}

func checkMultipartCopy(t *testing.T, ctx context.Context, size int64) {
	t.Helper()
	totalParts := int((size + copyPartBytes - 1) / copyPartBytes)
	const digest = "dcd3dd41d6d431675ca13a3bec85b49a101d2bfff929c86b5a6ddee9e479d3b07"
	for _, scenario := range []string{"success", "part failure", "source changed", "completion failure"} {
		t.Run(scenario, func(t *testing.T) {
			var copied, aborted, completed, inspected atomic.Int32
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query := r.URL.Query()
				switch {
				case r.Method == http.MethodHead && r.URL.Path == "/cache/":
				case r.Method == http.MethodHead && r.URL.Path == "/cache/staging":
					if inspected.Add(1) == 2 && copied.Load() != int32(totalParts) {
						t.Error("revalidated source before all ranges were copied")
					}
					w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
					w.Header().Set("ETag", `"source"`)
					if scenario == "source changed" && inspected.Load() == 2 {
						w.Header().Set("ETag", `"replacement"`)
					}
					w.Header().Set("Last-Modified", "Thu, 29 Oct 2026 10:00:00 GMT")
				case r.Method == http.MethodPost && query.Has("uploads"):
					if r.Header.Get("X-Amz-Meta-Layercache-Revision") == "" {
						t.Error("multipart initiation lost the object revision")
					}
					if r.Header.Get("X-Amz-Meta-Sha256") != digest || r.Header.Get("X-Amz-Meta-Size") != strconv.FormatInt(size, 10) || r.Header.Get("Content-Type") != "application/gzip" {
						t.Error("multipart initiation lost committed object metadata")
					}
					_, _ = io.WriteString(w, `<InitiateMultipartUploadResult><Bucket>cache</Bucket><Key>object</Key><UploadId>upload</UploadId></InitiateMultipartUploadResult>`)
				case r.Method == http.MethodPut && query.Get("uploadId") == "upload":
					part, err := strconv.Atoi(query.Get("partNumber"))
					if err != nil || part < 1 || part > totalParts {
						t.Error("invalid part number")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					start := int64(part-1) * copyPartBytes
					want := fmt.Sprintf("bytes=%d-%d", start, min(start+copyPartBytes, size)-1)
					if r.Header.Get("X-Amz-Copy-Source") != "cache/staging" || r.Header.Get("X-Amz-Copy-Source-Range") != want {
						t.Errorf("part %d did not use the expected object and range %s", part, want)
					}
					copied.Add(1)
					if scenario == "part failure" && part == 2 {
						w.WriteHeader(http.StatusBadRequest)
						_, _ = io.WriteString(w, `<Error><Code>InvalidRequest</Code></Error>`)
						return
					}
					_, _ = fmt.Fprintf(w, `<CopyPartResult><ETag>"part-%d"</ETag></CopyPartResult>`, part)
				case r.Method == http.MethodPost && query.Get("uploadId") == "upload":
					completed.Add(1)
					if copied.Load() != int32(totalParts) || inspected.Load() != 2 {
						t.Error("completed before all copies and source revalidation")
					}
					var body struct {
						Parts []minio.CompletePart `xml:"Part"`
					}
					if err := xml.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Parts) != totalParts {
						t.Errorf("invalid multipart completion: parts=%d, error=%v", len(body.Parts), err)
					}
					for i, part := range body.Parts {
						if part.PartNumber != i+1 || part.ETag != fmt.Sprintf(`"part-%d"`, i+1) {
							t.Errorf("out-of-order completion at %d: %+v", i, part)
						}
					}
					if scenario == "completion failure" {
						w.WriteHeader(http.StatusBadRequest)
						_, _ = io.WriteString(w, `<Error><Code>InvalidPart</Code></Error>`)
						return
					}
					_, _ = io.WriteString(w, `<CompleteMultipartUploadResult><Bucket>cache</Bucket><Key>object</Key><ETag>"complete"</ETag></CompleteMultipartUploadResult>`)
				case r.Method == http.MethodDelete && query.Get("uploadId") == "upload":
					aborted.Add(1)
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected S3 request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer endpoint.Close()
			storage, err := newS3BlobStore(ctx, Config{
				S3Endpoint: endpoint.URL, S3Bucket: "cache", S3Region: "us-east-1",
				S3AccessKey: "fixture", S3SecretKey: "fixture", S3PathStyle: true,
			}, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			err = storage.Commit(ctx, stagedBlob{Key: "staging", Digest: digest, MediaType: "application/gzip", Size: size}, "object")
			if scenario != "success" {
				var wantCompletionAttempts int32
				if scenario == "completion failure" {
					wantCompletionAttempts = 1
				}
				if err == nil || aborted.Load() != 1 || completed.Load() != wantCompletionAttempts {
					t.Fatalf("failed publication did not abort: copied=%d, aborted=%d, completed=%d, error=%v", copied.Load(), aborted.Load(), completed.Load(), err)
				}
			} else if err != nil || copied.Load() != int32(totalParts) || aborted.Load() != 0 || completed.Load() != 1 {
				t.Fatalf("large object did not publish: copied=%d, aborted=%d, completed=%d, error=%v", copied.Load(), aborted.Load(), completed.Load(), err)
			}
		})
	}
}

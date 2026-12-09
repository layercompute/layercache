package cloud

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/artifact"
)

type uploadVerificationGate struct {
	blobStore
	key               string
	entered, released chan struct{}
	once              sync.Once
}

func (gate *uploadVerificationGate) StatChecksum(ctx context.Context, key string) (blobInfo, error) {
	if key == gate.key {
		gate.once.Do(func() { close(gate.entered) })
		select {
		case <-gate.released:
		case <-ctx.Done():
			return blobInfo{}, ctx.Err()
		}
	}
	return gate.blobStore.StatChecksum(ctx, key)
}

type uploadDeleteFailure struct {
	blobStore
	key string
}

func (storage uploadDeleteFailure) Delete(ctx context.Context, key string) error {
	if key == storage.key {
		return errors.New("fixture staging delete failed")
	}
	return storage.blobStore.Delete(ctx, key)
}

type uploadCopyLostResponse struct{ blobStore }

func (storage uploadCopyLostResponse) Commit(ctx context.Context, staged stagedBlob, destination string) error {
	if err := storage.blobStore.Commit(ctx, staged, destination); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func uploadOwnershipReplica(t *testing.T, ctx context.Context, fixture *directFixture, application string) *Store {
	t.Helper()
	config := fixture.store.config
	location, err := url.Parse(config.PostgresURL)
	if err != nil {
		t.Fatal(err)
	}
	query := location.Query()
	query.Set("application_name", application)
	location.RawQuery = query.Encode()
	config.PostgresURL = location.String()
	replica, err := Open(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = replica.Close() })
	return replica
}

func stageOwnershipUpload(t *testing.T, ctx context.Context, store *Store, key artifact.Key, payload []byte) (DirectUpload, string) {
	t.Helper()
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	upload, err := store.BeginDirectUpload(ctx, key, digest, int64(len(payload)))
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := fetchURL(t, http.MethodPut, upload.URL.String(), upload.Header, payload); status != http.StatusOK {
		t.Fatalf("signed PUT = %d", status)
	}
	return upload, digest
}

func assertOwnedUploadBytes(t *testing.T, ctx context.Context, store *Store, key artifact.Key, payload []byte, digest string) {
	t.Helper()
	entry, body, err := store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	got, err := io.ReadAll(body)
	if err != nil || entry.Digest != digest || entry.Size != int64(len(payload)) || !bytes.Equal(got, payload) {
		t.Fatalf("restored %d bytes with digest %q, want %d bytes and digest %q: %v", len(got), entry.Digest, len(payload), digest, err)
	}
}

func TestDirectUploadPublicationSurvivesConcurrentExpiry(t *testing.T) {
	fixture := newDirectFixture(t, 1<<20)
	ctx, cancel := context.WithTimeout(fixture.as("github:writer", time.Hour), 20*time.Second)
	defer cancel()
	payload := []byte("the uploaded build output")
	upload, digest := stageOwnershipUpload(t, ctx, fixture.store, fixture.key, payload)
	application := "expiry-" + upload.Upload
	collector := uploadOwnershipReplica(t, ctx, fixture, application)
	gate := &uploadVerificationGate{
		blobStore: fixture.store.blobs, key: strings.TrimPrefix(upload.URL.Path, "/cache/"),
		entered: make(chan struct{}), released: make(chan struct{}),
	}
	fixture.store.blobs = gate
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate.released) }) }
	defer release()

	finalized := make(chan error, 1)
	go func() {
		entry, created, err := fixture.store.CommitDirectUpload(ctx, fixture.key, artifact.Metadata{}, upload.Upload)
		if err == nil && (!created || entry.Digest != digest || entry.Size != int64(len(payload))) {
			err = errors.New("finalization did not create an entry for the declared object")
		}
		finalized <- err
	}()
	select {
	case <-gate.entered:
	case err := <-finalized:
		t.Fatalf("finalization ended before checking the staged object: %v", err)
	case <-ctx.Done():
		t.Fatal("finalization did not reach staged object verification")
	}

	fixture.now.Store(upload.ExpiresAt.Add(directUploadCommitGrace + time.Second).UnixNano())
	swept := make(chan error, 1)
	go func() {
		_, err := collector.Maintain(ctx)
		swept <- err
	}()
	// An unprotected collector finishes while verification is paused. An owning
	// finalizer makes the competing replica wait in PostgreSQL. Observe one of
	// those outcomes before letting verification resume.
	sweepFinished := false
	for !sweepFinished {
		var waiting bool
		err := fixture.store.database.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE application_name = $1 AND wait_event_type = 'Lock'
			AND cardinality(pg_blocking_pids(pid)) > 0)`, application).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-swept:
			if err != nil {
				t.Fatalf("concurrent maintenance: %v", err)
			}
			sweepFinished = true
		case <-time.After(5 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("maintenance neither completed nor contended with finalization")
		}
	}
	release()
	if err := <-finalized; err != nil {
		t.Fatalf("finalization lost an upload it owned: %v", err)
	}
	if !sweepFinished {
		if err := <-swept; err != nil {
			t.Fatalf("concurrent maintenance: %v", err)
		}
	}
	assertOwnedUploadBytes(t, ctx, collector, fixture.key, payload, digest)
	if _, _, err := collector.CommitDirectUpload(ctx, fixture.key, artifact.Metadata{}, upload.Upload); !errors.Is(err, ErrNotFound) {
		t.Fatalf("completed upload accepted a second finalization: %v", err)
	}
}

func TestDirectUploadExpiryWinsBeforeFinalization(t *testing.T) {
	fixture := newDirectFixture(t, 1<<20)
	ctx, cancel := context.WithTimeout(fixture.as("github:writer", time.Hour), 20*time.Second)
	defer cancel()
	upload, _ := stageOwnershipUpload(t, ctx, fixture.store, fixture.key, []byte("expired build output"))
	collector := uploadOwnershipReplica(t, ctx, fixture, "expiry-"+upload.Upload)
	fixture.now.Store(upload.ExpiresAt.Add(directUploadCommitGrace + time.Second).UnixNano())
	if result, err := collector.Maintain(ctx); err != nil || result.ExpiredUploads != 1 {
		t.Fatalf("maintenance did not reclaim the expired upload: %+v, %v", result, err)
	}
	if _, _, err := fixture.store.CommitDirectUpload(ctx, fixture.key, artifact.Metadata{}, upload.Upload); !errors.Is(err, ErrNotFound) {
		t.Fatalf("late finalization = %v, want not found", err)
	}
	if _, err := collector.Head(ctx, fixture.key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("collector left a readable entry: %v", err)
	}
	if _, err := collector.blobs.Stat(ctx, strings.TrimPrefix(upload.URL.Path, "/cache/")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired staging object survived maintenance: %v", err)
	}
}

func TestDirectUploadCleanupRetriesAfterCommittedPublication(t *testing.T) {
	fixture := newDirectFixture(t, 1<<20)
	ctx, cancel := context.WithTimeout(fixture.as("github:writer", time.Hour), 20*time.Second)
	defer cancel()
	payload := []byte("published build output")
	upload, digest := stageOwnershipUpload(t, ctx, fixture.store, fixture.key, payload)
	key := strings.TrimPrefix(upload.URL.Path, "/cache/")
	fixture.store.blobs = uploadDeleteFailure{blobStore: fixture.store.blobs, key: key}
	if _, created, err := fixture.store.CommitDirectUpload(ctx, fixture.key, artifact.Metadata{}, upload.Upload); err != nil || !created {
		t.Fatalf("stage cleanup failure hid successful publication: created=%t, %v", created, err)
	}
	collector := uploadOwnershipReplica(t, ctx, fixture, "retry-"+upload.Upload)
	if _, err := collector.blobs.Stat(ctx, key); err != nil {
		t.Fatalf("failed cleanup did not leave the staging object in place: %v", err)
	}
	fixture.now.Store(upload.ExpiresAt.Add(directUploadCommitGrace + time.Second).UnixNano())
	if result, err := collector.Maintain(ctx); err != nil || result.ExpiredUploads != 1 {
		t.Fatalf("new replica could not retry the failed cleanup: %+v, %v", result, err)
	}
	if _, err := collector.blobs.Stat(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("staging object survived cleanup retry: %v", err)
	}
	assertOwnedUploadBytes(t, ctx, collector, fixture.key, payload, digest)
}

func TestDirectUploadInterruptedCopyIsCollectedAfterReopen(t *testing.T) {
	fixture := newDirectFixture(t, 1<<20)
	ctx, cancel := context.WithTimeout(fixture.as("github:writer", time.Hour), 20*time.Second)
	defer cancel()
	payload := []byte("interrupted build output")
	upload, digest := stageOwnershipUpload(t, ctx, fixture.store, fixture.key, payload)
	fixture.store.blobs = uploadCopyLostResponse{fixture.store.blobs}
	if _, created, err := fixture.store.CommitDirectUpload(ctx, fixture.key, artifact.Metadata{}, upload.Upload); err == nil || created {
		t.Fatalf("lost copy response acknowledged publication: created=%t, %v", created, err)
	}
	if err := fixture.store.Close(); err != nil {
		t.Fatal(err)
	}
	collector := uploadOwnershipReplica(t, ctx, fixture, "reopen-"+upload.Upload)
	if _, err := collector.Head(ctx, fixture.key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reopened replica can read an unacknowledged publication: %v", err)
	}
	objectKey := collector.blobKey(digest)
	if info, err := collector.blobs.Stat(ctx, objectKey); err != nil || info.Size != int64(len(payload)) {
		t.Fatalf("the storage copy did not finish: size=%d, %v", info.Size, err)
	}
	fixture.now.Add(int64(collector.config.BlobGrace + time.Second))
	if result, err := collector.Maintain(ctx); err != nil || result.DeletedBlobs != 1 {
		t.Fatalf("reopened replica did not collect the unreferenced copy: %+v, %v", result, err)
	}
	if _, err := collector.blobs.Stat(ctx, objectKey); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unreferenced copy survived its grace period: %v", err)
	}
	retryCtx, cancelRetry := context.WithTimeout(fixture.as("github:replacement-writer", time.Hour), 20*time.Second)
	defer cancelRetry()
	fresh, _ := stageOwnershipUpload(t, retryCtx, collector, fixture.key, payload)
	if _, created, err := collector.CommitDirectUpload(retryCtx, fixture.key, artifact.Metadata{}, fresh.Upload); err != nil || !created {
		t.Fatalf("independent finalization after collection: created=%t, %v", created, err)
	}
	assertOwnedUploadBytes(t, retryCtx, collector, fixture.key, payload, digest)
}

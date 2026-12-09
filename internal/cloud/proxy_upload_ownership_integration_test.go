package cloud

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/artifact"
)

type proxyStageHooks struct {
	blobStore
	beforeStage func()
	afterStage  func(string)
}

func (storage proxyStageHooks) Stage(ctx context.Context, key string, body io.Reader, maximum int64, mediaType string) (stagedBlob, error) {
	if storage.beforeStage != nil {
		storage.beforeStage()
	}
	staged, err := storage.blobStore.Stage(ctx, key, body, maximum, mediaType)
	if err == nil {
		storage.afterStage(key)
	}
	return staged, err
}

func TestProxiedUploadExpiredDuringStagingCannotPublish(t *testing.T) {
	for _, test := range []struct {
		name             string
		sweepBeforeWrite bool
	}{
		{name: "deadline passed before publication"},
		{name: "maintenance collected the upload before S3 finished", sweepBeforeWrite: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newDirectFixture(t, 1<<20)
			store := fixture.store
			ctx := context.Background()
			storage := store.blobs
			expire := func() { fixture.now.Add(int64(store.config.StageTTL + time.Second)) }
			var stagedKey string
			hooks := proxyStageHooks{blobStore: storage, afterStage: func(key string) {
				stagedKey = key
				if _, err := storage.Stat(ctx, key); err != nil {
					t.Fatalf("staging object did not reach S3: %v", err)
				}
				if !test.sweepBeforeWrite {
					expire()
				}
			}}
			if test.sweepBeforeWrite {
				hooks.beforeStage = func() {
					expire()
					swept, err := store.Maintain(ctx)
					if err != nil || swept.ExpiredUploads != 1 {
						t.Fatalf("maintenance collected %d expired uploads, want one: %v", swept.ExpiredUploads, err)
					}
				}
			}
			store.blobs = hooks
			_, created, err := store.Put(ctx, fixture.key, artifact.Metadata{}, strings.NewReader("expired cache output"))
			store.blobs = storage
			if created || !errors.Is(err, ErrNotFound) {
				t.Fatalf("expired Put = created %t, %v, want not found", created, err)
			}
			if stagedKey == "" {
				t.Fatal("expired upload never reached S3")
			}
			if _, err := storage.Stat(ctx, stagedKey); !errors.Is(err, ErrNotFound) {
				t.Fatalf("staging object after expired Put = %v, want not found", err)
			}
			_, body, err := store.Get(ctx, fixture.key)
			if body != nil {
				body.Close()
			}
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("Get after expired Put = %v, want not found", err)
			}

			const fresh = "fresh cache output"
			if _, created, err := store.Put(ctx, fixture.key, artifact.Metadata{}, strings.NewReader(fresh)); err != nil || !created {
				t.Fatalf("fresh Put = created %t, %v", created, err)
			}
			_, body, err = store.Get(ctx, fixture.key)
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()
			if got, err := io.ReadAll(body); err != nil || string(got) != fresh {
				t.Fatalf("restored %q, want %q: %v", got, fresh, err)
			}
		})
	}
}

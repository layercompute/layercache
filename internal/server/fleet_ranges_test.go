package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/access"
	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/cloud"
	"github.com/layercache/layercache/internal/config"
)

const rangePayload = "four sections with an uneven tail!"

type rangeFixture struct {
	cacheStore
	server       *Server
	entry        artifact.Entry
	opens, reads atomic.Int32
	retired      atomic.Int32
	retireErr    error
	retireHook   func(context.Context) error
	openErr      error
	revoked      atomic.Bool
	resume       chan struct{}
	payload      string
}

type gatedBody struct {
	ctx     context.Context
	fixture *rangeFixture
	*strings.Reader
}

func (b *gatedBody) Read(buf []byte) (int, error) {
	b.fixture.reads.Add(1)
	select {
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	case <-b.fixture.resume:
		return b.Reader.Read(buf)
	}
}

func (b *gatedBody) Close() error { return nil }

func (f *rangeFixture) Get(ctx context.Context, key artifact.Key) (artifact.Entry, io.ReadCloser, error) {
	f.opens.Add(1)
	if f.openErr != nil {
		return f.entry, nil, f.openErr
	}
	return f.entry, &gatedBody{ctx, f, strings.NewReader(f.payload)}, nil
}

func (f *rangeFixture) DeleteIfCurrent(ctx context.Context, entry artifact.Entry) error {
	if entry.Key != f.entry.Key || entry.Digest != f.entry.Digest || ctx.Err() != nil {
		return artifact.ErrNotFound
	}
	f.retired.Add(1)
	if f.retireHook != nil {
		return f.retireHook(ctx)
	}
	return f.retireErr
}

func (f *rangeFixture) Head(context.Context, artifact.Key) (artifact.Entry, error) {
	return f.entry, f.openErr
}

func newRangeFixture(t *testing.T) *rangeFixture {
	t.Helper()
	root := t.TempDir()
	local, err := artifact.Open(t.Context(), root, 1<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	k := artifact.Key{Project: "github.com/acme/phone", Compatibility: "xcr-derived-data-v1", Integration: "turbo"}
	k.Native, err = access.SnapshotNativeKey(k.Project, k.Compatibility, "xcr-derived-v1/"+strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	f := &rangeFixture{
		entry:  artifact.Entry{Key: k, Size: int64(len(rangePayload)), Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(rangePayload)))},
		resume: make(chan struct{}), payload: rangePayload,
	}
	f.server = &Server{
		config:     config.Config{Role: "team", DataDir: root, ProjectID: k.Project, LocalToken: strings.Repeat("x", 64)},
		cloudStore: &cloud.Store{}, localStore: local, store: f,
		fleetCurrent: func(context.Context, access.Claims) bool { return !f.revoked.Load() },
	}
	local.SetStagingReclaimer(f.server.fleetRanges.reclaimIdle)
	t.Cleanup(f.server.fleetRanges.reclaimIdle)
	return f
}

func (f *rangeFixture) request(t *testing.T, build, interval string) *http.Request {
	t.Helper()
	k := f.entry.Key
	// All requests in a group use the same signed capability.
	now := time.Now()
	token, err := access.MintCapabilityToken(f.server.config.LocalToken, access.Claims{
		Project: k.Project, RepositoryID: "123", SourceCommit: strings.Repeat("b", 40), Subject: "layerfleet:mobile",
		RunID: build, Integration: k.Integration, Compatibility: k.Compatibility,
		Fleet: &access.FleetScope{NativeKey: k.Native, Revision: "version1"}, Capabilities: []access.Capability{access.CapabilityRead}, ExpiresAt: now.Add(10 * time.Minute),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/v8/artifacts/"+k.Native, nil)
	r.SetPathValue("hash", k.Native)
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Range", interval)
	r.Header.Set("If-Match", `"`+f.entry.Digest+`"`)
	return r
}

func (f *rangeFixture) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.server.requireToken(http.HandlerFunc(f.server.turboArtifact)).ServeHTTP(w, r)
	return w
}

func (f *rangeFixture) start(r *http.Request) <-chan *httptest.ResponseRecorder {
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- f.serve(r) }()
	return result
}

func (f *rangeFixture) waitReaders(t *testing.T, n int) {
	t.Helper()
	for limit := time.Now().Add(5 * time.Second); time.Now().Before(limit); {
		pool := &f.server.fleetRanges
		pool.mu.Lock()
		count := 0
		for _, stage := range pool.active {
			count += stage.readers
		}
		pool.mu.Unlock()
		if count == n && f.reads.Load() > 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("did not reach %d readers", n)
}

func (f *rangeFixture) assertClean(t *testing.T) {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(f.server.config.DataDir, "staging"))
	if err != nil || len(files) != 0 || len(f.server.fleetRanges.active) != 0 {
		t.Fatal("range stage still retained after last reader", err)
	}
}

func TestFleetRangeSharedVerifiedRead(t *testing.T) {
	f := newRangeFixture(t)
	size := len(rangePayload)
	first := f.request(t, "b12345", "bytes=0-1")
	var pending [16]<-chan *httptest.ResponseRecorder
	for i := range pending {
		r := first.Clone(t.Context())
		r.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", size*i/len(pending), size*(i+1)/len(pending)-1))
		pending[i] = f.start(r)
	}
	f.waitReaders(t, len(pending))
	if got := f.serve(first).Code; got != 429 {
		t.Fatal("reader beyond advertised limit", got)
	}
	close(f.resume)
	var joined strings.Builder
	for i, result := range pending {
		w := <-result
		start, end := size*i/len(pending), size*(i+1)/len(pending)
		if w.Code != 206 || w.Header().Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", start, end-1, size) ||
			w.Header().Get("Content-Length") != strconv.Itoa(end-start) || w.Header().Get("ETag") != first.Header.Get("If-Match") ||
			w.Header().Get("x-layercache-digest") != "sha256:"+f.entry.Digest || w.Header().Get("Location") != "" {
			t.Fatalf("part %d: %d %v", i, w.Code, w.Header())
		}
		joined.Write(w.Body.Bytes())
	}
	if joined.String() != rangePayload || f.opens.Load() != 1 {
		t.Fatalf("joined %q, upstream GETs %d", joined.String(), f.opens.Load())
	}
	f.assertClean(t)
}

func TestFleetRangeCancellationAndIsolation(t *testing.T) {
	f := newRangeFixture(t)
	r := f.request(t, "b12345", "bytes=0-3")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := f.start(r.Clone(ctx))
	f.waitReaders(t, 1)
	other := f.start(r)
	secondCtx, stop := context.WithCancel(t.Context())
	defer stop()
	second := f.start(f.request(t, "b23456", "bytes=0-3").Clone(secondCtx))
	f.waitReaders(t, 3)
	if got := f.serve(f.request(t, "b34567", "bytes=0-3")).Code; got != 429 {
		t.Fatal("third stage", got)
	}
	stop()
	<-second
	cancel()
	<-first
	close(f.resume)
	if w := <-other; w.Code != 206 || w.Body.String() != rangePayload[:4] || f.opens.Load() != 2 {
		t.Fatalf("sibling %d, opens %d", w.Code, f.opens.Load())
	}
	f.assertClean(t)
}

func TestFleetRangeRequiresValidation(t *testing.T) {
	f := newRangeFixture(t)
	close(f.resume)
	for _, value := range []string{"bytes=2-1", "bytes=0-999", "bytes=-3", "bytes=3-", "bytes=0-1,4-5", "bytes=+1-2", "bytes=0-18446744073709551616"} {
		if w := f.serve(f.request(t, "b12345", value)); w.Code != 416 || w.Body.Len() != 0 {
			t.Fatalf("range %s returned %d", value, w.Code)
		}
	}
	for _, tag := range []string{"", "*", "`stale`", `W/"weak"`, `"stale"`} {
		r := f.request(t, "b12345", "bytes=0-2")
		r.Header.Set("If-Match", tag)
		if w := f.serve(r); w.Code != 412 || w.Body.Len() != 0 {
			t.Fatalf("tag %q returned %d", tag, w.Code)
		}
	}
	for _, field := range []string{"If-Match", "Range", "If-Range"} {
		r := f.request(t, "b12345", "bytes=0-1")
		r.Header.Add(field, "duplicate")
		if w := f.serve(r); w.Code < 400 || w.Body.Len() != 0 {
			t.Fatalf("ambiguous %s returned %d", field, w.Code)
		}
	}
	if f.reads.Load() != 0 {
		t.Fatal("invalid request triggered body read")
	}
	f.assertClean(t)
}

func TestFleetRangeRejectsCorruptOrRevokedStage(t *testing.T) {
	for _, mode := range []string{"corrupt open", "corrupt tail", "disconnected", "missing"} {
		t.Run(mode, func(t *testing.T) {
			f := newRangeFixture(t)
			switch mode {
			case "corrupt open":
				f.openErr = artifact.ErrCorrupt
			case "missing":
				f.openErr = artifact.ErrNotFound
			case "corrupt tail":
				f.payload = rangePayload[:len(rangePayload)-1] + "?"
			}
			r := f.request(t, "b12345", "bytes=0-1")
			pending := []<-chan *httptest.ResponseRecorder{f.start(r.Clone(t.Context()))}
			if f.openErr == nil {
				pending = append(pending, f.start(r.Clone(t.Context())))
				f.waitReaders(t, 2)
			}
			if mode == "disconnected" {
				f.revoked.Store(true)
			}
			close(f.resume)
			for _, done := range pending {
				if w := <-done; w.Code != 404 || w.Body.Len() != 0 {
					t.Fatalf("status %d bytes %d", w.Code, w.Body.Len())
				}
			}
			want := int32(0)
			if mode == "corrupt open" || mode == "corrupt tail" {
				want = 1
			}
			if got := f.retired.Load(); got != want {
				t.Fatalf("retirements = %d, want %d", got, want)
			}
			f.assertClean(t)
		})
	}
}

func TestFleetRangeRetirementSurvivesLastReaderCancellation(t *testing.T) {
	f := newRangeFixture(t)
	f.payload = rangePayload[:len(rangePayload)-1] + "?"
	r := f.request(t, "b12345", "bytes=0-1")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	release := make(chan struct{})
	var cleanup context.Context
	f.retireHook = func(ctx context.Context) error {
		cleanup = ctx
		close(entered)
		<-release
		return ctx.Err()
	}
	close(f.resume)
	done := f.start(r.Clone(ctx))
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("retirement did not start")
	}
	cancel()
	defer func() { close(release); <-done; f.assertClean(t) }()
	f.waitReaders(t, 0)
	deadline, bounded := cleanup.Deadline()
	if !bounded || time.Until(deadline) > 30*time.Second || cleanup.Err() != nil {
		t.Fatalf("retirement context after disconnect: deadline %v, error %v", deadline, cleanup.Err())
	}
}

func TestFleetRangeRetirementFailure(t *testing.T) {
	for _, tc := range []struct {
		name               string
		openErr, retireErr error
		status             int
	}{
		{"open timeout", artifact.ErrCorrupt, context.DeadlineExceeded, 503},
		{"tail timeout", nil, context.DeadlineExceeded, 503},
		{"already replaced", artifact.ErrCorrupt, artifact.ErrNotFound, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRangeFixture(t)
			f.payload = rangePayload[:len(rangePayload)-1] + "?"
			f.openErr, f.retireErr = tc.openErr, tc.retireErr
			close(f.resume)
			w := f.serve(f.request(t, "b12345", "bytes=0-1"))
			if w.Code != tc.status || w.Body.Len() != 0 || f.retired.Load() != 1 ||
				(w.Header().Get("Retry-After") != "") != (tc.status == 503) {
				t.Fatalf("status %d headers %v retirements %d", w.Code, w.Header(), f.retired.Load())
			}
			f.assertClean(t)
		})
	}
}

func TestFleetRangeHeadAdvertisesLargeArchivesOnly(t *testing.T) {
	f := newRangeFixture(t)
	for _, size := range []int64{320<<20 - 1, 320 << 20, 367_277_667, 417_466_397, 1 << 29, 947_336_168, 1 << 30, 1_836_344_618} {
		f.entry.Size = size
		r := f.request(t, "b12345", "bytes=0-1")
		r.Method = "HEAD"
		r.Header.Del("If-Match")
		r.Header.Del("Range")
		w := f.serve(r)
		advertised := w.Header().Get("Accept-Ranges") == "bytes" && w.Header().Get("ETag") == `"`+f.entry.Digest+`"`
		wantReaders := ""
		if size >= 320<<20 {
			wantReaders = "16"
		}
		if w.Header().Get("X-LayerCache-Range-Readers") != wantReaders {
			t.Fatalf("HEAD %d: unexpected range capacity %v", size, w.Header())
		}
		if w.Code != 200 || w.Body.Len() != 0 || advertised != (size >= 320<<20) ||
			w.Header().Get("x-layercache-digest") != "sha256:"+f.entry.Digest || f.opens.Load() != 0 {
			t.Fatalf("HEAD %d: %d %v", size, w.Code, w.Header())
		}
	}
}

func TestFleetRangeSequentialWindows(t *testing.T) {
	f := newRangeFixture(t)
	close(f.resume)
	r := f.request(t, "b12345", "bytes=0-0")
	for i := range len(rangePayload) {
		req := r.Clone(t.Context())
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", i, i))
		if w := f.serve(req); w.Code != 206 || w.Body.String() != rangePayload[i:i+1] {
			t.Fatalf("part %d: status %d, bytes %q", i, w.Code, w.Body.String())
		}
	}
	f.assertClean(t)
	if got := f.opens.Load(); got != 1 {
		t.Fatalf("separated ranges fetched the whole archive %d times", got)
	}
}

func TestFleetRangeIdleStage(t *testing.T) {
	for _, mode := range []string{"expiry", "pressure", "revoked", "changed digest"} {
		t.Run(mode, func(t *testing.T) {
			f := newRangeFixture(t)
			close(f.resume)
			r := f.request(t, "b12345", "bytes=0-0")
			if w := f.serve(r.Clone(t.Context())); w.Code != 206 {
				t.Fatal(w.Code)
			}
			p := &f.server.fleetRanges
			p.mu.Lock()
			var idle *time.Timer
			for _, stage := range p.active {
				idle = stage.idle
			}
			p.mu.Unlock()
			if idle == nil {
				t.Fatal("verified file not available between ranges")
			}
			switch mode {
			case "expiry", "revoked":
				if mode == "revoked" {
					f.revoked.Store(true)
					if w := f.serve(r); w.Code != 404 || w.Body.Len() != 0 {
						t.Fatalf("revoked status %d, bytes %d", w.Code, w.Body.Len())
					}
				}
				// Revocation can be rejected before the request joins the pool.
				p.mu.Lock()
				if len(p.active) > 0 {
					idle.Reset(0)
				}
				p.mu.Unlock()
				for limit := time.Now().Add(5 * time.Second); ; {
					p.mu.Lock()
					empty := len(p.active) == 0
					p.mu.Unlock()
					if empty {
						break
					}
					if time.Now().After(limit) {
						t.Fatal("idle stage did not expire")
					}
					time.Sleep(time.Millisecond)
				}
			case "pressure":
				other := f.request(t, "b23456", "bytes=0-0")
				if w := f.serve(other.Clone(t.Context())); w.Code != 206 {
					t.Fatal(w.Code)
				}
				if w := f.serve(f.request(t, "b34567", "bytes=0-3")); w.Code != 206 || f.opens.Load() != 3 {
					t.Fatalf("new grant status %d, opens %d", w.Code, f.opens.Load())
				}
				for _, req := range []*http.Request{r, other} {
					req.Header.Set("Range", "bytes=0-3")
					if w := f.serve(req); w.Code != 206 {
						t.Fatal(w.Code)
					}
				}
				if f.opens.Load() != 4 {
					t.Fatal("expected exactly one eviction", f.opens.Load())
				}
			case "changed digest":
				f.payload = strings.ToUpper(rangePayload)
				f.entry.Digest = fmt.Sprintf("%x", sha256.Sum256([]byte(f.payload)))
				r.Header.Set("If-Match", `"`+f.entry.Digest+`"`)
				r.Header.Set("Range", "bytes=0-3")
				if w := f.serve(r); w.Code != 206 || w.Body.String() != f.payload[:4] || f.opens.Load() != 2 {
					t.Fatalf("new version status %d, bytes %q, opens %d", w.Code, w.Body.String(), f.opens.Load())
				}
			}
			f.assertClean(t)
		})
	}
}

func TestFleetRangeIdleOldValidator(t *testing.T) {
	for _, mode := range []string{"evicted", "replaced", "public"} {
		t.Run(mode, func(t *testing.T) {
			f := newRangeFixture(t)
			close(f.resume)
			r := f.request(t, "b12345", "bytes=0-0")
			if w := f.serve(r.Clone(t.Context())); w.Code != 206 {
				t.Fatal(w.Code)
			}
			want := 404
			switch mode {
			case "evicted":
				f.openErr = artifact.ErrNotFound
			case "replaced":
				f.entry.Digest = strings.Repeat("b", 64)
				f.entry.CloudEntryID++
				want = 412
			case "public":
				f.entry.Metadata.Values = map[string]string{"origin": "public"}
			}
			r.Header.Set("Range", "bytes=1-4")
			if w := f.serve(r); w.Code != want || w.Body.Len() != 0 {
				t.Fatalf("old validator got %d and %d bytes, want %d", w.Code, w.Body.Len(), want)
			}
			f.assertClean(t)
		})
	}
}

func TestFleetRangeIdleStagingPressure(t *testing.T) {
	for _, mode := range []string{"restore", "upload"} {
		t.Run(mode, func(t *testing.T) {
			f := newRangeFixture(t)
			close(f.resume)
			store := f.server.localStore
			max := store.MaxBytes()
			full, err := store.ReserveVerificationStaging(max)
			if err != nil {
				t.Fatal(err)
			}
			defer full.Release()
			partial, err := store.ReserveUploadStaging(max - f.entry.Size)
			if err != nil {
				t.Fatal(err)
			}
			defer partial.Release()
			if w := f.serve(f.request(t, "b12345", "bytes=0-0")); w.Code != 206 {
				t.Fatal(w.Code)
			}
			if mode == "restore" {
				if w := f.serve(f.request(t, "b23456", "bytes=0-3")); w.Code != 206 || w.Body.String() != rangePayload[:4] {
					t.Fatalf("second grant with free slot got %d", w.Code)
				}
			} else {
				upload, err := store.ReserveUploadStaging(f.entry.Size)
				if err != nil {
					t.Fatal(err)
				}
				upload.Release()
			}
			f.assertClean(t)
		})
	}
}

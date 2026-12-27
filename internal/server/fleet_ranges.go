package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/layercache/layercache/internal/access"
	"github.com/layercache/layercache/internal/artifact"
)

// Each project can stage two active Fleet downloads. More readers share
// the same verified file, without multiplying upstream GETs or disk usage.
const fleetRangeReaders = 16
const fleetRangeIdle = 15 * time.Second

// Sharing requires the exact same authenticated grant, including its build
// and connection revision. Never retain the bearer in the pool.
type fleetRangeKey struct {
	key   artifact.Key
	grant [sha256.Size]byte
}

type fleetRangePool struct {
	mu     sync.Mutex
	active map[fleetRangeKey]*fleetRangeStage
}

type fleetRangeStage struct {
	readers int         // protected by the pool mutex
	idle    *time.Timer // non-nil only between successful batches, under the pool mutex
	done    bool        // final interval or failed reader, under the pool mutex
	cancel  context.CancelFunc
	opened  chan struct{} // publishes entry and openErr
	start   chan struct{} // at least one valid range needs the body
	ready   chan struct{} // publishes verified file, cleanup and err
	entry   artifact.Entry
	openErr error
	file    *os.File
	cleanup func()
	err     error
}

// An idle file is fully verified and has no users. Release its disk reservation
// before admitting another grant. Caller holds the pool mutex.
func (p *fleetRangePool) dropIdle(k fleetRangeKey, stage *fleetRangeStage) {
	stage.idle.Stop()
	stage.idle = nil
	delete(p.active, k)
	stage.cancel()
	stage.cleanup()
}

func (p *fleetRangePool) reclaimIdle() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, stage := range p.active {
		if stage.idle != nil {
			p.dropIdle(k, stage)
		}
	}
}

func (s *Server) joinFleetRange(k fleetRangeKey, claims access.Claims, match string) (*fleetRangeStage, func(bool)) {
	p := &s.fleetRanges
	p.mu.Lock()
	defer p.mu.Unlock()
	stage := p.active[k]
	var cached *fleetRangeStage
	if stage != nil && stage.idle != nil {
		if match != `"`+stage.entry.Digest+`"` {
			p.dropIdle(k, stage)
		} else {
			stage.idle.Stop()
			stage.idle = nil
			stage.cancel()
			cached = stage
			delete(p.active, k)
		}
		stage = nil
	}
	if stage == nil {
		if len(p.active) >= 2 {
			for key, other := range p.active {
				if other.idle != nil {
					p.dropIdle(key, other)
					break
				}
			}
			if len(p.active) >= 2 {
				return nil, nil
			}
		}
		if p.active == nil {
			p.active = make(map[fleetRangeKey]*fleetRangeStage)
		}
		deadline := time.Now().Add(2 * time.Minute)
		if claims.ExpiresAt.Before(deadline) {
			deadline = claims.ExpiresAt
		}
		ctx, cancel := context.WithDeadline(access.WithClaims(context.Background(), claims), deadline)
		stage = &fleetRangeStage{cancel: cancel, opened: make(chan struct{}), start: make(chan struct{}, 1), ready: make(chan struct{})}
		p.active[k] = stage
		go s.prepareFleetRange(ctx, k.key, stage, cached)
	} else if (stage.readers == 0 && stage.done) || stage.readers >= fleetRangeReaders {
		return nil, nil
	}
	stage.readers++
	return stage, func(more bool) {
		p.mu.Lock()
		stage.done = stage.done || !more
		stage.readers--
		last := stage.readers == 0
		if ttl := min(fleetRangeIdle, time.Until(claims.ExpiresAt)); last && !stage.done && ttl > 0 {
			// A buffered proxy can finish every response before the worker
			// requests its next intervals. Never refetch the whole object per batch.
			var timer *time.Timer
			timer = time.AfterFunc(ttl, func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				if stage.idle == timer {
					p.dropIdle(k, stage)
				}
			})
			stage.idle = timer
			p.mu.Unlock()
			return
		}
		if last {
			stage.done = true
		}
		p.mu.Unlock()
		if !last {
			return
		}
		// Keep the slot charged while the final reader joins the staging worker.
		stage.cancel()
		<-stage.ready
		if stage.cleanup != nil {
			stage.cleanup()
		}
		p.mu.Lock()
		delete(p.active, k)
		p.mu.Unlock()
	}
}

func (s *Server) prepareFleetRange(ctx context.Context, key artifact.Key, stage, cached *fleetRangeStage) {
	defer close(stage.ready)
	if cached != nil {
		// The prior body has closed and its read lease has ended. Share one
		// fresh metadata lookup across the next batch before exposing any bytes.
		current, err := s.store.Head(ctx, key)
		if err == nil && current.CloudEntryID == cached.entry.CloudEntryID &&
			current.Digest == cached.entry.Digest && current.Size == cached.entry.Size {
			stage.entry, stage.file, stage.cleanup = current, cached.file, cached.cleanup
			close(stage.opened)
			return
		}
		cached.cleanup()
		if err != nil && !errors.Is(err, artifact.ErrCorrupt) {
			stage.openErr = err
			close(stage.opened)
			return
		}
		// Replacements and suspect blobs use the normal conditional read
		// and corruption retirement path with a fresh publication identity.
	}
	entry, body, err := s.store.Get(ctx, key)
	if errors.Is(err, artifact.ErrCorrupt) {
		err = s.retireFleetRange(ctx, entry)
	}
	stage.entry, stage.openErr = entry, err
	close(stage.opened)
	if err != nil {
		return
	}
	defer func() {
		if err := body.Close(); stage.err == nil {
			stage.err = err
		}
		if errors.Is(stage.err, artifact.ErrCorrupt) {
			stage.err = s.retireFleetRange(ctx, entry)
		}
	}()
	select {
	case <-ctx.Done():
		stage.err = ctx.Err()
		return
	case <-stage.start:
	}
	stage.file, stage.cleanup, stage.err = s.stageVerifiedArtifactRead(ctx, entry, body)
	if errors.Is(stage.err, artifact.ErrQuota) {
		s.warnRefusedVerifiedRead(entry, stage.err)
	}
}

var errFleetRetirement = errors.New("Fleet archive retirement unavailable")

// Only the shared worker retires an entry. Never fall back to deleting by
// key, which could remove a replacement published while staging the body.
func (s *Server) retireFleetRange(ctx context.Context, entry artifact.Entry) error {
	store, ok := s.store.(interface {
		DeleteIfCurrent(context.Context, artifact.Entry) error
	})
	if !ok {
		return errFleetRetirement
	}
	// A concurrent multipart copy can hold the quota lock for many seconds.
	// Once corruption is proven, finish this bounded cleanup even if the
	// last reader cancels. The worker keeps its slot until cleanup returns.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := store.DeleteIfCurrent(cleanup, entry); err != nil && !errors.Is(err, artifact.ErrNotFound) {
		return errFleetRetirement
	}
	return artifact.ErrNotFound
}

func setFleetRangeHeaders(w http.ResponseWriter, entry artifact.Entry) {
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", `"`+entry.Digest+`"`)
}

// The Fleet reader requests one closed interval per connection. Never
// silently expand an invalid interval into a multi-gigabyte full response.
func fleetInterval(h http.Header, size int64) (int64, int64, bool) {
	values := h.Values("Range")
	if len(values) != 1 || len(h.Values("If-Range")) != 0 {
		return 0, 0, false
	}
	raw, ok := strings.CutPrefix(values[0], "bytes=")
	if !ok {
		return 0, 0, false
	}
	a, b, ok := strings.Cut(raw, "-")
	if !ok {
		return 0, 0, false
	}
	first, e1 := strconv.ParseUint(a, 10, 63)
	last, e2 := strconv.ParseUint(b, 10, 63)
	return int64(first), int64(last), e1 == nil && e2 == nil && first <= last && int64(last) < size
}

func (s *Server) getFleetRange(w http.ResponseWriter, r *http.Request, key artifact.Key, claims access.Claims) {
	ctx := r.Context()
	match := r.Header.Values("If-Match")
	if len(match) != 1 {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	k := fleetRangeKey{key: key, grant: sha256.Sum256([]byte(r.Header.Get("Authorization")))}
	stage, leave := s.joinFleetRange(k, claims, match[0])
	if stage == nil {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	more := false
	defer func() { leave(more) }()
	select {
	case <-ctx.Done():
		return
	case <-stage.opened:
	}
	if stage.openErr != nil {
		fleetRangeError(w, stage.openErr)
		return
	}
	entry := stage.entry
	if entry.Metadata.Values["origin"] == "public" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if match[0] != `"`+entry.Digest+`"` {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	first, last, ok := fleetInterval(r.Header, entry.Size)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", entry.Size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	select {
	case stage.start <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return
	case <-stage.ready:
	}
	if stage.err != nil {
		fleetRangeError(w, stage.err)
		return
	}
	// Membership can change while verifying the complete object.
	if ctx.Err() != nil || !time.Now().Before(claims.ExpiresAt) || !s.currentMembershipAllows(ctx, claims, access.CapabilityRead) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	length := last - first + 1
	setTurboHeaders(w, entry, s.config.Role)
	setFleetRangeHeaders(w, entry)
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, entry.Size))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.WriteHeader(http.StatusPartialContent)
	// A section is not a full Turbo hit. Only the worker sees reassembly.
	n, err := io.Copy(w, io.NewSectionReader(stage.file, first, length))
	// Fleet's work queue uses more intervals than concurrent readers. The
	// final interval ends the grace period even if earlier readers finish later.
	more = err == nil && n == length && ctx.Err() == nil && last < entry.Size-1 && length < entry.Size/fleetRangeReaders
}

func fleetRangeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errFleetRetirement):
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusServiceUnavailable)
	case errors.Is(err, artifact.ErrCorrupt), errors.Is(err, artifact.ErrNotFound):
		w.WriteHeader(http.StatusNotFound)
	case errors.Is(err, artifact.ErrQuota):
		w.Header().Set("x-layercache-degraded", "verification-staging-full")
		w.WriteHeader(http.StatusInsufficientStorage)
	default:
		w.WriteHeader(http.StatusInternalServerError)
	}
}

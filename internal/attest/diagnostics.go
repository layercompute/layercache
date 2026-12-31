package attest

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"time"
)

// These are the only evidence errors classified in operator logs. Never
// print the error itself, GitHub responses, credentials or job coordinates.
var (
	errInstallation   = errors.New("GitHub installation unavailable")
	errGitHubRead     = errors.New("GitHub attestation evidence unavailable")
	errGitHubResponse = errors.New("incomplete GitHub attestation evidence")
	errObservation    = errors.New("missing or expired full PR job observation")
	errInventory      = errors.New("incomplete PR job inventory")
	errJob            = errors.New("ineligible PR job")
	errMarker         = errors.New("missing or ambiguous full PR marker")
	errJobID          = errors.New("ambiguous test job")
	errRunnerLabels   = errors.New("job runner labels outside policy")
	errToolchain      = errors.New("toolchain digest mismatch")
	errStep           = errors.New("missing required test step")
	errMissingJob     = errors.New("required PR job missing")
)

func evidenceResult(err error) string {
	switch err {
	case errInstallation:
		return "installation"
	case errGitHubRead, errGitHubResponse, context.DeadlineExceeded, context.Canceled:
		return "github_read"
	case errObservation:
		return "observation_binding"
	case errInventory:
		return "inventory"
	case errJob:
		return "job_status"
	case errMarker:
		return "marker"
	case errJobID:
		return "job_id"
	case errRunnerLabels:
		return "runner_labels"
	case errToolchain:
		return "toolchain"
	case errStep:
		return "step"
	case errMissingJob:
		return "job_missing"
	default:
		return "run_evidence"
	}
}

type resolveTrace struct {
	start                       time.Time
	check, result               string
	oidc, evidence, load, store time.Duration
}

const diagnosticLimit = 64

type resolveSample struct {
	trace    resolveTrace
	deadline bool
	total    time.Duration
}

type resolveDiagnostics struct {
	logger  *log.Logger
	writer  sync.WaitGroup
	pending []resolveSample
	mu      sync.Mutex
	until   time.Time
	seen    map[diagnosticKey]bool
}

type diagnosticKey struct {
	check, result string
	deadline      bool
}

// At most one line per outcome per configured job per minute, with a
// hard cap even for a large policy. Do not retain arbitrary request labels.
func (d *resolveDiagnostics) report(t resolveTrace, deadline bool) {
	now := time.Now()
	k := diagnosticKey{t.check, t.result, deadline}
	d.mu.Lock()
	if !now.Before(d.until) {
		d.seen = make(map[diagnosticKey]bool)
		d.until = now.Add(time.Minute)
	}
	if len(d.seen) >= diagnosticLimit || d.seen[k] || len(d.pending) >= diagnosticLimit {
		d.mu.Unlock()
		return
	}
	d.seen[k] = true
	d.pending = append(d.pending, resolveSample{t, deadline, now.Sub(t.start)})
	if len(d.pending) == 1 {
		d.writer.Go(d.drain)
	}
	d.mu.Unlock()
}

// Keep the active write at the front of the queue. A blocked sink can
// retain one worker and at most one window of samples across any number
// of windows. The worker exits when idle. No write holds the queue lock.
func (d *resolveDiagnostics) drain() {
	d.mu.Lock()
	if d.logger == nil {
		d.logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	for len(d.pending) > 0 {
		s := d.pending[0]
		d.mu.Unlock()
		d.logger.Printf("check_attestation_resolve check=%.64q result=%s deadline=%t oidc_ms=%d evidence_ms=%d load_ms=%d store_ms=%d total_ms=%d",
			s.trace.check, s.trace.result, s.deadline, s.trace.oidc.Milliseconds(), s.trace.evidence.Milliseconds(), s.trace.load.Milliseconds(), s.trace.store.Milliseconds(), s.total.Milliseconds())
		d.mu.Lock()
		d.pending = d.pending[1:]
	}
	d.pending = nil
	d.mu.Unlock()
}

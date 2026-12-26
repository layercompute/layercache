package attest

import (
	"errors"
	"log"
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
	errToolchain      = errors.New("job labels or toolchain digest mismatch")
	errStep           = errors.New("missing required test step")
	errMissingJob     = errors.New("required PR job missing")
)

func evidenceResult(err error) string {
	switch err {
	case errInstallation:
		return "installation"
	case errGitHubRead, errGitHubResponse:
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

type resolveDiagnostics struct {
	mu    sync.Mutex
	until time.Time
	seen  map[diagnosticKey]bool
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
	if len(d.seen) >= 64 || d.seen[k] {
		d.mu.Unlock()
		return
	}
	d.seen[k] = true
	d.mu.Unlock()
	log.Printf("check_attestation_resolve check=%.64q result=%s deadline=%t oidc_ms=%d evidence_ms=%d load_ms=%d store_ms=%d total_ms=%d",
		t.check, t.result, deadline, t.oidc.Milliseconds(), t.evidence.Milliseconds(), t.load.Milliseconds(), t.store.Milliseconds(), now.Sub(t.start).Milliseconds())
}

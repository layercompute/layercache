package portal

import (
	"log"
	"os"
	"sync"
	"time"
)

// Only allowlisted fields can cross the asynchronous boundary. Never
// retain the request, claims, credentials, repository, keys or API errors.
type grantSample struct {
	integration, mode, result     string
	status                        int
	elapsed, installation, commit time.Duration
}

const grantSampleLimit = 64

// A single lazy process-wide writer cannot hold an HTTP slot or accumulate
// goroutines when stderr is blocked. A full queue drops the next sample.
var grantOutput = sync.OnceValue(func() chan<- grantSample {
	out := make(chan grantSample, grantSampleLimit)
	go func() {
		logger := log.New(os.Stderr, "", log.LstdFlags)
		for s := range out {
			logger.Printf("layerfleet_grant integration=%s mode=%s result=%s status=%d installation_ms=%d commit_ms=%d total_ms=%d",
				s.integration, s.mode, s.result, s.status, s.installation.Milliseconds(), s.commit.Milliseconds(), s.elapsed.Milliseconds())
		}
	}()
	return out
})

type grantDiagnostics struct {
	mu       sync.Mutex
	until    time.Time
	rejected bool
	count    int
	out      chan<- grantSample
}

func (d *grantDiagnostics) report(s grantSample) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	if !now.Before(d.until) {
		d.until, d.count, d.rejected = now.Add(time.Minute), 0, false
	}
	// A flood of invalid service credentials cannot exhaust the budget
	// for authenticated requests.
	if s.status == 401 {
		if d.rejected {
			return
		}
		d.rejected = true
	} else {
		if d.count >= grantSampleLimit {
			return
		}
		d.count++
	}
	if d.out == nil {
		d.out = grantOutput()
	}
	select {
	case d.out <- s:
	default:
	}
}

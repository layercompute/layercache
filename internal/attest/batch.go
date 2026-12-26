package attest

import (
	"context"
	"sync"
)

// Share only live GitHub reads. The batch owns its deadline so a slow
// upload or disconnected planner cannot cancel a sibling's evidence.
type evidenceBatches struct {
	mu     sync.Mutex
	active map[string]*evidenceBatch
}

type evidenceBatch struct {
	work    context.Context
	waiters int
	cancel  context.CancelFunc
	done    chan struct{}
	run     runEvidence
	err     error
}

func (b *evidenceBatches) read(ctx context.Context, key string, fetch func(context.Context) (runEvidence, error)) (runEvidence, error) {
	if err := ctx.Err(); err != nil {
		return runEvidence{}, err
	}
	b.mu.Lock()
	batch := b.active[key]
	if batch == nil || batch.work.Err() != nil {
		if b.active == nil {
			b.active = make(map[string]*evidenceBatch)
		}
		work, cancel := context.WithTimeout(context.Background(), resolutionBudget)
		batch = &evidenceBatch{work: work, cancel: cancel, done: make(chan struct{})}
		b.active[key] = batch
		go b.fetch(key, batch, fetch)
	}
	batch.waiters++
	b.mu.Unlock()

	// The provider may ignore cancellation. Wake on the shared deadline,
	// even for callers whose own deadlines are still seconds away.
	select {
	case <-ctx.Done():
	case <-batch.work.Done():
	case <-batch.done:
	}
	err := ctx.Err()
	if err == nil {
		select {
		case <-batch.done:
			return batch.run, batch.err
		default:
			err = batch.work.Err()
		}
	}
	b.mu.Lock()
	batch.waiters--
	last := batch.waiters == 0
	if last && b.active[key] == batch {
		delete(b.active, key)
		batch.cancel()
	}
	b.mu.Unlock()
	if last {
		// The HTTP handler has its own deadline. Keep the final worker's
		// admission slot until even a stuck transport has wound down.
		<-batch.done
	}
	return runEvidence{}, err
}

// Remove the batch before delivering results. A replacement for an expired
// or abandoned read can own the same key when the old transport returns.
func (b *evidenceBatches) fetch(key string, batch *evidenceBatch, read func(context.Context) (runEvidence, error)) {
	defer func() {
		if recover() != nil {
			batch.err = errGitHubRead
		}
		b.mu.Lock()
		if err := batch.work.Err(); err != nil {
			batch.err = err
		}
		if b.active[key] == batch {
			delete(b.active, key)
		}
		// Publish before canceling so normal completion cannot look
		// like a timeout to a caller selecting on both channels.
		close(batch.done)
		b.mu.Unlock()
		batch.cancel()
	}()
	batch.run, batch.err = read(batch.work)
}

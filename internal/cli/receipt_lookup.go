package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/layercache/layercache/internal/attest"
	"github.com/layercache/layercache/internal/remote"
)

// Only a complete, otherwise valid lookup can report a batch miss.
type receiptBatchMiss struct{}

func (receiptBatchMiss) Error() string { return remote.ErrMiss.Error() }
func (receiptBatchMiss) Unwrap() error { return remote.ErrMiss }
func (receiptBatchMiss) ExitCode() int { return 3 }

type receiptObservation struct {
	Key    string `json:"key"`
	Status string `json:"status"`
	AgeMS  *int64 `json:"ageMs,omitempty"`
}

func lookupReceipts(ctx context.Context, expects, trusts []string, maxAge time.Duration, observe bool, stdout io.Writer, now func() time.Time) error {
	if len(expects) == 0 || len(expects) > maxReceiptLookups || len(trusts) != len(expects) {
		return fmt.Errorf("expected 1 to %d matching --expect FILE and --trust FILE pairs", maxReceiptLookups)
	}
	if maxAge <= 0 || maxAge > attest.MaxTaskAge {
		return errors.New("invalid managed task freshness limit")
	}
	type lookup struct {
		verifier attest.TaskVerifier
		data     []byte
		err      error
	}
	items := make([]lookup, len(expects))
	keys := make([]string, len(items))
	names := make(map[string]bool)
	project := os.Getenv("TURBO_TEAM")
	var repository string
	for i, path := range expects {
		task, err := readReceiptTask(path)
		if err != nil {
			return err
		}
		if task.Project != project || (i > 0 && task.Repository != repository) {
			return errors.New("invalid managed task project or repository")
		}
		repository = task.Repository
		pin, err := readAttestation(trusts[i])
		if err != nil {
			return err
		}
		verifier, err := attest.NewTaskVerifier(pin, task)
		if err != nil {
			return err
		}
		if names[task.Task] || slices.Contains(keys[:i], verifier.Key()) {
			return errors.New("duplicate managed task or receipt key")
		}
		names[task.Task] = true
		items[i].verifier = verifier
		keys[i] = verifier.Key()
	}

	client, err := receiptClient()
	if err != nil {
		return err
	}
	reads, cancel := context.WithTimeout(ctx, receiptTimeout)
	defer cancel()
	start := now()
	var wg sync.WaitGroup
	for i, key := range keys {
		wg.Go(func() {
			items[i].data, items[i].err = fetchReceipt(reads, client, key, start, maxAge, observe)
		})
	}
	wg.Wait()

	// A slower sibling may have outlived an earlier response. Check every
	// available candidate at one instant before classifying any misses.
	at := now()
	missing := false
	rows := make([]receiptObservation, len(items))
	for i, item := range items {
		row := &rows[i]
		row.Key = keys[i]
		var completed time.Time
		err := item.err
		if err == nil {
			completed, err = item.verifier.Verify(item.data, at, maxAge)
		}
		switch {
		// Preserve the strict batch exit code for exhausted 404s. A single
		// lookup under a task lease must distinguish failed reads from misses.
		case errors.Is(err, remote.ErrMiss) || (!observe && len(items) > 1 && err == errDegradedReceipt):
			missing = true
			row.Status = "miss"
		case err != nil:
			if !observe {
				return err
			}
			row.Status = "unavailable"
		default:
			row.Status = "verified"
			age := at.Sub(completed).Milliseconds()
			row.AgeMS = &age
		}
	}
	if observe {
		if err := ctx.Err(); err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(struct {
			Observations []receiptObservation `json:"observations"`
		}{rows})
	}
	if err := reads.Err(); err != nil {
		return err
	}
	if len(keys) == 1 {
		if missing {
			return remote.ErrMiss
		}
		return json.NewEncoder(stdout).Encode(map[string]any{"verified": true, "key": keys[0]})
	}
	if missing {
		return receiptBatchMiss{}
	}
	return json.NewEncoder(stdout).Encode(struct {
		Verified bool     `json:"verified"`
		Keys     []string `json:"keys"`
	}{true, keys})
}

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/attest"
	"github.com/layercache/layercache/internal/remote"
)

func runReceipt(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "key" && args[0] != "verify" && args[0] != "lookup" && args[0] != "publish") {
		return errors.New("expected receipt key, verify, lookup or publish")
	}
	flags := flag.NewFlagSet("receipt "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	if args[0] == "lookup" {
		var expects, trusts stringList
		flags.Var(&expects, "expect", fmt.Sprintf("trusted planner task JSON (repeat with --trust for up to %d tasks)", maxReceiptLookups))
		flags.Var(&trusts, "trust", "independently pinned managed executor JSON for the corresponding --expect")
		observe := flags.Bool("observe", false, "report per-task status and verified age instead of a reuse verdict")
		maxAge := flags.Duration("max-age", defaultReceiptAge, "maximum time since task completion")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("receipt lookup takes no positional arguments")
		}
		return lookupReceipts(ctx, expects, trusts, *maxAge, *observe, stdout, time.Now)
	}
	expect := flags.String("expect", "", "trusted planner task JSON")
	var envelope, trust string
	var maxAge time.Duration
	if args[0] != "key" {
		age := defaultReceiptAge
		if args[0] == "verify" {
			age = attest.MaxTaskAge
		}
		flags.StringVar(&envelope, "envelope", "", "candidate DSSE receipt file")
		flags.StringVar(&trust, "trust", "", "independently pinned managed executor JSON")
		flags.DurationVar(&maxAge, "max-age", age, "maximum time since task completion")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || *expect == "" {
		return errors.New("expected --expect FILE and no positional arguments")
	}
	task, err := readReceiptTask(*expect)
	if err != nil {
		return err
	}
	key, err := task.Key()
	if err != nil {
		return err
	}
	if args[0] == "key" {
		_, err = fmt.Fprintln(stdout, key)
		return err
	}
	if trust == "" || envelope == "" {
		return errors.New("missing executor trust or receipt file")
	}
	pin, err := readAttestation(trust)
	if err != nil {
		return err
	}
	var client *remote.TurboClient
	if args[0] == "publish" {
		if os.Getenv("TURBO_TEAM") != task.Project || maxAge <= 0 || maxAge > attest.MaxTaskAge {
			return errors.New("invalid managed task project or freshness limit")
		}
		client, err = receiptClient()
		if err != nil {
			return err
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, receiptTimeout)
		defer cancel()
	}
	data, err := readAttestation(envelope)
	if err != nil {
		return err
	}
	completed, err := attest.VerifyTask(data, pin, task, time.Now(), maxAge)
	if err != nil {
		return err
	}
	if args[0] == "publish" {
		// Delayed retries must never occupy a newer completion slot.
		err = client.Put(ctx, receiptSlot(key, completed), artifact.Entry{Size: int64(len(data))}, bytes.NewReader(data))
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(map[string]any{"published": true, "key": key})
	}
	return json.NewEncoder(stdout).Encode(map[string]any{"verified": true, "key": key})
}

func readReceiptTask(path string) (attest.Task, error) {
	input, err := readAttestation(path)
	if err != nil {
		return attest.Task{}, err
	}
	return attest.ParseTask(input)
}

func receiptClient() (*remote.TurboClient, error) {
	client, err := remote.NewScopedTurboClient(os.Getenv("TURBO_API"), os.Getenv("TURBO_TOKEN"))
	if err != nil {
		return nil, errors.New("missing or invalid scoped Team transport")
	}
	return client, nil
}

const (
	defaultReceiptAge = 15 * time.Minute
	receiptTimeout    = 4 * time.Second
	maxReceiptLookups = 8
)

// Team entries are immutable. Never let an expired result occupy a key forever.
// A slot is a lookup hint only. The caller verifies the exact signed task and age.
const receiptInterval = 15 * time.Minute

func receiptSlot(key string, now time.Time) string {
	return fmt.Sprintf("lc-receipt-v1-%s-%d", key, now.Unix()/int64(receiptInterval/time.Second))
}

var errDegradedReceipt = errors.New("degraded receipt lookup")

func fetchReceipt(ctx context.Context, client *remote.TurboClient, key string, now time.Time, age time.Duration, observe bool) ([]byte, error) {
	oldest := now.Add(-age).Truncate(receiptInterval)
	absent := remote.ErrMiss
	for slot := now.Truncate(receiptInterval); !slot.Before(oldest); slot = slot.Add(-receiptInterval) {
		result, err := client.Get(ctx, receiptSlot(key, slot))
		if errors.Is(err, remote.ErrMiss) {
			if result.DegradedMiss {
				if observe {
					return nil, errDegradedReceipt
				}
				// Strict lookup may still verify an older receipt. A later
				// plain 404 cannot establish that the task was absent.
				absent = errDegradedReceipt
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		defer result.Body.Close()
		return io.ReadAll(io.LimitReader(result.Body, attest.MaxBytes+1))
	}
	return nil, absent
}

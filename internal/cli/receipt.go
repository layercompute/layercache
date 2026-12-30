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
	expect := flags.String("expect", "", "trusted planner task JSON")
	var envelope, trust string
	var maxAge time.Duration
	if args[0] != "key" {
		age := 15 * time.Minute
		if args[0] == "verify" {
			age = attest.MaxTaskAge
		}
		if args[0] != "lookup" {
			flags.StringVar(&envelope, "envelope", "", "candidate DSSE receipt file")
		}
		flags.StringVar(&trust, "trust", "", "independently pinned managed executor JSON")
		flags.DurationVar(&maxAge, "max-age", age, "maximum time since task completion")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || *expect == "" {
		return errors.New("expected --expect FILE and no positional arguments")
	}
	input, err := readAttestation(*expect)
	if err != nil {
		return err
	}
	task, err := attest.ParseTask(input)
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
	if trust == "" || (args[0] != "lookup" && envelope == "") {
		return errors.New("missing executor trust or receipt file")
	}
	pin, err := readAttestation(trust)
	if err != nil {
		return err
	}
	var client *remote.TurboClient
	if args[0] != "verify" {
		if os.Getenv("TURBO_TEAM") != task.Project || maxAge <= 0 || maxAge > attest.MaxTaskAge {
			return errors.New("invalid managed task project or freshness limit")
		}
		client, err = remote.NewScopedTurboClient(os.Getenv("TURBO_API"), os.Getenv("TURBO_TOKEN"))
		if err != nil {
			return errors.New("missing or invalid scoped Team transport")
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
	}
	var data []byte
	if args[0] == "lookup" {
		data, err = fetchReceipt(ctx, client, key, time.Now(), maxAge)
	} else {
		data, err = readAttestation(envelope)
	}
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

// Team entries are immutable. Never let an expired result occupy a key forever.
// A slot is a lookup hint only. The caller verifies the exact signed task and age.
const receiptInterval = 15 * time.Minute

func receiptSlot(key string, now time.Time) string {
	return fmt.Sprintf("lc-receipt-v1-%s-%d", key, now.Unix()/int64(receiptInterval/time.Second))
}

func fetchReceipt(ctx context.Context, client *remote.TurboClient, key string, now time.Time, age time.Duration) ([]byte, error) {
	oldest := now.Add(-age).Truncate(receiptInterval)
	for slot := now.Truncate(receiptInterval); !slot.Before(oldest); slot = slot.Add(-receiptInterval) {
		result, err := client.Get(ctx, receiptSlot(key, slot))
		if errors.Is(err, remote.ErrMiss) {
			continue
		}
		if err != nil {
			return nil, err
		}
		defer result.Body.Close()
		return io.ReadAll(io.LimitReader(result.Body, attest.MaxBytes+1))
	}
	return nil, remote.ErrMiss
}

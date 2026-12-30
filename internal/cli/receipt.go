package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/layercache/layercache/internal/attest"
)

func runReceipt(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "key" && args[0] != "verify") {
		return errors.New("expected receipt key or receipt verify")
	}
	flags := flag.NewFlagSet("receipt "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	expect := flags.String("expect", "", "trusted planner task JSON")
	var envelope, trust string
	var maxAge time.Duration
	if args[0] == "verify" {
		flags.StringVar(&envelope, "envelope", "", "candidate DSSE receipt file")
		flags.StringVar(&trust, "trust", "", "independently pinned managed executor JSON")
		flags.DurationVar(&maxAge, "max-age", attest.MaxTaskAge, "maximum time since task completion")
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
	if trust == "" || envelope == "" {
		return errors.New("receipt verify requires --trust FILE and --envelope FILE")
	}
	pin, err := readAttestation(trust)
	if err != nil {
		return err
	}
	data, err := readAttestation(envelope)
	if err != nil {
		return err
	}
	if err := attest.VerifyTask(data, pin, task, time.Now(), maxAge); err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(map[string]any{"verified": true, "key": key})
}

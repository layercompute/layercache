package cli

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/layercache/layercache/internal/attest"
)

func runAttest(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "key" && args[0] != "verify") {
		return errors.New("expected attest key or attest verify")
	}
	flags := flag.NewFlagSet("attest "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	file := flags.String("expect", "", "trusted CI check identity JSON")
	var envelope, encoded string
	var maxAge time.Duration
	if args[0] == "verify" {
		flags.StringVar(&envelope, "envelope", "", "signed DSSE envelope file")
		flags.StringVar(&encoded, "public-key", "", "pinned Ed25519 public key (standard base64)")
		flags.DurationVar(&maxAge, "max-age", attest.MaxAge, "maximum time since job completion")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || *file == "" {
		return errors.New("expected --expect FILE and no positional arguments")
	}
	input, err := readAttestation(*file)
	if err != nil {
		return err
	}
	expected, err := attest.ParseExpected(input)
	if err != nil {
		return err
	}
	key, err := expected.Key()
	if err != nil {
		return err
	}
	if args[0] == "key" {
		_, err = fmt.Fprintln(stdout, key)
		return err
	}
	public, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(public) != 32 || envelope == "" {
		return errors.New("verify requires --envelope FILE and --public-key BASE64")
	}
	data, err := readAttestation(envelope)
	if err != nil {
		return err
	}
	p, err := attest.Verify(data, public, expected, time.Now(), maxAge)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(map[string]any{"verified": true, "key": key, "predicate": p})
}

func readAttestation(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, attest.MaxBytes+1))
}

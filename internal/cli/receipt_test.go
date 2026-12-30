package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReceiptCommands(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	expected := write("expected.json", `{
	  "project":"github.com/ziahamza/phone-app","repository":"relayphone/relay",
	  "task":"@phone-app/mobile#test:workflow:shared","platform":"linux-amd64",
	  "command":["pnpm","--dir","apps/mobile","run","test:workflow:shared"],
	  "inputsSha256":"`+strings.Repeat("a", 64)+`","dependenciesSha256":"`+strings.Repeat("b", 64)+`",
	  "toolchainSha256":"`+strings.Repeat("c", 64)+`","policySha256":"`+strings.Repeat("d", 64)+`"
	}`)
	var out bytes.Buffer
	if err := Run(t.Context(), []string{"receipt", "key", "--expect", expected}, &out, io.Discard); err != nil ||
		out.String() != "307eaf46c81b63086a42ef61eae7b4b5cd04361fd18460e9c120baa5f17a0ce9\n" {
		t.Fatal(err, out.String())
	}
	local := write("pass.json", `{"passed":true}`)
	for _, args := range [][]string{
		{"receipt", "sign"}, {"receipt", "key", "--expect", local},
		{"receipt", "verify", "--expect", expected, "--envelope", local},
		{"receipt", "verify", "--expect", expected, "--envelope", local, "--public-key", "developer-key"},
		{"receipt", "verify", "--expect", expected, "--envelope", local, "--trust", local},
	} {
		out.Reset()
		if err := Run(t.Context(), args, &out, io.Discard); err == nil || out.Len() != 0 {
			t.Errorf("expected no verdict for %v", args)
		}
	}
}

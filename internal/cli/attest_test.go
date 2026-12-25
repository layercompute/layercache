package cli

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/attest"
)

func TestAttestCommands(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, v any) string {
		t.Helper()
		path := filepath.Join(dir, name)
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	e := attest.Expected{Project: "github.com/ziahamza/phone-app", Repository: "relayphone/relay", RepositoryID: "1367664458",
		BaseSHA: strings.Repeat("a", 40), TreeSHA: strings.Repeat("b", 40), MergeSHA: strings.Repeat("c", 40),
		Check: "fallow", Scope: "full-pull-request", WorkflowSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("name: Check\n"))),
		ToolchainSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("tools"))), PolicySHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("policy"))),
		RunID: "1234567", RunAttempt: "1", CheckRunID: "7654321"}
	expect := write("expected.json", e)
	const key = "06e1022e8a6b6faf0a82802c4d9e1ba007d31e304883b13590761a48d6f2a185"
	var out bytes.Buffer
	if err := Run(t.Context(), []string{"attest", "key", "--expect", expect}, &out, io.Discard); err != nil || out.String() != key+"\n" {
		t.Fatal(err, out.String())
	}
	// Assemble the signed vector independently of the registry implementation.
	now := time.Now().UTC().Truncate(time.Second)
	body, err := json.Marshal(map[string]any{
		"_type": "https://in-toto.io/Statement/v1", "predicateType": "https://layercache.com/attestations/ci-check/v1",
		"subject":   []any{map[string]any{"name": e.Repository, "digest": map[string]string{"sha256": key}}},
		"predicate": attest.Predicate{Expected: e, Result: "success", CompletedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)},
	})
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const media = "application/vnd.in-toto+json"
	pae := fmt.Sprintf("DSSEv1 %d %s %d %s", len(media), media, len(body), body)
	b64 := base64.StdEncoding.EncodeToString
	env := write("receipt.json", map[string]any{"payloadType": media, "payload": b64(body), "signatures": []any{map[string]string{
		"keyid": fmt.Sprintf("sha256:%x", sha256.Sum256(pub)), "sig": b64(ed25519.Sign(priv, []byte(pae)))}}})
	args := []string{"attest", "verify", "--expect", expect, "--envelope", env, "--public-key", b64(pub)}
	out.Reset()
	var verdict struct {
		Verified bool
		Key      string
	}
	if err := Run(t.Context(), args, &out, io.Discard); err != nil || json.Unmarshal(out.Bytes(), &verdict) != nil || !verdict.Verified || verdict.Key != key {
		t.Fatal(err, out.String())
	}
	for _, fail := range [][]string{append(args, "--max-age", "1s"), args[:6], {"attest", "sign"}, {"attest", "verify", "--expect", expect, "--envelope", expect, "--public-key", b64(pub)}} {
		out.Reset()
		if err := Run(t.Context(), fail, &out, io.Discard); err == nil || out.Len() != 0 {
			t.Fatal("failure did not fail closed")
		}
	}
}

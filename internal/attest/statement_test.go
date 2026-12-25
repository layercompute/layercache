package attest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/publictrust"
)

const workflow = "name: Check\n"

func example() Expected {
	return Expected{Project: "github.com/ziahamza/phone-app", Repository: "relayphone/relay", RepositoryID: "1367664458",
		BaseSHA: strings.Repeat("a", 40), TreeSHA: strings.Repeat("b", 40), MergeSHA: strings.Repeat("c", 40),
		Check: "fallow", Scope: "full-pull-request", WorkflowSHA256: hash([]byte(workflow)), ToolchainSHA256: relayToolchain, PolicySHA256: relayPolicy,
		RunID: "1234567", RunAttempt: "1", CheckRunID: "7654321"}
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAttestationFixture(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	e := example()
	now := time.Now().UTC().Truncate(time.Second)
	tools, workflowBytes := fixtureTools(), workflow
	if input := os.Getenv("LAYERCACHE_ATTEST_FIXTURE_INPUT"); input != "" {
		read := func(name string) []byte {
			data, err := os.ReadFile(filepath.Join(input, name))
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		e, err = ParseExpected(read("expected.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := decode(read("toolchain.json"), &tools); err != nil {
			t.Fatal(err)
		}
		for i, file := range fixtureTools().Files {
			if tools.Files[i][0] != file[0] {
				t.Fatalf("expected file %s at position %d", file[0], i)
			}
		}
		workflowBytes = string(read("check.yml"))
		stamp, err := os.ReadFile(filepath.Join(input, "completedAt.txt"))
		if err == nil {
			completed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(stamp)))
			if err != nil {
				t.Fatal(err)
			}
			now = completed.UTC().Add(time.Minute)
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	sign := func(p Predicate) []byte {
		data, err := encode(priv, p)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	p := Predicate{e, "success", now.Add(-time.Minute), now.Add(MaxAge - time.Minute)}
	valid, response, config := httpFixture(t, e, p.CompletedAt, pub, priv, tools, workflowBytes)
	if !bytes.Equal(valid, sign(p)) {
		t.Fatal("HTTP receipt differed from expected statement")
	}
	if got, err := Verify(valid, pub, e, now, MaxAge); err != nil || got != p {
		t.Fatalf("positive fixture: %v", err)
	}
	var env publictrust.Envelope
	if err := json.Unmarshal(valid, &env); err != nil {
		t.Fatal(err)
	}
	env.Signatures = append(env.Signatures, env.Signatures[0])
	two := marshal(t, env)
	expired := sign(Predicate{e, "success", now.Add(-MaxAge), now})
	changed := p
	changed.TreeSHA = strings.Repeat("e", 40)
	if changed.TreeSHA == e.TreeSHA {
		changed.TreeSHA = strings.Repeat("f", 40)
	}
	mismatch := sign(changed)
	for name, b := range map[string][]byte{"two signatures": two, "expired": expired, "tree": mismatch,
		"ordinary cache": []byte(`{"passed":true}`), "trailing": append(bytes.Clone(valid), '0'), "oversized": make([]byte, MaxBytes+1),
		"future":   sign(Predicate{e, "success", now.Add(time.Minute), now.Add(time.Hour)}),
		"failure":  sign(Predicate{e, "failure", now, now.Add(time.Hour)}),
		"overlong": sign(Predicate{e, "success", now, now.Add(MaxAge + time.Second)})} {
		t.Run(name, func(t *testing.T) {
			if _, err := Verify(b, pub, e, now, MaxAge); err == nil {
				t.Fatal("unexpected pass")
			}
		})
	}
	if _, err := Verify(valid, other, e, now, MaxAge); err == nil {
		t.Fatal("accepted wrong key")
	}
	if _, err := Verify(valid, pub, e, now, time.Minute); err == nil {
		t.Fatal("accepted stale result")
	}
	key, err := e.Key()
	if err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("LAYERCACHE_ATTEST_FIXTURE_DIR"); dir != "" {
		// Export only synthetic test vectors. No private key leaves the test.
		for name, data := range map[string][]byte{"expected.json": marshal(t, e), "receipt.json": valid, "response.json": response, "config.json": config, "expired.json": expired, "changed.json": mismatch, "two-signatures.json": two,
			"public-key.txt": []byte(base64.StdEncoding.EncodeToString(pub)), "wrong-key.txt": []byte(base64.StdEncoding.EncodeToString(other)), "key.txt": []byte(key), "now.txt": []byte(now.Format(time.RFC3339Nano))} {
			f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.Write(data)
			if closeErr := f.Close(); err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
		}
	}
}

func TestExpectedInputs(t *testing.T) {
	raw := string(marshal(t, example()))
	for name, value := range map[string]string{
		"duplicate":       `{"check":"other",` + raw[1:],
		"alias":           strings.Replace(raw, `"runId"`, `"RunID"`, 1),
		"missing":         strings.Replace(raw, `"runAttempt":"1",`, "", 1),
		"verdict":         `{"passed":true,` + raw[1:],
		"invalid digest":  strings.Replace(raw, example().TreeSHA, "abc", 1),
		"ambiguous key":   strings.Replace(raw, "fallow", `fallow\u0000`, 1),
		"noncanonical id": strings.Replace(raw, `"1"`, `"01"`, 1),
		"suffix":          raw + "{}",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseExpected([]byte(value)); err == nil {
				t.Fatal("accepted invalid identity")
			}
		})
	}
}

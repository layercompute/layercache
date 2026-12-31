package cli

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/attest"
	"github.com/layercache/layercache/internal/publictrust"
)

type receiptFixture struct {
	key, expected, pin, file string
	data                     []byte
}

func receiptTask(name string) attest.Task {
	hash := strings.Repeat("a", 64)
	return attest.Task{Project: "example/team", Repository: "example/project", Task: name, Command: []string{"test"}, InputsSHA256: hash, DependenciesSHA256: hash, Platform: "linux-amd64", ToolchainSHA256: hash, PolicySHA256: hash}
}

func signedReceipt(t *testing.T, task attest.Task, completed, expires time.Time) receiptFixture {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	encode := func(v any) []byte {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	key, err := task.Key()
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString
	pin := write("pin", encode(map[string]string{"project": task.Project, "repository": task.Repository, "task": task.Task, "executor": "worker", "publicKey": b64(pub)}))
	expected := write("plan", encode(task))
	body := encode(map[string]any{
		"_type": "https://in-toto.io/Statement/v1", "predicateType": attest.TaskPredicateType,
		"subject": []any{map[string]any{"name": task.Repository, "digest": map[string]string{"sha256": key}}},
		"predicate": struct {
			attest.Task
			Executor  string    `json:"executor"`
			Result    string    `json:"result"`
			Completed time.Time `json:"completedAt"`
			Expires   time.Time `json:"expiresAt"`
		}{task, "worker", "success", completed, expires},
	})
	const typ = "application/vnd.in-toto+json"
	sig := ed25519.Sign(priv, publictrust.PreAuthEncoding(typ, body))
	data := encode(publictrust.Envelope{PayloadType: typ, Payload: b64(body), Signatures: []publictrust.Signature{{KeyID: fmt.Sprintf("sha256:%x", sha256.Sum256(pub)), Sig: b64(sig)}}})
	return receiptFixture{key, expected, pin, write("envelope", data), data}
}

func TestReceiptTeamRoundTrip(t *testing.T) {
	task := receiptTask("shared")
	now := time.Now().UTC().Truncate(time.Second)
	// Model a retry across a slot boundary, regardless of wall clock.
	completed := now.Truncate(receiptInterval).Add(-time.Second)
	fixture := signedReceipt(t, task, completed, now.Add(time.Minute))
	key, data := fixture.key, fixture.data
	var requests atomic.Int32
	var mode atomic.Value
	mode.Store("miss")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer fixture" || !strings.HasPrefix(r.URL.Path, "/v8/artifacts/lc-receipt-v1-"+key+"-") {
			t.Error("wrong request")
			w.WriteHeader(403)
			return
		}
		switch mode.Load() {
		case "publish":
			if r.URL.Path != "/v8/artifacts/"+receiptSlot(key, completed) {
				t.Error("retry occupied a newer completion slot")
			}
			b, e := io.ReadAll(r.Body)
			if e != nil || !bytes.Equal(b, data) || r.Method != "PUT" {
				t.Error("invalid publication")
			}
			w.WriteHeader(201)
		case "previous":
			if count == 1 {
				w.WriteHeader(404)
				return
			}
			w.Write(data)
		case "bad":
			w.Write([]byte(`{"passed":true}`))
		case "oversized":
			w.Write(append(data, bytes.Repeat([]byte(" "), attest.MaxBytes)...))
		case "forbidden":
			w.WriteHeader(403)
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	t.Setenv("TURBO_API", server.URL)
	t.Setenv("TURBO_TOKEN", "fixture")
	t.Setenv("TURBO_TEAM", task.Project)
	check := func(scenario, verb string, ok bool, want int32, extra ...string) {
		t.Helper()
		requests.Store(0)
		mode.Store(scenario)
		var out bytes.Buffer
		args := append([]string{"receipt", verb, "--trust", fixture.pin, "--expect", fixture.expected}, extra...)
		err := Run(t.Context(), args, &out, io.Discard)
		if (err == nil) != ok || requests.Load() != want || (!ok && out.Len() != 0) || (ok && !strings.Contains(out.String(), key)) {
			t.Fatalf("%s: %v requests=%d stdout=%s", scenario, err, requests.Load(), out.String())
		}
		if verb == "lookup" && ((ok && out.String() != `{"key":"`+key+`","verified":true}`+"\n") || (!ok && ExitCode(err) != 1)) {
			t.Fatalf("single lookup contract changed: %v stdout=%s", err, out.String())
		}
	}
	check("publish", "publish", true, 1, "--envelope", fixture.file, "--max-age", "30m")
	check("bad", "publish", false, 0, "--envelope", fixture.expected)
	check("previous", "lookup", true, 2, "--max-age", "30m")
	check("miss", "lookup", false, 2)
	for _, scenario := range []string{"bad", "oversized", "forbidden"} {
		check(scenario, "lookup", false, 1)
	}
	check("previous", "lookup", false, 0, "--max-age", "2h")
	t.Setenv("TURBO_TEAM", "another")
	check("previous", "lookup", false, 0)
}

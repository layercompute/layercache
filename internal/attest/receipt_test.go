package attest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/publictrust"
)

func mobileTask() Task {
	return Task{
		Project: "github.com/ziahamza/phone-app", Repository: "relayphone/relay", Task: "@phone-app/mobile#test:workflow:shared",
		Command:      []string{"pnpm", "--dir", "apps/mobile", "run", "test:workflow:shared"},
		InputsSHA256: strings.Repeat("a", 64), DependenciesSHA256: strings.Repeat("b", 64),
		ToolchainSHA256: strings.Repeat("c", 64), Platform: "linux-amd64", PolicySHA256: strings.Repeat("d", 64),
	}
}

func TestManagedTaskKey(t *testing.T) {
	task := mobileTask()
	key, err := task.Key()
	// Independently computed with Node's createHash over the documented fields.
	if err != nil || key != "307eaf46c81b63086a42ef61eae7b4b5cd04361fd18460e9c120baa5f17a0ce9" {
		t.Fatal(key, err)
	}
	for name, change := range map[string]func(*Task){
		"project":    func(x *Task) { x.Project += "2" },
		"repository": func(x *Task) { x.Repository += "2" },
		"task":       func(x *Task) { x.Task += "2" },
		"argv boundaries": func(x *Task) {
			x.Command = strings.Fields("pnpm --dir apps/mobile run")
			x.Command[3] += " test:workflow:shared"
		},
		"empty argument": func(x *Task) { x.Command = append(x.Command, "") },
		"input":          func(x *Task) { x.InputsSHA256 = hash(nil) },
		"dependency":     func(x *Task) { x.DependenciesSHA256 = hash(nil) },
		"tools":          func(x *Task) { x.ToolchainSHA256 = hash(nil) },
		"platform":       func(x *Task) { x.Platform += "2" },
		"policy":         func(x *Task) { x.PolicySHA256 = hash(nil) },
	} {
		other := mobileTask()
		change(&other)
		if otherKey, err := other.Key(); err != nil || otherKey == key {
			t.Errorf("%s: %v, %s", name, err, otherKey)
		}
	}
	raw := string(marshal(t, task))
	for _, bad := range []string{
		raw + "{}", strings.Repeat(" ", MaxBytes) + raw, strings.Replace(raw, "project", "Project", 1),
		`{"task":"x",` + raw[1:], `{"passed":true,` + raw[1:], strings.Replace(raw, "pnpm", `p\u0000npm`, 1),
		strings.Replace(raw, "pnpm", `p\ud800npm`, 1), strings.Replace(raw, task.InputsSHA256, "", 1),
		strings.Replace(raw, task.DependenciesSHA256, strings.Repeat("B", 64), 1),
		strings.Replace(raw, string(marshal(t, task.Command)), "[]", 1),
	} {
		if _, err := ParseTask([]byte(bad)); err == nil {
			t.Error("accepted invalid task")
		}
	}
}

func TestManagedTaskReceipt(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	task := mobileTask()
	key, err := task.Key()
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString
	pin := taskTrust{task.Project, task.Repository, task.Task, "managed/01", b64(pub)}
	trust := marshal(t, pin)
	valid := taskStatement{Type: statementType, PredicateType: TaskPredicateType, Subject: []subject{{task.Repository, map[string]string{"sha256": key}}}}
	valid.Predicate.Task = task
	valid.Predicate.Executor = pin.Executor
	valid.Predicate.Result = "success"
	valid.Predicate.CompletedAt = now.Add(-time.Minute)
	valid.Predicate.ExpiresAt = now.Add(59 * time.Minute)
	sign := func(body []byte, signer ed25519.PrivateKey) []byte {
		sig := ed25519.Sign(signer, publictrust.PreAuthEncoding(payloadType, body))
		return marshal(t, publictrust.Envelope{PayloadType: payloadType, Payload: b64(body),
			Signatures: []publictrust.Signature{{KeyID: "sha256:" + hash(pub), Sig: b64(sig)}}})
	}
	body := marshal(t, valid)
	data := sign(body, priv)
	if completed, err := VerifyTask(data, trust, task, now, MaxTaskAge); err != nil || !completed.Equal(valid.Predicate.CompletedAt) {
		t.Fatal(completed, err)
	}
	if _, err := Verify(data, pub, example(), now, MaxAge); err == nil {
		t.Fatal("task authorized a GitHub check")
	}
	reject := func(name string, candidate, pins []byte, age time.Duration) {
		t.Helper()
		if completed, err := VerifyTask(candidate, pins, task, now, age); err == nil || !completed.IsZero() {
			t.Errorf("accepted %s", name)
		}
	}
	for name, change := range map[string]func(*taskStatement){
		"GitHub predicate": func(s *taskStatement) { s.PredicateType = PredicateType },
		"subject":          func(s *taskStatement) { s.Subject = nil },
		"wrong key": func(s *taskStatement) {
			s.Subject = []subject{{task.Repository, map[string]string{"sha256": hash(nil)}}}
		},
		"substituted command": func(s *taskStatement) { s.Predicate.Command = []string{"true"} },
		"other closure":       func(s *taskStatement) { s.Predicate.DependenciesSHA256 = hash(nil) },
		"executor":            func(s *taskStatement) { s.Predicate.Executor += "2" },
		"failure":             func(s *taskStatement) { s.Predicate.Result = "failure" },
		"cache hit":           func(s *taskStatement) { s.Predicate.Result = "cached" },
		"future":              func(s *taskStatement) { s.Predicate.CompletedAt = now.Add(time.Second) },
		"expired":             func(s *taskStatement) { s.Predicate.ExpiresAt = now },
		"excess lifetime":     func(s *taskStatement) { s.Predicate.ExpiresAt = now.Add(time.Hour) },
	} {
		s := valid
		change(&s)
		reject(name, sign(marshal(t, s), priv), trust, MaxTaskAge)
	}
	for _, field := range []string{pin.Project, pin.Repository, pin.Task, pin.Executor, pin.PublicKey} {
		reject("wrong pin "+field, data, bytes.Replace(trust, []byte(field), []byte("other"), 1), MaxTaskAge)
	}
	reject("wrong signer with pinned key ID", sign(body, other), trust, MaxTaskAge)
	reject("duplicate result", sign(bytes.Replace(body, []byte(`"result":`), []byte(`"result":"failure","result":`), 1), priv), trust, MaxTaskAge)
	reject("extra trust fields", data, append([]byte(`{"key":true,`), trust[1:]...), MaxTaskAge)
	reject("stale", data, trust, time.Minute)
	reject("age limit disabled", data, trust, 0)
	reject("excess age", data, trust, MaxTaskAge+time.Second)
}

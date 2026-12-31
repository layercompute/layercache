package attest

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/artifact"
)

func TestEarlyRejectionsDoNotWaitForHTTP1Body(t *testing.T) {
	// No available slots. Send headers and withhold the entire body.
	s := httptest.NewServer(&handler{})
	defer s.Close()
	for _, tc := range []struct {
		auth string
		want int
	}{{"", 401}, {"Authorization: Bearer token\r\n", 503}} {
		conn, err := net.DialTimeout("tcp", s.Listener.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\n%sContent-Length: 42\r\n\r\n", ResolvePath, tc.auth); err != nil {
			t.Fatal(err)
		}
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != tc.want || !res.Close {
			t.Fatalf("got %d, close=%v, want %d and close", res.StatusCode, res.Close, tc.want)
		}
	}
}

func httpFixture(t *testing.T, e Expected, completed time.Time, public ed25519.PublicKey, private ed25519.PrivateKey, tools toolchain, workflowBytes string) ([]byte, []byte, []byte) {
	t.Helper()
	store, err := artifact.Open(t.Context(), t.TempDir(), 16<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := deployment{Policy: testPolicy(e), PublicKey: base64.StdEncoding.EncodeToString(public), MaxAgeSeconds: 86400}
	config := marshal(t, cfg)
	api := githubFixture(e, completed, tools, workflowBytes)
	server, err := NewHandler(config, store, api, private)
	if err != nil {
		t.Fatal(err)
	}
	mint := issuer(t, &server.(*handler).registry)
	resolve, read := mint("resolve", nil), mint("read", nil)
	input := string(marshal(t, e))
	request := func(method, path, token, content, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", content)
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || (w.Code != 200 && w.Body.Len() != 0) {
			t.Fatalf("%s %s: got status %d, want %d", method, path, w.Code, status)
		}
		return w
	}
	const jsonType = "application/json"
	request("GET", ResolvePath, resolve, jsonType, input, 405)
	request("POST", ResolvePath+"?project=other", resolve, jsonType, input, 404)
	request("POST", ResolvePath, "", jsonType, input, 401)
	request("POST", ResolvePath, "ordinary-writer", jsonType, input, 403)
	request("POST", ResolvePath, read, jsonType, input, 403)
	request("POST", ResolvePath, resolve, "text/plain", input, 415)
	request("POST", ResolvePath, resolve, jsonType, strings.Repeat("x", MaxBytes+1), 413)
	request("POST", ResolvePath, resolve, jsonType, `{"passed":true,`+input[1:], 400)
	request("POST", LookupPath, read, jsonType, input, 404)
	request("POST", ResolvePath, resolve, jsonType, input, 404)
	observe := mint("observe", prClaims(e, "42"))
	request("POST", ObservePath, resolve, jsonType, "{}", 403)
	request("POST", ObservePath, mint("observe", nil), jsonType, "{}", 403)
	request("POST", ObservePath, observe, jsonType, `{"passed":true}`, 400)
	request("POST", ObservePath, observe, jsonType, "null", 400)
	request("POST", ObservePath, observe, jsonType, "{}", 204)
	request("POST", ObservePath, observe, jsonType, "{}", 204)
	request("POST", ResolvePath, observe, jsonType, input, 403)
	// Without a full-only marker the historical run must not qualify.
	route := jobsRoute(e)
	marked := api[route]
	api[route] = strings.Replace(marked, "Full PR "+e.MergeSHA, "Unmarked", 1)
	request("POST", ResolvePath, resolve, jsonType, input, 404)
	api[route] = marked
	request("POST", LookupPath, read, jsonType, input, 404)
	w := request("POST", ResolvePath, resolve, jsonType, input, 200)
	if w.Header().Get("Content-Type") != jsonType || w.Header().Get("Connection") != "" {
		t.Fatal("expected reusable JSON response")
	}
	lookup := request("POST", LookupPath, read, jsonType, input, 200)
	if !bytes.Equal(lookup.Body.Bytes(), w.Body.Bytes()) {
		t.Fatal("lookup did not preserve the envelope")
	}
	delete(api, historyPath)
	request("POST", ResolvePath, resolve, jsonType, input, 404)
	response := marshal(t, map[string]any{"status": w.Code, "headers": map[string]string{"Content-Type": jsonType, "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff"}, "body": w.Body.String()})
	return w.Body.Bytes(), response, config
}

func TestDeployment(t *testing.T) {
	store, err := artifact.Open(t.Context(), t.TempDir(), 16<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := deployment{Policy: testPolicy(example()), PublicKey: base64.StdEncoding.EncodeToString(public), MaxAgeSeconds: 86400}
	raw := string(marshal(t, cfg))
	for name, bad := range map[string]string{
		"missing": "{}", "unknown": `{"issuer":"other",` + raw[1:], "duplicate": `{"publicKey":"other",` + raw[1:],
		"invalid name":     strings.Replace(raw, "relayphone/relay", "../other", 1),
		"bad workflow":     strings.Replace(raw, workflowFile, "../check.yml", 1),
		"empty project":    strings.Replace(raw, cfg.Policy.Project, "", 1),
		"missing policy":   strings.Replace(raw, cfg.Policy.PolicySHA256, "", 1),
		"no labels":        strings.Replace(raw, `["`+fallowLabel+`"]`, "[]", 1),
		"duplicate labels": strings.Replace(raw, fallowLabel, fallowLabel+`","`+fallowLabel, 1),
		"empty step":       strings.Replace(raw, "Enforce test-import coverage gaps", "", 1),
		"invalid count":    strings.Replace(raw, `@v3":3`, `@v3":0`, 1),
		"overlong":         strings.Replace(raw, "86400", "86401", 1),
		"unknown runner":   strings.Replace(raw, "self-hosted", "unknown", 1),
		"wrong key":        strings.Replace(raw, cfg.PublicKey, base64.StdEncoding.EncodeToString(make([]byte, 32)), 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewHandler([]byte(bad), store, fakeGitHub{}, private); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
	if _, err := NewHandler([]byte(raw), store, fakeGitHub{}, nil); err == nil {
		t.Fatal("missing key accepted")
	}
	if _, err := NewHandler([]byte(raw), store, nil, private); err == nil {
		t.Fatal("missing GitHub client accepted")
	}
	if _, err := NewHandler([]byte(raw), nil, fakeGitHub{}, private); err == nil {
		t.Fatal("missing store accepted")
	}
}

func TestOneObservedGateSupportsIndependentChecks(t *testing.T) {
	ctx := t.Context()
	store, err := artifact.Open(ctx, t.TempDir(), 16<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	e := example()
	second := e
	second.Check, second.CheckRunID = "typecheck", "7654322"
	p := testPolicy(e)
	p.Labels[second.Check] = []string{fallowLabel}
	p.Steps[second.Check] = map[string]int{"Compile": 1}
	api := githubFixture(e, time.Now().UTC().Add(-time.Minute), fixtureTools(), workflow)
	var page jobs
	if err := json.Unmarshal([]byte(api[jobsPath]), &page); err != nil {
		t.Fatal(err)
	}
	extra := page.Jobs[1]
	extra.Name, extra.ID = second.Check, json.Number(second.CheckRunID)
	extra.Steps = append(extra.Steps[:0:0], extra.Steps[0])
	extra.Steps[0].Name = "Compile"
	page.Jobs = append(page.Jobs, extra)
	page.Total++
	api[jobsPath] = string(marshal(t, page))
	cfg := deployment{Policy: p, PublicKey: base64.StdEncoding.EncodeToString(public), MaxAgeSeconds: 3600}
	h, err := NewHandler(marshal(t, cfg), store, api, private)
	if err != nil {
		t.Fatal(err)
	}
	server := h.(*handler)
	r := &server.registry
	mint := issuer(t, r)
	pr := prClaims(e, "42")
	maps.Copy(pr, immutableClaims(e, "pull_request"))
	if err := r.observe(ctx, mint("observe", pr)); err != nil {
		t.Fatal(err)
	}
	main := immutableClaims(e, "ref:refs/heads/main")
	token := mint("resolve", main)
	done := make(chan error, 2)
	for _, check := range []Expected{e, second} {
		go func() {
			body, err := r.Resolve(ctx, token, check, time.Hour)
			if err == nil {
				_, err = Verify(body, public, check, time.Now(), time.Hour)
			}
			done <- err
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if _, err := r.Lookup(ctx, mint("read", main), e, time.Hour); err != nil {
		t.Fatal("immutable planner could not read verified receipt", err)
	}
	for _, invalid := range []map[string]any{
		{"repository_owner_id": "54321"},
		{"repository_owner": "other"},
		{"sub": "repo:relayphone@12345/relay@999:ref:refs/heads/main"},
		immutableClaims(e, "ref:refs/heads/release"),
		immutableClaims(e, "pull_request"),
	} {
		bad := maps.Clone(main)
		maps.Copy(bad, invalid)
		if _, err := r.Resolve(ctx, mint("resolve", bad), e, time.Hour); err != errPlanner {
			t.Fatal("incorrect immutable planner binding on receipt hit")
		}
	}
	var logs bytes.Buffer
	r.diagnostics.writer.Wait()
	r.diagnostics.logger = log.New(&logs, "", 0)
	opaqueMiss := func(expected Expected, result string) {
		t.Helper()
		api[jobsPath] = string(marshal(t, page))
		for range 3 {
			req := httptest.NewRequest("POST", ResolvePath, bytes.NewReader(marshal(t, expected)))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			server.ServeHTTP(w, req)
			if w.Code != 404 || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s must return an opaque miss", result)
			}
		}
		line := regexp.MustCompile(`^check_attestation_resolve check="typecheck" result=` + result + ` deadline=false oidc_ms=[0-9]+ evidence_ms=[0-9]+ load_ms=0 store_ms=0 total_ms=[0-9]+$`)
		r.diagnostics.writer.Wait()
		if strings.Count(logs.String(), "\n") != 1 || !line.MatchString(strings.TrimSpace(logs.String())) {
			t.Fatalf("expected one bounded %s diagnostic, got %q", result, logs.String())
		}
		logs.Reset()
	}
	// A stored receipt must still match the approved PR runner. Never log the label.
	page.Jobs[2].Labels = []string{"private-runner"}
	opaqueMiss(second, "runner_labels")
	page.Jobs[2].Labels = p.Labels[second.Check]
	changed := second
	changed.ToolchainSHA256 = hash([]byte("other toolchain"))
	opaqueMiss(changed, "toolchain")
	page.Jobs[2].Steps[0].Conclusion = "skipped"
	opaqueMiss(second, "step")
	if _, err := r.Resolve(ctx, token, e, time.Hour); err != nil {
		t.Fatal("unrelated eligible check lost", err)
	}
	for range cap(server.inflight) {
		server.inflight <- struct{}{}
	}
	req := httptest.NewRequest("POST", ResolvePath, bytes.NewReader(marshal(t, e)))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)
	if w.Code != 503 || w.Body.Len() != 0 {
		t.Fatal("overloaded signer did not fail closed")
	}
}

func TestResolveDiagnosticsBounded(t *testing.T) {
	r := &Registry{}
	var logs bytes.Buffer
	r.diagnostics.logger = log.New(&logs, "", 0)
	e := example()
	e.Check = "unconfigured-canary"
	_, _ = r.Resolve(t.Context(), "opaque-token", e, MaxAge)
	r.diagnostics.writer.Wait()
	if !strings.Contains(logs.String(), `check="" result=policy`) || strings.Contains(logs.String(), e.Check) || strings.Contains(logs.String(), "opaque-token") {
		t.Fatal("untrusted request reached operator output")
	}
	for i := range 100 {
		r.diagnostics.report(resolveTrace{start: time.Now(), check: fmt.Sprint(i), result: "issued"}, false)
	}
	r.diagnostics.writer.Wait()
	if len(r.diagnostics.seen) != 64 || strings.Count(logs.String(), "\n") != 64 {
		t.Fatal("operator samples exceeded the window budget")
	}
	r.diagnostics.until = time.Now().Add(-time.Second)
	r.diagnostics.report(resolveTrace{start: time.Now(), check: "0", result: "issued"}, false)
	r.diagnostics.writer.Wait()
	if len(r.diagnostics.seen) != 1 || strings.Count(logs.String(), "\n") != 65 {
		t.Fatal("operator sampling failed to resume")
	}
}

type stalledWriter struct {
	started chan struct{}
	release chan struct{}
}

func (w stalledWriter) Write(p []byte) (int, error) {
	select {
	case <-w.started:
	default:
		close(w.started)
	}
	<-w.release
	return len(p), nil
}

func TestResolveReleasesSlotDespiteBlockedLogger(t *testing.T) {
	w := stalledWriter{make(chan struct{}), make(chan struct{})}
	h := &handler{inflight: make(chan struct{}, 1)}
	d := &h.registry.diagnostics
	d.logger = log.New(w, "", 0)
	defer d.writer.Wait()
	defer close(w.release)
	req := httptest.NewRequest("POST", ResolvePath, bytes.NewReader(marshal(t, example())))
	req.Header.Set("Authorization", "Bearer opaque-token")
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(resp, req)
		close(done)
	}()
	select {
	case <-w.started:
	case <-time.After(time.Second):
		t.Fatal("diagnostic never reached writer")
	}
	select {
	case <-done:
		if resp.Code != 404 || resp.Body.Len() != 0 || len(h.inflight) != 0 {
			t.Fatal("expected an opaque miss and a free slot")
		}
	case <-time.After(time.Second):
		t.Fatal("stalled logger held the HTTP response and in-flight slot")
	}
	// A stalled write can span multiple rate-limit windows.
	for window := range 3 {
		d.mu.Lock()
		d.until = time.Time{}
		d.mu.Unlock()
		for i := range diagnosticLimit {
			d.report(resolveTrace{start: time.Now(), check: fmt.Sprint(window, "-", i), result: "issued"}, false)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.pending) != diagnosticLimit {
		t.Fatalf("queued %d samples with a stalled writer", len(d.pending))
	}
}

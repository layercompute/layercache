package attest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/artifact"
)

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
	if w.Header().Get("Content-Type") != jsonType {
		t.Fatal("wrong response media type")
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

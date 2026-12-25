package attest

import (
	"bytes"
	"log"
	"maps"
	"net/http/httptest"
	"strings"
	"testing"
)

func immutableClaims(e Expected, suffix string) map[string]any {
	return map[string]any{
		"repository_owner": "relayphone", "repository_owner_id": "12345",
		"sub": "repo:relayphone@12345/relay@" + e.RepositoryID + ":" + suffix,
	}
}

func TestObserveImmutableSubject(t *testing.T) {
	e := example()
	h := &handler{inflight: make(chan struct{}, 1), registry: Registry{Policy: testPolicy(e)}}
	mint := issuer(t, &h.registry)
	observe := func(change map[string]any, want int) {
		t.Helper()
		claims := prClaims(e, "42")
		maps.Copy(claims, immutableClaims(e, "pull_request"))
		maps.Copy(claims, change)
		req := httptest.NewRequest("POST", ObservePath, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+mint("observe", claims))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want || w.Body.Len() != 0 {
			t.Fatalf("signed immutable PR observation returned %d, want %d with empty body", w.Code, want)
		}
	}
	var buf bytes.Buffer
	before, flags, prefix := log.Writer(), log.Flags(), log.Prefix()
	defer func() { log.SetOutput(before); log.SetFlags(flags); log.SetPrefix(prefix) }()
	log.SetOutput(&buf)
	log.SetFlags(0)
	log.SetPrefix("")
	for _, bad := range []map[string]any{
		{"repository_owner": "another-owner"},
		{"repository_owner_id": "999"},
		{"repository_owner_id": "012345"},
		{"repository_owner_id": ""},
		{"repository_id": "999", "sub": "repo:relayphone@12345/relay@999:pull_request"},
		{"sub": "repo:relayphone@12345/relay@999:pull_request"},
		{"sub": "repo:relayphone@12345/relay@" + e.RepositoryID + ":environment:private"},
		{"sub": "repo:relayphone/relay@" + e.RepositoryID + ":pull_request"},
		{"sub": "untrusted:pull_request"},
	} {
		observe(bad, 403)
	}
	observe(map[string]any{"check_run_id": ""}, 403)
	observe(map[string]any{"ref": "refs/pull/42/head"}, 403)
	observe(map[string]any{"workflow_ref": "untrusted"}, 403)
	observe(map[string]any{"runner_environment": "github-hosted"}, 403)
	observe(map[string]any{"base_ref": "release"}, 403)
	observe(map[string]any{"workflow_sha": head}, 403)
	if len(h.registry.observed.expiry) != 0 {
		t.Fatal("failed requests recorded a binding")
	}
	observe(nil, 204)
	var want strings.Builder
	for _, reason := range []string{"repository_subject", "oidc", "pull_request_merge", "workflow_ref", "runner_environment", "base_ref", "workflow_sha"} {
		want.WriteString("check_attestation_observation rejected=" + reason + "\n")
	}
	if buf.String() != want.String() {
		t.Fatal("expected only one fixed log entry per rejection category")
	}
}

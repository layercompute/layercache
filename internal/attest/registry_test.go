package attest

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/githubauth"
)

type fakeGitHub map[string]string

func (api fakeGitHub) RoundTrip(req *http.Request) (*http.Response, error) {
	const prefix = "/repos/relayphone/relay"
	data, ok := api[strings.TrimPrefix(req.URL.RequestURI(), prefix)]
	if !ok || req.Method != "GET" || req.URL.Host != "api.github.com" || !strings.HasPrefix(req.URL.Path, prefix+"/") {
		return nil, fmt.Errorf("unexpected GitHub request %s", req.URL)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
}

const (
	mainSHA      = "dddddddddddddddddddddddddddddddddddddddd"
	head         = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	workflowFile = ".github/workflows/check.yml"
	historyPath  = "/actions/workflows/check.yml/runs?head_sha=" + head + "&per_page=100"
	jobsPath     = "/actions/runs/1234567/attempts/1/jobs?per_page=100"
	pullsPath    = "/commits/" + mainSHA + "/pulls?per_page=2"
)

func githubFixture(e Expected, now time.Time) fakeGitHub {
	const repo = `{"full_name":"relayphone/relay","id":1367664458}`
	completed := now.Format(time.RFC3339)
	success := `"status":"completed","conclusion":"success"`
	job := fmt.Sprintf(`"run_id":1234567,"run_attempt":1,"head_sha":"%s","completed_at":"%s",%s`, head, completed, success)
	action := `{"name":"Run fallow-rs/fallow@v3",` + success + `}`
	return fakeGitHub{
		"/git/commits/" + mainSHA:    fmt.Sprintf(`{"sha":"%s","tree":{"sha":"%s"},"parents":[{"sha":"%s"}]}`, mainSHA, e.TreeSHA, strings.Repeat("f", 40)),
		"/git/commits/" + e.MergeSHA: fmt.Sprintf(`{"sha":"%s","tree":{"sha":"%s"},"parents":[{"sha":"%s"},{"sha":"%s"}],"committer":{"name":"GitHub"},"verification":{"verified":true},"message":"Merge %s into %s"}`, e.MergeSHA, e.TreeSHA, e.BaseSHA, head, head, e.BaseSHA),
		pullsPath:                    fmt.Sprintf(`[{"merged_at":"%s","merge_commit_sha":"%s","base":{"ref":"main","repo":%s},"head":{"sha":"%s","repo":%s}}]`, completed, mainSHA, repo, head, repo),
		"/compare/" + e.BaseSHA + "..." + mainSHA + "?per_page=1": `{"status":"ahead","behind_by":0}`,
		"/contents/" + workflowFile + "?ref=" + e.BaseSHA:         workflow,
		"/contents/" + workflowFile + "?ref=" + e.MergeSHA:        workflow,
		jobsPath: fmt.Sprintf(`{"total_count":2,"jobs":[
 {"name":"check","id":777,%s,"steps":[{"name":"Full PR %s",%s}]},
 {"name":"fallow","id":7654321,%s,"steps":[%s,%s,{"name":"Enforce test-import coverage gaps",%s},%s]}]}`, job, e.MergeSHA, success, job, action, action, success, action),
		historyPath: fmt.Sprintf(`{"total_count":1,"workflow_runs":[{"id":1234567,"run_number":42,"run_attempt":1,"head_sha":"%s","event":"pull_request","path":"%s","repository":%s,"head_repository":%s,%s,"pull_requests":[]}]}`, head, workflowFile, repo, repo, success),
	}
}

// Exercise the existing GitHub OIDC verifier with a local, ephemeral issuer.
func issuer(t *testing.T, r *Registry) func(string, map[string]any) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/.well-known/jwks" {
			http.NotFound(w, req)
			return
		}
		fmt.Fprintf(w, `{"keys":[{"kid":"test","kty":"RSA","alg":"RS256","use":"sig","n":"%s","e":"AQAB"}]}`, enc(k.N.Bytes()))
	}))
	t.Cleanup(srv.Close)
	r.OIDC = &githubauth.OIDCVerifier{Issuer: srv.URL}
	return func(op string, override map[string]any) string {
		now := time.Now()
		p := r.Policy
		claims := map[string]any{"iss": srv.URL, "aud": githubauth.ProjectAudience(p.Project) + "/attestations/v1/" + op, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
			"sub": "repo:" + p.Repository + ":ref:refs/heads/main", "event_name": "push", "repository": p.Repository, "repository_id": p.RepositoryID,
			"ref": "refs/heads/main", "sha": mainSHA, "workflow_ref": p.Repository + "/" + p.Workflow + "@refs/heads/main", "runner_environment": "self-hosted",
			"run_id": "112233", "run_attempt": "1", "check_run_id": "445566"}
		for k, v := range override {
			claims[k] = v
		}
		body := enc([]byte(`{"alg":"RS256","kid":"test"}`)) + "." + enc(marshal(t, claims))
		sum := sha256.Sum256([]byte(body))
		sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		return body + "." + enc(sig)
	}
}

func testPolicy(e Expected) Policy {
	return Policy{Project: e.Project, Repository: e.Repository, RepositoryID: e.RepositoryID, Workflow: workflowFile,
		PolicySHA256: e.PolicySHA256, RunnerEnvironment: "self-hosted", Steps: map[string]map[string]int{"fallow": {"Run fallow-rs/fallow@v3": 3, "Enforce test-import coverage gaps": 1}}}
}

func TestRegistry(t *testing.T) {
	ctx := t.Context()
	e := example()
	store, err := artifact.Open(ctx, t.TempDir(), 16<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	api := githubFixture(e, now)
	r := &Registry{Policy: testPolicy(e),
		Store: store, Signer: priv, PublicKey: pub, GitHub: api}
	mint := issuer(t, r)
	read, resolve := mint("read", nil), mint("resolve", nil)
	if _, err := r.Lookup(ctx, read, e, MaxAge); err == nil {
		t.Fatal("lookup issued on miss")
	}
	for _, token := range []string{"", "ordinary-writer", read, mint("resolve", map[string]any{"aud": githubauth.ProjectAudience(e.Project)})} {
		if _, err := r.Resolve(ctx, token, e, MaxAge); err == nil {
			t.Fatal("accepted wrong authority")
		}
	}
	for claim, v := range map[string]string{"ref": "refs/pull/42/merge", "event_name": "pull_request", "repository_id": "999", "repository": "other/repo", "workflow_ref": "untrusted", "job_workflow_ref": "untrusted", "run_attempt": "2", "runner_environment": "github-hosted", "sub": "developer"} {
		if _, err := r.Resolve(ctx, mint("resolve", map[string]any{claim: v}), e, MaxAge); err == nil {
			t.Fatalf("accepted changed %s", claim)
		}
	}
	if _, err := r.Lookup(ctx, read, e, MaxAge); err == nil {
		t.Fatal("unauthorized issuance wrote a receipt")
	}
	data, err := r.Resolve(ctx, resolve, e, MaxAge)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := Verify(data, pub, e, time.Now(), MaxAge); err != nil || !p.CompletedAt.Equal(now) {
		t.Fatal("bad receipt", err)
	}
	hit, err := r.Lookup(ctx, read, e, MaxAge)
	if err != nil || !bytes.Equal(hit, data) {
		t.Fatal("stored receipt mismatch", err)
	}
	again, err := r.Resolve(ctx, mint("resolve", map[string]any{"job_workflow_ref": e.Repository + "/" + workflowFile + "@refs/heads/main"}), e, MaxAge)
	if err != nil || !bytes.Equal(again, data) {
		t.Fatal("resolve changed receipt", err)
	}
	if _, err := r.Lookup(ctx, resolve, e, MaxAge); err == nil {
		t.Fatal("resolve token allowed for read")
	}
	changed := e
	changed.Project = "other"
	if _, err := r.Resolve(ctx, resolve, changed, MaxAge); err == nil {
		t.Fatal("cross-project issuance")
	}
	changed = e
	changed.ToolchainSHA256 = hash([]byte("next toolchain"))
	if _, err := r.Lookup(ctx, read, changed, MaxAge); err == nil {
		t.Fatal("cross-toolchain hit")
	}
	key, err := r.Policy.coordinate(changed)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Put(ctx, key, artifact.Metadata{}, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve(ctx, resolve, changed, MaxAge); err == nil {
		t.Fatal("accepted substituted cache entry")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.Resolve(canceled, resolve, e, MaxAge); err == nil {
		t.Fatal("canceled lookup succeeded")
	}

	merge := "/git/commits/" + e.MergeSHA
	for _, tc := range []struct{ name, route, before, after string }{
		{"different main tree", "/git/commits/" + mainSHA, e.TreeSHA, head},
		{"diverged", "/compare/" + e.BaseSHA + "..." + mainSHA + "?per_page=1", "ahead", "diverged"},
		{"fork", pullsPath, "1367664458", "666"},
		{"wrong PR head", pullsPath, head, e.BaseSHA},
		{"wrong PR base", pullsPath, "main", "other"},
		{"wrong parent", merge, e.BaseSHA, head},
		{"unsigned", merge, "true", "false"},
		{"committer", merge, "GitHub", "somebody"},
		{"commit message", merge, "Merge", "Rebase"},
		{"other tree", merge, e.TreeSHA, head},
		{"changed workflow", "/contents/" + workflowFile + "?ref=" + e.MergeSHA, workflow, "changed"},
		{"other base workflow", "/contents/" + workflowFile + "?ref=" + e.BaseSHA, workflow, "other"},
		{"job id", jobsPath, "7654321", "444"},
		{"partial list", jobsPath, `"total_count":2`, `"total_count":4`},
		{"skipped gate", jobsPath, "success", "skipped"},
		{"light", jobsPath, "Full PR", "Light PR"},
		{"other merge", jobsPath, e.MergeSHA, e.BaseSHA},
		{"missing audit", jobsPath, "Run fallow-rs/fallow@v3", "irrelevant"},
		{"skipped work", jobsPath, `coverage gaps","status":"completed","conclusion":"success`, `coverage gaps","status":"completed","conclusion":"skipped`},
		{"failed run", historyPath, "success", "failure"},
		{"rerun", historyPath, `"run_attempt":1`, `"run_attempt":2`},
		{"other event", historyPath, "pull_request", "push"},
		{"newer run", historyPath, `"total_count":1,"workflow_runs":[`, `"total_count":2,"workflow_runs":[{"id":42,"run_number":43,"head_sha":"` + head + `","status":"queued"},`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := api[tc.route]
			defer func() { api[tc.route] = old }()
			api[tc.route] = strings.Replace(old, tc.before, tc.after, 1)
			if old == api[tc.route] {
				t.Fatal("ineffective fixture")
			}
			if _, err := r.Resolve(ctx, resolve, e, MaxAge); err == nil {
				t.Fatal("stale receipt qualified")
			}
		})
	}
}

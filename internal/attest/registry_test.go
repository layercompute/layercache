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
	"encoding/json"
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

const (
	githubDir      = "da3349bf50109a219022760513ccbda7adcc63c5"
	fallowLabel    = "warp-ubuntu-2404-x64-2x"
	relayPolicy    = "c61fcf4cf4a6fdf17d0abd8291574dda6f631a4f621afb418bf22a56d6112fa5"
	relayToolchain = "04ac01c422475e23e47eb61892d8432598c1540a4e6d03e01f1d6410ac86a43c"
)

// Relay PR 4801 provides an independent digest vector. The surrounding
// GitHub responses are synthetic, including the full-only marker.
func fixtureTools() toolchain {
	return toolchain{Files: [4][2]string{
		{".github/actions", "3621d72cc6ab48898098d05baa8f434d55d7d044"},
		{".node-version", "2d13ceba3e92f0d4432fd5d9516f1702dc65a57e"},
		{"package.json", "a96ba9e6f1cdb0c9acc2d7886b48fb84caed9cd2"},
		{"pnpm-lock.yaml", "3fd7e70ea97d6db6c31f7a3dd4f0bf3fcb375952"},
	}, Labels: []string{fallowLabel}}
}

func jobsRoute(e Expected) string {
	return "/actions/runs/" + e.RunID + "/attempts/" + e.RunAttempt + "/jobs?per_page=100"
}

func githubFixture(e Expected, now time.Time, tools toolchain, workflowBytes string) fakeGitHub {
	labels, _ := json.Marshal(tools.Labels)
	const repo = `{"full_name":"relayphone/relay","id":1367664458}`
	completed := now.Format(time.RFC3339Nano)
	success := `"status":"completed","conclusion":"success"`
	job := fmt.Sprintf(`"run_id":%s,"run_attempt":%s,"head_sha":"%s","completed_at":"%s",%s`, e.RunID, e.RunAttempt, head, completed, success)
	action := `{"name":"Run fallow-rs/fallow@v3",` + success + `}`
	return fakeGitHub{
		"/git/trees/" + e.TreeSHA: fmt.Sprintf(`{"sha":"%s","truncated":false,"tree":[
 {"path":".github","type":"tree","mode":"040000","sha":"%s"},
 {"path":"package.json","type":"blob","mode":"100644","sha":"%s"},
 {"path":"pnpm-lock.yaml","type":"blob","mode":"100644","sha":"%s"},
 {"path":".node-version","type":"blob","mode":"100644","sha":"%s"}]}`, e.TreeSHA, githubDir, tools.Files[2][1], tools.Files[3][1], tools.Files[1][1]),
		"/git/trees/" + githubDir:    fmt.Sprintf(`{"sha":"%s","truncated":false,"tree":[{"path":"actions","type":"tree","mode":"040000","sha":"%s"}]}`, githubDir, tools.Files[0][1]),
		"/git/commits/" + mainSHA:    fmt.Sprintf(`{"sha":"%s","tree":{"sha":"%s"},"parents":[{"sha":"%s"}]}`, mainSHA, e.TreeSHA, strings.Repeat("f", 40)),
		"/git/commits/" + e.MergeSHA: fmt.Sprintf(`{"sha":"%s","tree":{"sha":"%s"},"parents":[{"sha":"%s"},{"sha":"%s"}],"committer":{"name":"GitHub"},"verification":{"verified":true},"message":"Merge %s into %s"}`, e.MergeSHA, e.TreeSHA, e.BaseSHA, head, head, e.BaseSHA),
		pullsPath:                    fmt.Sprintf(`[{"number":42,"merged_at":"%s","merge_commit_sha":"%s","base":{"ref":"main","repo":%s},"head":{"ref":"feature","sha":"%s","repo":%s}}]`, completed, mainSHA, repo, head, repo),
		"/compare/" + e.BaseSHA + "..." + mainSHA + "?per_page=1": `{"status":"ahead","behind_by":0}`,
		"/contents/" + workflowFile + "?ref=" + e.BaseSHA:         workflowBytes,
		"/contents/" + workflowFile + "?ref=" + e.MergeSHA:        workflowBytes,
		jobsRoute(e): fmt.Sprintf(`{"total_count":2,"jobs":[
 {"name":"check","id":777,"check_run_url":"https://api.github.com/repos/relayphone/relay/check-runs/9876",%s,"steps":[{"name":"Full PR %s",%s}]},
 {"name":"fallow","id":%s,"labels":%s,%s,"steps":[%s,%s,{"name":"Enforce test-import coverage gaps",%s},%s]}]}`, job, e.MergeSHA, success, e.CheckRunID, labels, job, action, action, success, action),
		historyPath: fmt.Sprintf(`{"total_count":1,"workflow_runs":[{"id":%s,"run_number":42,"run_attempt":%s,"head_sha":"%s","head_branch":"feature","run_started_at":"%s","updated_at":"%s","event":"pull_request","path":"%s","repository":%s,"head_repository":%s,%s,"pull_requests":[]}]}`, e.RunID, e.RunAttempt, head, now.Add(-time.Minute).Format(time.RFC3339Nano), completed, workflowFile, repo, repo, success),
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

func prClaims(e Expected, number string) map[string]any {
	ref := "refs/pull/" + number + "/merge"
	return map[string]any{
		"sub": "repo:" + e.Repository + ":pull_request", "event_name": "pull_request",
		"run_id": e.RunID, "run_attempt": e.RunAttempt, "check_run_id": "9876",
		"ref": ref, "sha": e.MergeSHA, "base_ref": "main", "workflow_sha": e.MergeSHA,
		"workflow_ref": e.Repository + "/" + workflowFile + "@" + ref,
	}
}

func testPolicy(e Expected) Policy {
	return Policy{
		Project: e.Project, Repository: e.Repository, RepositoryID: e.RepositoryID,
		Workflow: workflowFile, PolicySHA256: relayPolicy, RunnerEnvironment: "self-hosted",
		Labels: map[string][]string{"fallow": {fallowLabel}},
		Steps:  map[string]map[string]int{"fallow": {"Run fallow-rs/fallow@v3": 3, "Enforce test-import coverage gaps": 1}},
	}
}

type scopedReader struct {
	fakeGitHub
	current func(context.Context) bool
}

func (r scopedReader) BeginEvidence(context.Context) (http.RoundTripper, func(context.Context) bool, error) {
	return r.fakeGitHub, r.current, nil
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
	api := githubFixture(e, now, fixtureTools(), workflow)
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
	if _, err := r.Resolve(ctx, resolve, e, MaxAge); err == nil {
		t.Fatal("issued on head and marker alone")
	}
	for name, value := range map[string]string{
		"event_name": "push", "base_ref": "release", "workflow_sha": head, "ref": "refs/pull/42/head",
		"repository_id": "123", "repository": "other/repo", "check_run_id": "", "sub": "developer",
		"runner_environment": "github-hosted", "workflow_ref": "other", "job_workflow_ref": "untrusted",
		"run_id": "", "run_attempt": "", "sha": "", "aud": "other",
	} {
		t.Run("observation "+name, func(t *testing.T) {
			claims := prClaims(e, "42")
			claims[name] = value
			if err := r.observe(ctx, mint("observe", claims)); err == nil {
				t.Fatal("accepted invalid PR identity")
			}
		})
	}
	// A genuine identity from a different gate must not authorize this one.
	for name, value := range map[string]string{"run_id": "112233", "run_attempt": "2", "check_run_id": e.CheckRunID, "sha": head, "number": "43"} {
		t.Run("mismatched "+name, func(t *testing.T) {
			claims := prClaims(e, "42")
			if name == "number" {
				claims = prClaims(e, value)
			} else {
				claims[name] = value
				if name == "sha" {
					claims["workflow_sha"] = value
				}
			}
			if err := r.observe(ctx, mint("observe", claims)); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Resolve(ctx, resolve, e, MaxAge); err == nil {
				t.Fatal("issued from mismatched observation")
			}
		})
	}
	if err := r.observe(ctx, mint("observe", prClaims(e, "42"))); err != nil {
		t.Fatal(err)
	}
	r.GitHub = scopedReader{api, func(context.Context) bool { return false }}
	if _, err := r.Resolve(ctx, resolve, e, MaxAge); err == nil {
		t.Fatal("issued receipt after disconnect")
	}
	r.GitHub = api
	if _, err := r.Lookup(ctx, read, e, MaxAge); err == nil {
		t.Fatal("persisted receipt after disconnect")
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
	if _, err := r.Resolve(ctx, resolve, changed, MaxAge); err == nil {
		t.Fatal("issued receipt for a caller-selected toolchain")
	}
	// Even an accurate digest for another runner cannot override the policy.
	otherTools := fixtureTools()
	otherTools.Labels = []string{"unapproved"}
	changed.ToolchainSHA256 = hash(marshal(t, otherTools))
	r.GitHub = githubFixture(changed, now, otherTools, workflow)
	if _, err := r.Resolve(ctx, resolve, changed, MaxAge); err == nil {
		t.Fatal("unapproved runner qualified")
	}
	r.GitHub = api
	changed = e
	changed.CheckRunID = "1234"
	key, err := r.Policy.coordinate(changed)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Put(ctx, key, artifact.Metadata{}, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	oldJobs := api[jobsPath]
	api[jobsPath] = strings.Replace(oldJobs, e.CheckRunID, changed.CheckRunID, 1)
	if _, err := r.Resolve(ctx, resolve, changed, MaxAge); err == nil {
		t.Fatal("accepted substituted cache entry")
	}
	api[jobsPath] = oldJobs
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.Resolve(canceled, resolve, e, MaxAge); err == nil {
		t.Fatal("canceled lookup succeeded")
	}

	original := api[historyPath]
	for _, suffix := range []string{"@main", "@refs/heads/main", "@refs/pull/42/merge"} {
		api[historyPath] = strings.Replace(original, workflowFile, workflowFile+suffix, 1)
		if _, err := r.Lookup(ctx, read, e, MaxAge); err != nil {
			t.Fatalf("qualified workflow path %s: %v", suffix, err)
		}
	}
	api[historyPath] = original
	for _, peer := range []struct {
		name, status  string
		start, update time.Duration
		eligible      bool
	}{
		{"earlier failure", "completed", -3 * time.Minute, -2 * time.Minute, true},
		{"same update", "completed", -3 * time.Minute, 0, true},
		{"older ID rerun later", "completed", -30 * time.Second, 0, false},
		{"equal start", "completed", -time.Minute, 0, false},
		{"updated later", "completed", -3 * time.Minute, time.Second, false},
		{"pending older ID", "in_progress", -3 * time.Minute, -2 * time.Minute, false},
	} {
		t.Run(peer.name, func(t *testing.T) {
			defer func() { api[historyPath] = original }()
			other := fmt.Sprintf(`{"id":42,"run_number":41,"head_sha":"%s","status":"%s","conclusion":"failure","run_attempt":2,"run_started_at":"%s","updated_at":"%s"}`, head, peer.status, now.Add(peer.start).Format(time.RFC3339), now.Add(peer.update).Format(time.RFC3339))
			api[historyPath] = strings.Replace(original, `"total_count":1,"workflow_runs":[`, `"total_count":2,"workflow_runs":[`+other+",", 1)
			if _, err := r.Lookup(ctx, read, e, MaxAge); (err == nil) != peer.eligible {
				t.Fatal("wrong eligibility for competing attempt", err)
			}
		})
	}

	merge := "/git/commits/" + e.MergeSHA
	for _, tc := range []struct{ name, route, before, after string }{
		{"wrong label", jobsPath, fallowLabel, "wrong-runner"},
		{"extra label", jobsPath, fallowLabel, fallowLabel + `","unapproved`},
		{"missing labels", jobsPath, `["` + fallowLabel + `"]`, "[]"},
		{"truncated tree", "/git/trees/" + e.TreeSHA, "false", "true"},
		{"wrong tree", "/git/trees/" + e.TreeSHA, e.TreeSHA, head},
		{"changed lockfile", "/git/trees/" + e.TreeSHA, fixtureTools().Files[3][1], head},
		{"changed actions", "/git/trees/" + githubDir, fixtureTools().Files[0][1], head},
		{"missing manifest", "/git/trees/" + e.TreeSHA, "package.json", "other"},
		{"symlink input", "/git/trees/" + e.TreeSHA, "100644", "120000"},
		{"different main tree", "/git/commits/" + mainSHA, e.TreeSHA, head},
		{"diverged", "/compare/" + e.BaseSHA + "..." + mainSHA + "?per_page=1", "ahead", "diverged"},
		{"fork", pullsPath, "1367664458", "666"},
		{"different PR same head", pullsPath, `"number":42`, `"number":44`},
		{"missing PR number", pullsPath, `"number":42,`, ""},
		{"missing check URL", jobsPath, "check_run_url", "unknown"},
		{"other check URL", jobsPath, "/check-runs/9876", "/check-runs/123"},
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
		{"different head branch", historyPath, "feature", "other"},
		{"wrong workflow", historyPath, workflowFile, ".github/workflows/other.yml@main"},
		{"wrong PR ref", historyPath, workflowFile, workflowFile + "@refs/pull/43/merge"},
		{"wrong branch", historyPath, workflowFile, workflowFile + "@release"},
		{"empty suffix", historyPath, workflowFile, workflowFile + "@"},
		{"ambiguous suffix", historyPath, workflowFile, workflowFile + "@main@main"},
		{"missing head branch", historyPath, "head_branch", "unknown"},
		{"missing head ref", pullsPath, "feature", ""},
		{"missing start", historyPath, "run_started_at", "unknown"},
		{"missing update", historyPath, "updated_at", "unknown"},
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

	calls := 0
	r.GitHub = scopedReader{api, func(context.Context) bool {
		calls++
		if calls == 2 {
			for b := range r.observed.expiry {
				r.observed.expiry[b] = time.Now().Add(-time.Second)
			}
		}
		return true
	}}
	if data, err := r.Resolve(ctx, resolve, e, MaxAge); err == nil || data != nil || calls != 2 {
		t.Fatal("must recheck observation expiry after the last connection check")
	}
	r.GitHub = api
	if _, err := r.Lookup(ctx, read, e, MaxAge); err == nil {
		t.Fatal("lookup accepted a stored receipt after observation expiry")
	}
	if _, err := r.Resolve(ctx, resolve, e, MaxAge); err == nil {
		t.Fatal("resolution accepted a stored receipt after observation expiry")
	}
}

func TestBoundedObservations(t *testing.T) {
	var s observations
	issued := time.Now().Add(-time.Minute)
	for i := range maxObservations {
		if err := s.record(binding{run: fmt.Sprint(i)}, issued); err != nil {
			t.Fatal(err)
		}
	}
	b := binding{run: "0"}
	if err := s.record(b, time.Now()); err != nil || s.matches(b, issued.Add(observationLifetime)) {
		t.Fatal("duplicate observation extended expiry or was not idempotent")
	}
	if err := s.record(binding{run: "another"}, time.Now()); err == nil {
		t.Fatal("capacity ignored")
	}
	s.expiry[b] = time.Now()
	if err := s.record(binding{run: "another"}, time.Now()); err != nil || len(s.expiry) != maxObservations {
		t.Fatal("expired observation did not free capacity", err)
	}
}

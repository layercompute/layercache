package attest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/githubauth"
)

type countedGitHub struct {
	fakeGitHub
	reads    atomic.Int32
	sessions atomic.Int32
}

func (api *countedGitHub) BeginEvidence(context.Context) (http.RoundTripper, func(context.Context) bool, error) {
	api.sessions.Add(1)
	return api, func(context.Context) bool { return true }, nil
}

func (api *countedGitHub) RoundTrip(req *http.Request) (*http.Response, error) {
	api.reads.Add(1)
	time.Sleep(time.Millisecond) // virtual time lets all requests overlap
	return api.fakeGitHub.RoundTrip(req)
}

func TestSiblingChecksShareOnlyInFlightRunEvidence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, p, api, page, checks := siblingFixture(t)
		testSiblingChecks(t, e, p, api, page, checks)
	})
}

func siblingFixture(t *testing.T) (Expected, Policy, *countedGitHub, jobs, []Expected) {
	t.Helper()
	e := example()
	p := testPolicy(e)
	for _, name := range []string{"unit", "unit-audio", "tooling", "desktop"} {
		p.Labels[name] = []string{"linux-" + name}
		p.Steps[name] = map[string]int{"Build": 1, "Proof": 1}
	}
	api := &countedGitHub{fakeGitHub: githubFixture(e, time.Now().UTC().Add(-time.Minute), fixtureTools(), workflow)}
	var page jobs
	if err := json.Unmarshal([]byte(api.fakeGitHub[jobsPath]), &page); err != nil {
		t.Fatal(err)
	}
	base := page.Jobs[1]
	page.Jobs = page.Jobs[:1]
	var checks []Expected
	for _, name := range []string{"unit", "unit-audio", "tooling", "fallow", "desktop"} {
		check := e
		check.Check, check.CheckRunID = name, strconv.Itoa(100+len(checks))
		tc := fixtureTools()
		tc.Labels = p.Labels[name]
		check.ToolchainSHA256 = hash(marshal(t, tc))
		if _, err := p.coordinate(check); err != nil {
			t.Fatal(err)
		}
		checks = append(checks, check)
		j := base
		j.ID, j.Name, j.Labels = json.Number(check.CheckRunID), name, tc.Labels
		j.Steps = nil
		for step, count := range p.Steps[name] {
			for range count {
				s := base.Steps[0]
				s.Name = step
				j.Steps = append(j.Steps, s)
			}
		}
		page.Jobs = append(page.Jobs, j)
	}
	page.Total = len(page.Jobs)
	return e, p, api, page, checks
}

func testSiblingChecks(t *testing.T, e Expected, p Policy, api *countedGitHub, page jobs, checks []Expected) {
	r := &Registry{Policy: p, GitHub: api, reads: make(chan struct{}, 6)}
	planner := githubauth.ActionsIdentity{Commit: mainSHA, RunID: "112233", CheckRunID: "445566"}
	err := r.observed.record(binding{project: e.Project, repository: e.Repository, repositoryID: e.RepositoryID, workflow: p.Workflow,
		run: e.RunID, attempt: e.RunAttempt, ref: "refs/pull/42/merge", merge: e.MergeSHA,
		checkURL: "https://api.github.com/repos/" + e.Repository + "/check-runs/9876"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	batch := func(invalid string) {
		t.Helper()
		api.fakeGitHub[jobsPath] = string(marshal(t, page))
		api.reads.Store(0)
		api.sessions.Store(0)
		done := make(chan bool, len(checks))
		for _, check := range checks {
			go func() {
				_, err := r.confirmCheck(t.Context(), check, planner)
				done <- (err != nil) == (check.Check == invalid)
			}()
		}
		for range checks {
			if !<-done {
				t.Error("one check affected a sibling verdict")
			}
		}
		if api.sessions.Load() != 1 {
			t.Fatal("sibling checks did not share one installation session")
		}
		if got := api.reads.Load(); got != 10 {
			t.Fatalf("expected one fresh inventory, got %d GitHub reads", got)
		}
	}
	batch("")
	// Simultaneous requests from distinct planner jobs must read separately.
	api.reads.Store(0)
	api.sessions.Store(0)
	done := make(chan error, 2)
	for _, id := range []string{"445566", "445567"} {
		other := planner
		other.CheckRunID = id
		go func() {
			_, err := r.confirmCheck(t.Context(), checks[0], other)
			done <- err
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if api.sessions.Load() != 2 {
		t.Fatal("distinct planners shared one installation session")
	}
	if got := api.reads.Load(); got != 20 {
		t.Fatalf("distinct planners made %d reads, want 20", got)
	}
	page.Jobs[1].Steps[0].Conclusion = "skipped"
	batch("unit")
	page.Jobs[1].Steps[0].Conclusion = "success"
	checks[1].ToolchainSHA256 = strings.Repeat("0", 64)
	batch("unit-audio")
	checks[1].ToolchainSHA256 = hash(marshal(t, toolchain{Files: fixtureTools().Files, Labels: p.Labels["unit-audio"]}))
	checks[2].CheckRunID = checks[0].CheckRunID
	batch("tooling")
}

// A later batch cannot rely on the first batch's GitHub reads, even when
// the earlier receipts are already in the store.
type delayedEvidence struct{ fakeGitHub }

func (a delayedEvidence) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.RequestURI(), historyPath) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	return a.fakeGitHub.RoundTrip(req)
}

func TestResolveConcurrentStoreAndStaggeredEvidence(t *testing.T) {
	e, p, api, page, checks := siblingFixture(t)
	api.fakeGitHub[jobsPath] = string(marshal(t, page))
	ctx := t.Context()
	store, err := artifact.Open(ctx, t.TempDir(), 16<<20, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h := &handler{
		inflight: make(chan struct{}, 8), maxAge: MaxAge,
		registry: Registry{Store: store, Policy: p, GitHub: api, Signer: priv, PublicKey: pub, reads: make(chan struct{}, 6)},
	}
	r := &h.registry
	mint := issuer(t, r)
	if err := r.observe(ctx, mint("observe", prClaims(e, "42"))); err != nil {
		t.Fatal(err)
	}
	token := mint("resolve", nil)
	batch := func(group []Expected) {
		t.Helper()
		done := make(chan error, len(group))
		for _, check := range group {
			go func() {
				body, err := r.Resolve(ctx, token, check, MaxAge)
				if err == nil {
					_, err = Verify(body, pub, check, time.Now(), MaxAge)
				}
				done <- err
			}()
		}
		for range group {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}

	batch(checks[:3])
	r.GitHub = delayedEvidence{api.fakeGitHub}
	var logs bytes.Buffer
	r.diagnostics.writer.Wait()
	r.diagnostics.logger = log.New(&logs, "", 0)
	slow, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	req := httptest.NewRequestWithContext(slow, "POST", ResolvePath, bytes.NewReader(marshal(t, checks[3])))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	r.diagnostics.writer.Wait()
	if w.Code != 404 || w.Body.Len() != 0 || !strings.Contains(logs.String(), `check="fallow" result=github_read deadline=true`) {
		t.Fatal("slow evidence must miss with an operator-only deadline reason")
	}
	key, err := p.coordinate(checks[3])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.load(ctx, key); err != artifact.ErrNotFound {
		t.Fatal("failed evidence wrote a receipt", err)
	}
	r.GitHub = api
	batch(checks)
	read := mint("read", nil)
	for _, check := range checks {
		if _, err := r.Lookup(ctx, read, check, MaxAge); err != nil {
			t.Errorf("%s receipt not readable: %v", check.Check, err)
		}
	}
}

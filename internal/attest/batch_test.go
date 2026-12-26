package attest

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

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
		e := example()
		p := testPolicy(e)
		for _, name := range []string{"unit", "unit-audio", "tooling", "desktop"} {
			p.Labels[name] = []string{"linux-" + name}
			p.Steps[name] = map[string]int{"Build": 1, "Proof": 1}
		}
		testSiblingChecks(t, e, p)
	})
}

func testSiblingChecks(t *testing.T, e Expected, p Policy) {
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

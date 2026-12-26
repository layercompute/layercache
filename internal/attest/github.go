package attest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/layercache/layercache/internal/githubauth"
	"golang.org/x/sync/errgroup"
)

// github reads only fixed GitHub API routes built from validated coordinates.
// The caller cannot supply an API endpoint, credentials, or assertion body.
func (r *Registry) github(ctx context.Context, path string, out any) error {
	_, raw := out.(string)
	body, err := r.readGitHub(ctx, path, raw)
	if err != nil {
		return err
	}
	if want, raw := out.(string); raw {
		if hash(body) != want {
			return errors.New("unapproved workflow contents")
		}
		return nil
	}
	return json.Unmarshal(body, out)
}

func (r *Registry) readGitHub(ctx context.Context, path string, raw bool) ([]byte, error) {
	if r.reads != nil {
		select {
		case r.reads <- struct{}{}:
			defer func() { <-r.reads }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubauth.DefaultAPIURL+"/repos/"+r.Policy.Repository+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if raw {
		req.Header.Set("Accept", "application/vnd.github.raw+json")
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := r.GitHub.RoundTrip(req)
	if err != nil {
		return nil, errors.New("GitHub attestation evidence unavailable")
	}
	defer res.Body.Close()
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if res.StatusCode != http.StatusOK || err != nil || len(body) > limit {
		return nil, errors.New("incomplete GitHub attestation evidence")
	}
	return body, nil
}

type repo struct {
	ID   json.Number `json:"id"`
	Name string      `json:"full_name"`
}
type revision struct {
	SHA string `json:"sha"`
}
type run struct {
	ID                              json.Number `json:"id"`
	Attempt                         json.Number `json:"run_attempt"`
	Event, Status, Conclusion, Path string
	Repository                      repo
	HeadRepo                        repo      `json:"head_repository"`
	HeadSHA                         string    `json:"head_sha"`
	Number                          uint64    `json:"run_number"`
	HeadBranch                      string    `json:"head_branch"`
	StartedAt                       time.Time `json:"run_started_at"`
	UpdatedAt                       time.Time `json:"updated_at"`
}
type job struct {
	CheckURL string `json:"check_run_url"`
	Labels   []string
	ID       json.Number
	RunID    json.Number `json:"run_id"`
	Attempt  json.Number `json:"run_attempt"`
	HeadSHA  string      `json:"head_sha"`

	Name, Status, Conclusion string
	CompletedAt              time.Time `json:"completed_at"`
	Steps                    []struct{ Name, Status, Conclusion string }
}

func (j job) passed(name string, want int) bool {
	count := 0
	for _, s := range j.Steps {
		if s.Name == name {
			if s.Status != "completed" || s.Conclusion != "success" {
				return false
			}
			count++
		}
	}
	return name != "" && want > 0 && count == want
}

type commit struct {
	SHA, Message string
	Tree         revision
	Parents      []revision
	Committer    struct{ Name string }
	Verification struct{ Verified bool }
}

type pull struct {
	Number     json.Number `json:"number"`
	MergedAt   time.Time   `json:"merged_at"`
	MergeSHA   string      `json:"merge_commit_sha"`
	Base, Head struct {
		SHA, Ref string
		Repo     repo
	}
}

type jobs struct {
	Total int `json:"total_count"`
	Jobs  []job
}

// runEvidence is shared only while GitHub reads for this planner and exact
// PR attempt are in progress. It contains no per-check verdict or receipt.
type runEvidence struct {
	current   func(context.Context) bool
	page      jobs
	head, ref string
	tools     toolchain
}

type confirmedCheck struct {
	completed time.Time
	current   func(context.Context) bool
}

func (r *Registry) confirmCheck(ctx context.Context, e Expected, planner githubauth.ActionsIdentity) (confirmedCheck, error) {
	// All fields were validated before admission. Only the job name, job ID
	// and label-dependent toolchain digest differ between sibling checks.
	key := strings.Join([]string{
		e.Project, e.Repository, e.RepositoryID, e.Scope, e.PolicySHA256, r.Policy.Workflow,
		planner.RunID, planner.CheckRunID, planner.Commit, e.BaseSHA, e.TreeSHA, e.MergeSHA,
		e.WorkflowSHA256, e.RunID, e.RunAttempt,
	}, "\x00")
	result, err, _ := r.runs.Do(key, func() (any, error) { return r.confirmRun(ctx, e, planner.Commit) })
	if err != nil {
		return confirmedCheck{}, err
	}
	if err := ctx.Err(); err != nil {
		return confirmedCheck{}, err
	}
	run := result.(runEvidence)
	completed, err := run.page.validate(e, run.head, r.Policy, run.tools)
	if err != nil {
		return confirmedCheck{}, err
	}
	// GitHub can report the same head for PRs targeting different branches.
	// Match the unique full gate from the validated job inventory to its
	// independently observed PR identity, even when returning a stored receipt.
	for _, j := range run.page.Jobs {
		if j.Name == "check" && r.observed.matches(binding{
			project: e.Project, repository: e.Repository, repositoryID: e.RepositoryID, workflow: r.Policy.Workflow,
			run: e.RunID, attempt: e.RunAttempt, ref: run.ref,
			merge: e.MergeSHA, checkURL: j.CheckURL,
		}, time.Now()) {
			return confirmedCheck{completed, run.current}, nil
		}
	}
	return confirmedCheck{}, errors.New("missing or expired full PR job observation")
}

// The GitHub push token names the new main commit. Relay checks the event's
// exact before SHA and excludes forced pushes. A rebase may add multiple
// commits, so the base must be an ancestor rather than the immediate parent.
func (r *Registry) confirmRun(ctx context.Context, e Expected, mainSHA string) (runEvidence, error) {
	var zero runEvidence
	// One short-lived installation token per in-flight planner batch. Never
	// copy the registry's locks or retain a token in the shared registry.
	var current func(context.Context) bool
	if provider, ok := r.GitHub.(interface {
		BeginEvidence(context.Context) (http.RoundTripper, func(context.Context) bool, error)
	}); ok {
		reader, live, err := provider.BeginEvidence(ctx)
		if err != nil || reader == nil || live == nil {
			return zero, errors.New("GitHub installation unavailable")
		}
		current = live
		r = &Registry{Policy: r.Policy, GitHub: reader, reads: r.reads}
	}
	var main, merge commit
	var prs []pull
	var page jobs
	var comparison struct {
		Status string
		Behind *int `json:"behind_by"`
	}
	requests := []struct {
		route string
		out   any
	}{
		{"/git/commits/" + mainSHA, &main},
		{"/git/commits/" + e.MergeSHA, &merge},
		{"/commits/" + mainSHA + "/pulls?per_page=2", &prs},
		{"/compare/" + e.BaseSHA + "..." + mainSHA + "?per_page=1", &comparison},
		{"/contents/" + r.Policy.Workflow + "?ref=" + e.BaseSHA, e.WorkflowSHA256},
		{"/contents/" + r.Policy.Workflow + "?ref=" + e.MergeSHA, e.WorkflowSHA256},
		{"/actions/runs/" + e.RunID + "/attempts/" + e.RunAttempt + "/jobs?per_page=100", &page},
	}
	// Bound API fan-out within the planner deadline. No retries on a miss.
	group, work := errgroup.WithContext(ctx)
	group.SetLimit(3)
	var tc toolchain
	group.Go(func() error {
		var err error
		tc, err = r.toolchain(work, e.TreeSHA)
		return err
	})
	for _, req := range requests {
		group.Go(func() error { return r.github(work, req.route, req.out) })
	}
	if err := group.Wait(); err != nil {
		return zero, err
	}
	if main.SHA != mainSHA || main.Tree.SHA != e.TreeSHA || comparison.Status != "ahead" || comparison.Behind == nil || *comparison.Behind != 0 {
		return zero, errors.New("main ancestry or tree mismatch")
	}
	// A merged Actions run may have an empty pull_requests array. Consult
	// the commit association, never the name or contents of a PR artifact.
	repository := repo{json.Number(e.RepositoryID), e.Repository}
	if len(prs) != 1 || prs[0].MergedAt.IsZero() || prs[0].MergeSHA != mainSHA || prs[0].Base.Ref != "main" ||
		prs[0].Head.Repo != repository || prs[0].Base.Repo != repository || !gitSHA.MatchString(prs[0].Head.SHA) {
		return zero, errors.New("ambiguous or missing merged pull request")
	}
	head := prs[0].Head.SHA
	if merge.SHA != e.MergeSHA || merge.Tree.SHA != e.TreeSHA || len(merge.Parents) != 2 ||
		merge.Parents[0].SHA != e.BaseSHA || merge.Parents[1].SHA != head || !merge.Verification.Verified || merge.Committer.Name != "GitHub" ||
		merge.Message != "Merge "+head+" into "+e.BaseSHA {
		return zero, errors.New("invalid GitHub PR merge")
	}
	// Read the latest run last. Include all states so a pending or failed
	// rerun cannot be hidden behind a successful receipt.
	var history struct {
		Total int   `json:"total_count"`
		Runs  []run `json:"workflow_runs"`
	}
	route := "/actions/workflows/" + path.Base(r.Policy.Workflow) + "/runs?head_sha=" + head + "&per_page=100"
	if err := r.github(ctx, route, &history); err != nil {
		return zero, err
	}
	if history.Total == 0 || history.Total != len(history.Runs) || history.Total > 100 {
		return zero, errors.New("incomplete workflow history")
	}
	// Reruns retain the original run ID and number. Order attempts by
	// execution time and reject overlapping updates or an unfinished peer.
	var chosen run
	seen := make(map[json.Number]bool)
	numbers := make(map[uint64]bool)
	for _, candidate := range history.Runs {
		if candidate.HeadSHA != head || candidate.Number == 0 || numbers[candidate.Number] || candidate.ID == "" || seen[candidate.ID] ||
			candidate.Status != "completed" || candidate.StartedAt.IsZero() || candidate.UpdatedAt.Before(candidate.StartedAt) {
			return zero, errors.New("ambiguous workflow history")
		}
		seen[candidate.ID] = true
		numbers[candidate.Number] = true
		if candidate.ID.String() == e.RunID {
			chosen = candidate
		}
	}
	ref := "refs/pull/" + prs[0].Number.String() + "/merge"
	// Actions can qualify the run path with a ref. The signed observation
	// still requires this exact PR merge ref, even for an @main path.
	file, suffix, qualified := strings.Cut(chosen.Path, "@")
	if file != r.Policy.Workflow || (qualified && suffix != "main" && suffix != "refs/heads/main" && suffix != ref) {
		return zero, errors.New("unexpected workflow path or ref")
	}
	if chosen.Attempt.String() != e.RunAttempt || chosen.HeadBranch == "" || chosen.HeadBranch != prs[0].Head.Ref ||
		chosen.Event != "pull_request" || chosen.Conclusion != "success" ||
		chosen.Repository != repository || chosen.HeadRepo != repository {
		return zero, errors.New("ineligible pull request run or attempt")
	}
	for _, other := range history.Runs {
		if other.ID != chosen.ID && (!other.StartedAt.Before(chosen.StartedAt) || other.UpdatedAt.After(chosen.UpdatedAt)) {
			return zero, errors.New("newer or concurrent workflow attempt")
		}
	}
	return runEvidence{current: current, page: page, head: head, ref: ref, tools: tc}, nil
}

func (page jobs) validate(e Expected, head string, policy Policy, tc toolchain) (time.Time, error) {
	var zero time.Time
	if page.Total != len(page.Jobs) || page.Total > 100 {
		return zero, errors.New("incomplete PR job inventory")
	}
	var completed time.Time
	full := false
	for _, j := range page.Jobs {
		if j.Name != "check" && j.Name != e.Check {
			continue
		}
		if j.RunID.String() != e.RunID || j.Attempt.String() != e.RunAttempt || j.HeadSHA != head ||
			j.Status != "completed" || j.Conclusion != "success" || j.CompletedAt.IsZero() || j.CompletedAt.After(time.Now()) {
			return zero, errors.New("ineligible PR job")
		}
		if j.Name == "check" {
			if full || !j.passed("Full PR "+e.MergeSHA, 1) {
				return zero, errors.New("missing or ambiguous full PR marker")
			}
			full = true
		} else {
			if !completed.IsZero() || j.ID.String() != e.CheckRunID {
				return zero, errors.New("ambiguous test job")
			}
			if !tc.matches(j.Labels, policy.Labels[e.Check], e.ToolchainSHA256) {
				return zero, errors.New("job labels or toolchain digest mismatch")
			}
			for step, count := range policy.Steps[e.Check] {
				if !j.passed(step, count) {
					return zero, errors.New("missing required test step")
				}
			}
			completed = j.CompletedAt
		}
	}
	if !full || completed.IsZero() {
		return zero, errors.New("required PR job missing")
	}
	return completed, nil
}

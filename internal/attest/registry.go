package attest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/githubauth"
	"golang.org/x/sync/singleflight"
)

const Integration = "ci-attestation"

const resolutionBudget = 4 * time.Second

var workflowPath = regexp.MustCompile(`^\.github/workflows/[A-Za-z0-9_-]+\.ya?ml$`)

// Policy is installed by the project operator, never supplied in a request.
// Steps maps approved GitHub job names to required step names and exact multiplicities.
type Policy struct {
	Project           string                    `json:"project"`
	Repository        string                    `json:"repository"`
	RepositoryID      string                    `json:"repositoryId"`
	Workflow          string                    `json:"workflow"`
	PolicySHA256      string                    `json:"policySha256"`
	RunnerEnvironment string                    `json:"runnerEnvironment"`
	Labels            map[string][]string       `json:"labels"`
	Steps             map[string]map[string]int `json:"steps"`
}

var errPlanner = errors.New("untrusted attestation planner")

// GitHub uses immutable subjects after a repository transfer. Reconstruct the
// entire subject from the configured repository and verified claims. Never
// strip IDs or accept a custom subject that merely ends in the right context.
func (p Policy) matchesSubject(id githubauth.ActionsIdentity, suffix string) bool {
	if id.Repository != p.Repository || id.RepositoryID != p.RepositoryID {
		return false
	}
	if id.Subject == "repo:"+p.Repository+":"+suffix {
		return true
	}
	owner, repo, ok := strings.Cut(p.Repository, "/")
	return ok && id.RepositoryOwner == owner && id.RepositoryOwnerID != "" &&
		id.Subject == "repo:"+owner+"@"+id.RepositoryOwnerID+"/"+repo+"@"+p.RepositoryID+":"+suffix
}

type Registry struct {
	Policy    Policy
	Store     *artifact.Store
	Signer    ed25519.PrivateKey
	PublicKey ed25519.PublicKey
	// GitHub is a server-owned authenticated transport, never a request option.
	GitHub      http.RoundTripper
	OIDC        *githubauth.OIDCVerifier
	observed    observations
	diagnostics resolveDiagnostics
	reads       chan struct{}
	runs        singleflight.Group
}

func (p Policy) coordinate(e Expected) (artifact.Key, error) {
	key, err := e.Key()
	if err != nil {
		return artifact.Key{}, err
	}
	if p.Project != e.Project || p.Repository != e.Repository || p.RepositoryID != e.RepositoryID ||
		!workflowPath.MatchString(p.Workflow) || len(p.Steps[e.Check]) == 0 || e.Check == "check" || e.Scope != "full-pull-request" ||
		p.PolicySHA256 != e.PolicySHA256 || !approvedLabels(p.Labels[e.Check]) {
		return artifact.Key{}, errors.New("check outside project attestation policy")
	}
	return artifact.Key{Project: p.Project, Integration: Integration, Compatibility: "v1", Native: key}, nil
}

// Resolve allows a protected main planner to request evidence immediately
// after auto-merge. The planner supplies only identifiers, never a verdict.
// The signer rechecks the current PR attempt even on a storage hit.
func (r *Registry) Resolve(ctx context.Context, token string, e Expected, maxAge time.Duration) ([]byte, error) {
	return r.resolve(ctx, token, e, maxAge, true)
}

// Lookup performs the same checks without permission to issue on a miss.
func (r *Registry) Lookup(ctx context.Context, token string, e Expected, maxAge time.Duration) ([]byte, error) {
	return r.resolve(ctx, token, e, maxAge, false)
}

func (r *Registry) resolve(ctx context.Context, token string, e Expected, maxAge time.Duration, issue bool) ([]byte, error) {
	trace := resolveTrace{start: time.Now(), result: "policy"}
	if issue {
		defer func() { r.diagnostics.report(trace, errors.Is(ctx.Err(), context.DeadlineExceeded)) }()
	}
	key, err := r.Policy.coordinate(e)
	if err != nil {
		return nil, err
	}
	trace.result = "unavailable"
	if r.Store == nil || r.OIDC == nil || r.GitHub == nil || len(r.PublicKey) != ed25519.PublicKeySize || token == "" || maxAge <= 0 || maxAge > MaxAge {
		return nil, errors.New("attestation registry unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, resolutionBudget)
	defer cancel()
	op := "read"
	if issue {
		op = "resolve"
	}
	trace.result = "planner"
	started := time.Now()
	id, err := r.OIDC.Verify(ctx, token, githubauth.ProjectAudience(e.Project)+"/attestations/v1/"+op, time.Now())
	trace.oidc = time.Since(started)
	const main = "refs/heads/main"
	if err != nil || !r.Policy.matchesSubject(id, "ref:"+main) || id.EventName != "push" ||
		id.Ref != main || !gitSHA.MatchString(id.Commit) || id.WorkflowRef != e.Repository+"/"+r.Policy.Workflow+"@"+main ||
		(id.JobWorkflowRef != "" && id.JobWorkflowRef != id.WorkflowRef) || id.RunAttempt != "1" ||
		(id.RunnerEnvironment != "github-hosted" && id.RunnerEnvironment != "self-hosted") || id.RunnerEnvironment != r.Policy.RunnerEnvironment {
		return nil, errPlanner
	}
	trace.check = e.Check // policy and planner are verified
	trace.result = "observation_missing"
	if !r.observed.hasAttempt(e, time.Now()) {
		return nil, artifact.ErrNotFound
	}
	started = time.Now()
	check, err := r.confirmCheck(ctx, e, id)
	trace.evidence = time.Since(started)
	if err != nil {
		trace.result = evidenceResult(err)
		return nil, err
	}
	trace.result = "connection"
	if check.current != nil && !check.current(ctx) {
		return nil, artifact.ErrNotFound
	}
	completed := check.completed
	trace.result = "load"
	started = time.Now()
	data, err := r.load(ctx, key)
	trace.load = time.Since(started)
	missing := errors.Is(err, artifact.ErrNotFound)
	if missing && issue && len(r.Signer) == ed25519.PrivateKeySize {
		trace.result = "issue"
		data, err = encode(r.Signer, Predicate{e, "success", completed.UTC(), completed.UTC().Add(MaxAge)})
	}
	if err != nil {
		return nil, err
	}
	trace.result = "verify"
	p, err := Verify(data, r.PublicKey, e, time.Now(), maxAge)
	if err != nil {
		return nil, err
	}
	if !p.CompletedAt.Equal(completed) {
		return nil, errors.New("job completion does not match GitHub")
	}
	if missing {
		trace.result = "store"
		started = time.Now()
		_, _, err = r.Store.PutVerified(ctx, key, artifact.Metadata{}, bytes.NewReader(data), hash(data))
		trace.store = time.Since(started)
		if err != nil {
			return nil, err
		}
	}
	trace.result = "context"
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	trace.result = "connection"
	if check.current != nil && !check.current(ctx) {
		return nil, artifact.ErrNotFound
	}
	// A slow flush or connection check can cross an expiry boundary.
	trace.result = "context"
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := time.Now()
	trace.result = "observation_binding"
	if !r.observed.matches(check.observation, now) {
		return nil, artifact.ErrNotFound
	}
	trace.result = "verify"
	if !p.fresh(now, maxAge) {
		return nil, artifact.ErrNotFound
	}
	trace.result = "hit"
	if missing {
		trace.result = "issued"
	}
	return data, nil
}

func (r *Registry) load(ctx context.Context, key artifact.Key) ([]byte, error) {
	_, reader, err := r.Store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, MaxBytes+1))
}

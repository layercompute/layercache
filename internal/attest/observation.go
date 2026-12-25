package attest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/layercache/layercache/internal/githubauth"
)

const observationLifetime = 2 * time.Hour
const maxObservations = 1024

var mergeRef = regexp.MustCompile(`^refs/pull/[1-9][0-9]{0,19}/merge$`)

// Only the registry owns these observations. Ordinary artifact writers cannot
// populate them. Losing the process or reaching capacity costs a cache miss.
type observations struct {
	mu     sync.Mutex
	expiry map[binding]time.Time
}

type binding struct {
	project, repository, repositoryID, workflow string
	run, attempt, ref, merge, checkURL          string
}

func (s *observations) record(b binding, issued time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.expiry == nil {
		s.expiry = make(map[binding]time.Time)
	}
	for key, until := range s.expiry {
		if !now.Before(until) {
			delete(s.expiry, key)
		}
	}
	if _, found := s.expiry[b]; found {
		return nil
	}
	if len(s.expiry) >= maxObservations {
		return errors.New("observation capacity reached")
	}
	s.expiry[b] = issued.Add(observationLifetime)
	return nil
}

// A negative result avoids unnecessary GitHub reads after a restart or
// skipped observer. A positive result still requires the exact PR and job.
func (s *observations) hasAttempt(e Expected, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for b, until := range s.expiry {
		if now.Before(until) && b.project == e.Project && b.repositoryID == e.RepositoryID && b.run == e.RunID && b.attempt == e.RunAttempt && b.merge == e.MergeSHA {
			return true
		}
	}
	return false
}

func (s *observations) matches(b binding, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Before(s.expiry[b])
}

// observe accepts no caller-supplied run coordinates or result. The PR job
// can only record where GitHub ran it. Success is checked later via Actions.
func (r *Registry) observe(ctx context.Context, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	p := r.Policy
	now := time.Now()
	id, err := r.OIDC.Verify(ctx, token, githubauth.ProjectAudience(p.Project)+"/attestations/v1/observe", now)
	if err != nil || id.Repository != p.Repository || id.RepositoryID != p.RepositoryID ||
		id.Subject != "repo:"+p.Repository+":pull_request" || id.EventName != "pull_request" ||
		!mergeRef.MatchString(id.Ref) || !gitSHA.MatchString(id.Commit) ||
		id.WorkflowRef != p.Repository+"/"+p.Workflow+"@"+id.Ref ||
		(id.JobWorkflowRef != "" && id.JobWorkflowRef != id.WorkflowRef) || id.RunnerEnvironment != p.RunnerEnvironment {
		return errPlanner
	}
	// Read additional claims only from the exact JWT just verified. Leave the
	// shared Actions verifier and the claims required by other routes alone.
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	var claims map[string]json.RawMessage
	var base, workflowSHA string
	var issued int64
	if err != nil || decode(payload, &claims) != nil ||
		json.Unmarshal(claims["base_ref"], &base) != nil || base != "main" ||
		json.Unmarshal(claims["workflow_sha"], &workflowSHA) != nil || workflowSHA != id.Commit ||
		json.Unmarshal(claims["iat"], &issued) != nil || issued <= 0 {
		return errPlanner
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.observed.record(binding{
		project: p.Project, repository: id.Repository, repositoryID: id.RepositoryID, workflow: p.Workflow,
		run: id.RunID, attempt: id.RunAttempt, ref: id.Ref, merge: id.Commit,
		checkURL: githubauth.DefaultAPIURL + "/repos/" + id.Repository + "/check-runs/" + id.CheckRunID,
	}, time.Unix(issued, 0))
}

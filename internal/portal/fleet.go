package portal

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/layercache/layercache/internal/access"
	"github.com/layercache/layercache/internal/githubapp"
)

// Pairings are a control-plane allowlist. A verified connection can use
// its paired project but cannot redirect a build to another tenant.
type FleetConfig struct {
	CredentialSHA256 string      `json:"credentialSha256"`
	Pairings         []FleetPair `json:"pairings"`
}
type FleetPair struct {
	Team         string `json:"teamId"`
	Project      string `json:"project"`
	RepositoryID string `json:"repositoryId"`
	FleetProject string `json:"fleetProjectId"`
}

var (
	fleetID     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	fleetBuild  = regexp.MustCompile(`^b[0-9a-z]{4,24}$`)
	fleetKey    = regexp.MustCompile(`^xcr-derived-v1/[0-9a-f]{64}$`)
	fleetGradle = regexp.MustCompile(`^layerfleet-gradle-v1-[0-9a-f]{64}$`)
	fleetSHA    = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func (f *FleetConfig) valid() bool {
	if f == nil {
		return true
	}
	b, err := hex.DecodeString(f.CredentialSHA256)
	if err != nil || len(b) != sha256.Size || hex.EncodeToString(b) != f.CredentialSHA256 || len(f.Pairings) == 0 || len(f.Pairings) > 128 {
		return false
	}
	projects, workers := map[string]bool{}, map[string]bool{}
	for _, p := range f.Pairings {
		if !storageIDPattern.MatchString(p.Team) || !operatorProjectIDPattern.MatchString(p.Project) || !validRepositoryID(p.RepositoryID) || !fleetID.MatchString(p.FleetProject) || projects[p.Project] || workers[p.FleetProject] {
			return false
		}
		projects[p.Project], workers[p.FleetProject] = true, true
	}
	return true
}

func (f *FleetConfig) paired(team, project, repoID string) string {
	if f != nil {
		for _, pair := range f.Pairings {
			if pair.Team == team && pair.Project == project && pair.RepositoryID == repoID {
				return pair.FleetProject
			}
		}
	}
	return ""
}

// A verified connection can predate the operator pairing. Older rows may
// already pin a Fleet project. Never silently transfer those to a different one.
func (f *FleetConfig) forConnection(c connection) string {
	paired := f.paired(c.Team, c.Project, c.RepositoryID)
	if c.FleetProject != "" && c.FleetProject != paired {
		return ""
	}
	return paired
}

func (p *Portal) fleetCurrent(ctx context.Context, claims access.Claims) bool {
	app := p.app.Load()
	if p.cfg.Fleet == nil || app == nil || claims.Fleet == nil {
		return false
	}
	c, err := p.store.connection(ctx, claims.Project)
	paired := p.cfg.Fleet.forConnection(c)
	return err == nil && !p.repositoryMoved(c.RepositoryID) && c.AppID == app.ID() && c.Revision == claims.Fleet.Revision && paired != "" &&
		claims.Subject == "layerfleet:"+paired && claims.RepositoryID == c.RepositoryID &&
		(claims.Integration == "turbo" || claims.Integration == "gradle")
}

type fleetRequest struct {
	Project       string `json:"project"`
	FleetProject  string `json:"fleetProjectId"`
	RepositoryID  string `json:"repositoryId"`
	Repository    string `json:"repository"`
	Commit        string `json:"commit"`
	Tree          string `json:"tree"`
	Build         string `json:"buildId"`
	Integration   string `json:"integration"`
	Compatibility string `json:"compatibility"`
	Mode          string `json:"mode"`
	Key           string `json:"key,omitempty"`
}

func (in fleetRequest) valid() bool {
	return fleetID.MatchString(in.FleetProject) && fleetBuild.MatchString(in.Build) && operatorProjectIDPattern.MatchString(in.Project) && validRepositoryID(in.RepositoryID) &&
		repositoryPattern.MatchString(strings.ToLower(in.Repository)) && fleetSHA.MatchString(in.Commit) && fleetSHA.MatchString(in.Tree) && (in.Mode == "read" || in.Mode == "write") &&
		(in.Integration == "xcode" && in.Compatibility == "xcr-derived-data-v1" && fleetKey.MatchString(in.Key) || in.Integration == "gradle" && fleetGradle.MatchString(in.Compatibility) && in.Key == "")
}

func (p *Portal) fleetGrant(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sample := grantSample{integration: "-", mode: "-"}
	report := func(status int, result string) {
		sample.status, sample.result, sample.elapsed = status, result, time.Since(start)
		p.grantLog.report(sample)
	}
	reject := func(status int, result string) {
		w.WriteHeader(status)
		report(status, result)
	}

	// Authenticate before parsing the project or contacting GitHub.
	ctl := http.NewResponseController(w)
	_ = ctl.SetReadDeadline(time.Now().Add(3 * time.Second))
	if r.ProtoMajor == 1 {
		w.Header().Set("Connection", "close")
	}
	auth, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	digest := sha256.Sum256([]byte(auth))
	f := p.cfg.Fleet
	if !ok || len(r.Header.Values("Authorization")) != 1 || len(auth) < 32 || len(auth) > 256 || strings.ContainsAny(auth, " \t\r\n") || subtle.ConstantTimeCompare([]byte(hex.EncodeToString(digest[:])), []byte(f.CredentialSHA256)) != 1 {
		reject(401, "service_auth")
		return
	}
	var input fleetRequest
	if r.URL.RawQuery != "" || r.URL.RawPath != "" || readJSON(w, r, &input) != nil || !input.valid() {
		reject(400, "request")
		return
	}
	sample.integration, sample.mode = input.Integration, input.Mode
	_ = ctl.SetReadDeadline(time.Time{})
	w.Header().Del("Connection")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	c, err := p.store.connection(ctx, input.Project)
	app := p.app.Load()
	if err != nil || app == nil || p.repositoryMoved(c.RepositoryID) || input.FleetProject != f.forConnection(c) || input.RepositoryID != c.RepositoryID ||
		!strings.EqualFold(input.Repository, c.Repository) {
		reject(403, "pairing")
		return
	}
	phase := "installation"
	began := time.Now()
	gh, err := app.Open(ctx, c.Repository, c.RepositoryID, &c.Binding)
	sample.installation = time.Since(began)
	if err == nil {
		phase = "commit"
		began = time.Now()
		err = gh.VerifyCommit(ctx, input.Commit, input.Tree)
		sample.commit = time.Since(began)
	}
	if err != nil {
		if errors.Is(err, githubapp.ErrUnavailable) {
			reject(503, phase)
		} else {
			reject(403, phase)
		}
		return
	}
	now := time.Now().UTC()
	caps := []access.Capability{access.CapabilityRead}
	if input.Mode == "write" {
		caps = append(caps, access.CapabilityWrite)
	}
	claims := access.Claims{Subject: "layerfleet:" + input.FleetProject, RunID: input.Build, Project: c.Project, RepositoryID: c.RepositoryID, SourceCommit: input.Commit,
		Integration: input.Integration, Compatibility: input.Compatibility, Capabilities: caps, ExpiresAt: now.Add(15 * time.Minute), Fleet: &access.FleetScope{Revision: c.Revision}}
	if input.Integration == "xcode" {
		claims.Integration = "turbo"
		claims.Fleet.NativeKey, err = access.SnapshotNativeKey(c.Project, input.Compatibility, input.Key)
		if err != nil {
			reject(400, "native_key")
			return
		}
	}
	var secret string
	if err = p.store.db.QueryRowContext(ctx, "SELECT secret FROM lc_portal_projects WHERE id=$1 AND team_id=$2 AND repository_id=$3", c.Project, c.Team, c.RepositoryID).Scan(&secret); err != nil {
		reject(503, "project")
		return
	}
	if !p.fleetCurrent(ctx, claims) {
		reject(403, "connection_changed")
		return
	}
	token, err := access.MintCapabilityToken(secret, claims, now)
	if err != nil {
		reject(503, "mint")
		return
	}
	result := map[string]any{"version": 1, "project": c.Project, "integration": input.Integration, "compatibility": input.Compatibility, "mode": input.Mode, "token": token, "expiresAt": claims.ExpiresAt, "endpoint": p.cfg.Origin}
	if input.Integration == "xcode" {
		result["nativeKey"] = claims.Fleet.NativeKey
	}
	jsonResponse(w, 200, result)
	report(200, "issued")
}

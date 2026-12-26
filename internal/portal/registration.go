package portal

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/layercache/layercache/internal/githubapp"
)

// AppSetup is operator configuration. A dashboard admin cannot select the
// owner, the target organization, the redirect or the requested permissions.
type AppSetup struct {
	DashboardLogin bool   `json:"dashboardLogin,omitempty"`
	Organization   string `json:"organization"`
	OrganizationID int64  `json:"organizationId"`
	Operator       string `json:"operatorUserId"`
	Team           string `json:"teamId"`
}

func (s AppSetup) valid(c Config) bool {
	if c.App != nil || !strings.HasPrefix(c.Origin, "https://") || !loginPattern.MatchString(s.Organization) || s.OrganizationID <= 0 {
		return false
	}
	_, ok := s.owner(c.OperatorProjects)
	return ok
}

// Every imported project in a team must have the same configured owner.
// The shared profile can change independently through other login methods.
func (s AppSetup) owner(projects []OperatorProject) (User, bool) {
	for _, op := range projects {
		if op.TeamID == s.Team && op.Owner.ID == s.Operator {
			return op.Owner, true
		}
	}
	return User{}, false
}

func (s AppSetup) formURL() string {
	return "https://github.com/organizations/" + s.Organization + "/settings/apps/new"
}

type appRegistration struct {
	mu          sync.Mutex
	state, csrf string
	until       time.Time
	transport   http.RoundTripper
	pending     map[string]*pendingApp
}

func (p *Portal) setupOperator(session Session, team string) bool {
	s := p.cfg.AppSetup
	return s != nil && p.app.Load() == nil && s.Team == team && s.Operator == session.User.ID
}

func (p *Portal) registrationPurpose() string {
	s := p.cfg.AppSetup
	return fmt.Sprintf("%s/github-app/%s/%d", p.cfg.Origin, s.Organization, s.OrganizationID)
}

func (p *Portal) loadRegistration(ctx context.Context) error {
	if p.cfg.AppSetup == nil {
		return nil
	}
	var sealed string
	err := p.store.db.QueryRowContext(ctx, "SELECT sealed FROM lc_portal_app WHERE id=1").Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	value, err := p.unseal(sealed, p.registrationPurpose())
	var key githubapp.Registration
	if err != nil || json.Unmarshal([]byte(value), &key) != nil {
		return errors.New("cannot open registered GitHub App")
	}
	app, err := githubapp.New(key.ID, key.Slug, []byte(key.PEM), p.registration.transport)
	if err != nil {
		return err
	}
	p.activateRegistration(app, key)
	if p.passwords == nil && p.dashboardOAuth().id == "" {
		return errors.New("registered GitHub App lacks login credentials and no fallback is configured")
	}
	return nil
}

// Only the server consumes these credentials. Old registrations containing
// just the signing key continue serving installation reads.
func (p *Portal) activateRegistration(app *githubapp.App, key githubapp.Registration) {
	p.app.Store(app)
	if p.cfg.AppSetup.DashboardLogin && key.ClientID != "" && key.ClientSecret != "" {
		p.appLogin.Store(&dashboardOAuth{id: key.ClientID, secret: key.ClientSecret, app: true})
	}
}

func (p *Portal) beginRegistration(w http.ResponseWriter, r *http.Request, session Session) {
	if _, err := p.integrationAdmin(r, session); err != nil || !p.setupOperator(session, r.PathValue("team")) {
		fail(w, ErrDenied)
		return
	}
	if p.canBootstrap() {
		p.startBootstrap(w, r)
		return
	}
	a := &p.registration
	a.mu.Lock()
	defer a.mu.Unlock()
	if p.app.Load() != nil {
		fail(w, ErrConflict)
		return
	}
	a.state, a.csrf, a.until = randomID(""), session.CSRF, time.Now().Add(10*time.Minute)
	p.writeManifest(w, a.state, "/auth/github-app/"+url.PathEscape(p.cfg.AppSetup.Team))
}

func (p *Portal) writeManifest(w http.ResponseWriter, state, callback string) {
	s := p.cfg.AppSetup
	manifest := map[string]any{
		"name": "LayerCache Build Reader", "url": p.cfg.Origin, "public": true,
		"redirect_url":        p.cfg.Origin + callback,
		"default_permissions": map[string]string{"actions": "read", "contents": "read", "pull_requests": "read"},
		"default_events":      []string{},
	}
	if s.DashboardLogin {
		manifest["callback_urls"] = []string{p.cfg.Origin + "/auth/callback"}
		manifest["request_oauth_on_install"] = false
	}
	jsonResponse(w, 200, map[string]any{"action": s.formURL() + "?state=" + state, "manifest": manifest})
}

func (p *Portal) finishRegistration(w http.ResponseWriter, r *http.Request, session Session) {
	s := p.cfg.AppSetup
	if r.Method != "GET" || p.canBootstrap() || !p.setupOperator(session, r.PathValue("team")) {
		fail(w, ErrDenied)
		return
	}
	if _, err := p.integrationAdmin(r, session); err != nil {
		fail(w, ErrDenied)
		return
	}
	a := &p.registration
	a.mu.Lock()
	defer a.mu.Unlock()
	q := r.URL.Query()
	if p.app.Load() != nil || len(q["state"]) != 1 || len(q["code"]) != 1 || a.state == "" || q.Get("state") != a.state || a.csrf != session.CSRF || !time.Now().Before(a.until) {
		fail(w, ErrDenied)
		return
	}
	a.state, a.csrf = "", ""
	app, key, ok := p.convertRegistration(w, r, q.Get("code"))
	if !ok || !p.saveRegistration(w, r.Context(), app, key) {
		return
	}
	http.Redirect(w, r, "/teams/"+url.PathEscape(s.Team)+"/settings", http.StatusSeeOther)
}

func (p *Portal) convertRegistration(w http.ResponseWriter, r *http.Request, code string) (*githubapp.App, githubapp.Registration, bool) {
	s := p.cfg.AppSetup
	a := &p.registration
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	key, err := githubapp.Convert(ctx, a.transport, code, s.Organization, s.OrganizationID, p.cfg.Origin)
	if err != nil {
		http.Error(w, "GitHub App registration could not be verified. Check the organization before retrying.", 502)
		return nil, githubapp.Registration{}, false
	}
	app, err := githubapp.New(key.ID, key.Slug, []byte(key.PEM), a.transport)
	if err != nil {
		fail(w, ErrInvalid)
		return nil, githubapp.Registration{}, false
	}
	if !s.DashboardLogin {
		key.ClientID, key.ClientSecret = "", ""
	} else if strings.TrimSpace(key.ClientID) == "" || strings.TrimSpace(key.ClientSecret) == "" {
		http.Error(w, "GitHub did not supply the dashboard login credentials.", http.StatusBadGateway)
		return nil, githubapp.Registration{}, false
	}
	return app, key, true
}

func (p *Portal) saveRegistration(w http.ResponseWriter, ctx context.Context, app *githubapp.App, key githubapp.Registration) bool {
	s := p.cfg.AppSetup
	data, err := json.Marshal(key)
	if err != nil {
		fail(w, ErrInvalid)
		return false
	}
	sealed := p.seal(string(data), p.registrationPurpose())
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, err)
		return false
	}
	defer tx.Rollback()
	role, err := teamRole(ctx, tx, s.Team, s.Operator)
	if err != nil || role != "admin" {
		fail(w, ErrDenied)
		return false
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO lc_portal_app(id,sealed) VALUES(1,$1)", sealed); err != nil {
		fail(w, ErrConflict)
		return false
	}
	if err = audit(ctx, tx, s.Team, s.Operator, "integration.register", key.Slug); err != nil {
		fail(w, err)
		return false
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return false
	}
	p.activateRegistration(app, key)
	return true
}

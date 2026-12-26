package portal

import (
	"mime"
	"net/http"
	"time"

	"github.com/layercache/layercache/internal/githubapp"
)

// Only a verified manifest conversion can allocate a pending entry. The browser
// gets an opaque handle, never the App key or OAuth secret. Returning to the
// portal can restart authorization without creating another GitHub App.
type pendingApp struct {
	app   *githubapp.App
	key   githubapp.Registration
	until time.Time
}

func (p *Portal) canBootstrap() bool {
	s := p.cfg.AppSetup
	return s != nil && s.DashboardLogin && p.cfg.GitHubClientID == "" && p.app.Load() == nil
}

func (p *Portal) pendingRegistration(r *http.Request) (*pendingApp, string) {
	cookie, err := r.Cookie(p.cookieName("pending"))
	if err != nil || len(cookie.Value) != 48 || !p.canBootstrap() {
		return nil, ""
	}
	a := &p.registration
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := a.pending[cookie.Value]
	if entry == nil || !time.Now().Before(entry.until) {
		return nil, ""
	}
	return entry, cookie.Value
}

// Bind each one-use manifest state to a separate __Host cookie. Anonymous
// starts require an exact Origin and a non-simple request (no CORS allowed).
func (p *Portal) startBootstrap(w http.ResponseWriter, r *http.Request) {
	if !p.canBootstrap() {
		http.NotFound(w, r)
		return
	}
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" || r.Header.Get("Origin") != p.cfg.Origin {
		fail(w, ErrDenied)
		return
	}
	if entry, _ := p.pendingRegistration(r); entry != nil {
		jsonResponse(w, 200, map[string]bool{"resume": true})
		return
	}
	state, browser := randomID(""), randomID("")
	if err := p.store.SaveOAuth(r.Context(), "manifest:"+browser+":"+state, "manifest"); err != nil {
		fail(w, err)
		return
	}
	p.cookie(w, "manifest_"+state, browser, 600)
	p.writeManifest(w, state, "/auth/github-app/setup/return")
}

func (p *Portal) returnBootstrap(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	if r.Method != "GET" || !p.canBootstrap() || len(q["state"]) != 1 || len(state) != 48 || len(q["code"]) != 1 {
		fail(w, ErrDenied)
		return
	}
	name := "manifest_" + state
	cookie, err := r.Cookie(p.cookieName(name))
	if err != nil || len(cookie.Value) != 48 {
		fail(w, ErrDenied)
		return
	}
	if _, err := p.store.ConsumeOAuth(r.Context(), "manifest:"+cookie.Value+":"+state); err != nil {
		fail(w, ErrDenied)
		return
	}
	p.cookie(w, name, "", -1)
	if entry, _ := p.pendingRegistration(r); entry != nil {
		fail(w, ErrConflict)
		return
	}
	app, key, ok := p.convertRegistration(w, r, q.Get("code"))
	if !ok {
		return
	}
	id := randomID("")
	entry := &pendingApp{app: app, key: key, until: time.Now().Add(10 * time.Minute)}
	a := &p.registration
	a.mu.Lock()
	if !p.canBootstrap() || len(a.pending) >= 16 {
		a.mu.Unlock()
		fail(w, ErrConflict)
		return
	}
	if a.pending == nil {
		a.pending = make(map[string]*pendingApp)
	}
	a.pending[id] = entry
	a.mu.Unlock()
	time.AfterFunc(time.Until(entry.until), func() {
		a.mu.Lock()
		delete(a.pending, id)
		a.mu.Unlock()
	})
	p.cookie(w, "pending", id, 600)
	p.beginAuthorization(w, r, entry.oauth(), id)
}

func (a *pendingApp) oauth() dashboardOAuth {
	return dashboardOAuth{id: a.key.ClientID, secret: a.key.ClientSecret, app: true}
}

// The setup browser and OAuth state are independent secrets. A mismatch or
// cancellation can retry with a fresh PKCE challenge until the original TTL.
func bootstrapStateKey(browser, state string) string {
	return "setup:" + browser + ":" + state
}

func (p *Portal) commitBootstrap(w http.ResponseWriter, r *http.Request, entry *pendingApp) bool {
	a := &p.registration
	a.mu.Lock()
	defer a.mu.Unlock()
	if !p.canBootstrap() || !time.Now().Before(entry.until) {
		fail(w, ErrDenied)
		return false
	}
	if !p.saveRegistration(w, r.Context(), entry.app, entry.key) {
		return false
	}
	clear(a.pending)
	p.cookie(w, "pending", "", -1)
	return true
}

func loginDenied(w http.ResponseWriter, pending *pendingApp) {
	if pending == nil {
		fail(w, ErrDenied)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`<!doctype html><title>GitHub sign-in</title><h1>GitHub sign-in could not be verified</h1><p>Use the original GitHub account with team admin access. <a href="/auth/github">Retry in this browser</a> within ten minutes of creating the App. If setup expired, check the organization’s Apps before starting again.</p>`))
}

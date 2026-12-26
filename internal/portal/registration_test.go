package portal

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const testCode = "0123456789abcdef0123456789abcdef01234567"

type manifestFixture struct {
	*appFixture
	origin      string
	conversions int
}

func (f *manifestFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(req.URL.Path, "/app-manifests/") {
		return f.appFixture.RoundTrip(req)
	}
	f.conversions++
	if req.Method != "POST" || req.URL.String() != "https://api.github.com/app-manifests/"+testCode+"/conversions" || req.Header.Get("Authorization") != "" {
		f.t.Fatal("unexpected manifest conversion")
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(f.key)})
	body := fmt.Sprintf(`{"owner":{"login":"example","id":12345,"type":"Organization"},"external_url":%q,"permissions":%s,"events":[],"id":71,"slug":"cache-test","pem":%q,"client_id":"fixture-app-id","client_secret":"fixture-app-secret","webhook_secret":"unused-secret"}`, f.origin, appPermissions, key)
	switch f.failure {
	case "wrong origin":
		body = strings.Replace(body, f.origin, "https://other.invalid", 1)
	case "missing client":
		body = strings.Replace(body, "fixture-app-secret", "", 1)
	case "wrong org":
		body = strings.Replace(body, "12345", "99999", 1)
	case "excess permission":
		body = strings.Replace(body, "read", "write", 1)
	case "subscribed":
		body = strings.Replace(body, "[]", `["push"]`, 1)
	}
	return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestPasswordOperatorAppRegistration(t *testing.T) {
	q, _, _ := newPasswordPortal(t, false)
	own := operatorTestProject(t)
	q.p.cfg.OperatorProjects = []OperatorProject{own}
	if err := q.p.store.adoptOperatorProjects(t.Context(), q.p.cfg.OperatorProjects); err != nil {
		t.Fatal(err)
	}
	setup := &AppSetup{Organization: "example", OrganizationID: 12345, Operator: "1", Team: own.TeamID}
	if !setup.valid(q.p.cfg) {
		t.Fatal("valid owner refused")
	}
	q.p.cfg.AppSetup = setup
	_, api := appForTest(t)
	f := &manifestFixture{appFixture: api, origin: q.cfg.Origin}
	q.p.registration.transport = f
	first := passwordBrowser(t, q, initialTestPassword)
	other := passwordBrowser(t, q, initialTestPassword)
	path := "/api/teams/" + own.TeamID + "/integrations"
	start := path + "/manifest"
	requireStatus(t, q.request("POST", start, "", first, map[string]string{"X-CSRF-Token": "wrong"}), 403)
	requireStatus(t, q.request("POST", "/api/teams/other/integrations/manifest", "", first, nil), 403)
	setup.Operator = "2"
	if setup.valid(q.p.cfg) {
		t.Fatal("allowed global registration by unrelated admin")
	}
	requireStatus(t, q.request("POST", start, "", first, nil), 403)
	setup.Operator = "1"
	begin := func() string {
		w := q.request("POST", start, "", first, nil)
		requireStatus(t, w, 200)
		result := decodeQA[struct {
			Action   string
			Manifest map[string]any
		}](t, w)
		action, err := url.Parse(result.Action)
		if err != nil || !strings.HasPrefix(result.Action, "https://github.com/organizations/example/settings/apps/new?state=") || len(action.Query().Get("state")) != 48 || !strings.Contains(w.Header().Get("Content-Security-Policy"), setup.formURL()) {
			t.Fatal("manifest target")
		}
		if result.Manifest["callback_urls"] != nil || result.Manifest["public"] != true || result.Manifest["redirect_url"] != q.cfg.Origin+"/auth/github-app/"+own.TeamID || result.Manifest["hook_attributes"] != nil {
			t.Fatal("unexpected manifest")
		}
		perms, _ := json.Marshal(result.Manifest["default_permissions"])
		if string(perms) != `{"actions":"read","contents":"read","pull_requests":"read"}` {
			t.Fatal("unexpected permissions")
		}
		return "/auth/github-app/" + own.TeamID + "?code=" + testCode + "&state=" + action.Query().Get("state")
	}
	callback := begin()
	requireStatus(t, q.request("GET", callback, "", nil, nil), 401)
	requireStatus(t, q.request("GET", callback, "", other, nil), 403)
	requireStatus(t, q.request("GET", callback+"x", "", first, nil), 403)
	q.p.registration.until = time.Now().Add(-time.Minute)
	requireStatus(t, q.request("GET", callback, "", first, nil), 403)
	if f.conversions != 0 {
		t.Fatal("unbound conversion")
	}
	for _, bad := range []string{"wrong org", "excess permission", "subscribed"} {
		f.failure = bad
		callback = begin()
		requireStatus(t, q.request("GET", callback, "", first, nil), 502)
		requireStatus(t, q.request("GET", callback, "", first, nil), 403)
	}
	f.failure = ""
	callback = begin()
	w := q.request("GET", callback, "", first, nil)
	requireStatus(t, w, 303)
	if w.Header().Get("Location") != "/teams/"+own.TeamID+"/settings" || f.conversions != 4 {
		t.Fatal("registration redirect or replay")
	}
	requireStatus(t, q.request("GET", callback, "", first, nil), 403)
	requireStatus(t, q.request("POST", start, "", first, nil), 403)
	var sealed string
	if err := q.p.store.db.QueryRow("SELECT sealed FROM lc_portal_app").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	settings := q.request("GET", path, "", first, nil)
	requireStatus(t, settings, 200)
	if !strings.Contains(settings.Body.String(), "https://github.com/apps/cache-test/installations/new") || strings.Contains(settings.Body.String(), "registrationOrganization\":\"example") {
		t.Fatal("missing install action or registration still enabled")
	}
	for _, v := range []string{"PRIVATE KEY", "unused-secret", testCode} {
		if strings.Contains(w.Body.String()+sealed+settings.Body.String(), v) {
			t.Fatal("registration leaked sensitive values")
		}
	}
	if _, err := q.p.decrypt(sealed); err == nil {
		t.Fatal("session decryption accepted App material")
	}
	// Registrations from before App login was enabled keep working.
	setup.DashboardLogin = true
	q.p.app.Store(nil)
	setup.OrganizationID++
	if q.p.loadRegistration(t.Context()) == nil {
		t.Fatal("rebound stored key to another organization")
	}
	setup.OrganizationID--
	if err := q.p.loadRegistration(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, q.request("GET", "/auth/github", "", nil, nil), 404)
	requireStatus(t, q.request("POST", path, `{"action":"connect","project":"outside"}`, first, nil), 403)
	connect := fmt.Sprintf(`{"action":"connect","project":%q}`, own.Config.ProjectID)
	q.p.cfg.OperatorProjects[0].RepositoryMoved = true
	if !strings.Contains(q.request("GET", path, "", first, nil).Body.String(), `"repositoryMoved":true`) {
		t.Fatal("moved binding hidden")
	}
	requireStatus(t, q.request("POST", path, connect, first, nil), 409)
	q.p.cfg.OperatorProjects[0].RepositoryMoved = false
	f.failure = "reader"
	requireStatus(t, q.request("POST", path, connect, first, nil), 403)
	f.failure = "personal"
	requireStatus(t, q.request("POST", path, connect, first, nil), 204)
	c, err := q.p.store.connection(t.Context(), own.Config.ProjectID)
	if err != nil || c.AccountID != 55 || c.Xcode || c.Gradle {
		t.Fatal("unverified account or builds enabled")
	}
	q.p.cfg.OperatorProjects = nil
	requireStatus(t, q.request("GET", path, "", first, nil), 403)
}

func TestAppDashboardLogin(t *testing.T) {
	q, accounts, _ := newPasswordPortal(t, false)
	own := operatorTestProject(t)
	q.p.cfg.OperatorProjects = []OperatorProject{own}
	if err := q.p.store.adoptOperatorProjects(t.Context(), q.p.cfg.OperatorProjects); err != nil {
		t.Fatal(err)
	}
	// This user's ordinary membership must never leak into an imported session.
	if _, err := q.p.store.CreateTeam(t.Context(), "1", "Other"); err != nil {
		t.Fatal(err)
	}
	setup := &AppSetup{Organization: "example", OrganizationID: 12345, Operator: "1", Team: own.TeamID, DashboardLogin: true}
	q.p.cfg.AppSetup = setup
	// Production construction must reject our synthetic OAuth endpoints before
	// loading credentials. Only the test instance uses the local GitHub fixture.
	cfg := q.p.cfg
	cfg.PasswordAccountsFile = accounts
	if instance, err := New(t.Context(), cfg); err == nil {
		instance.Close()
		t.Fatal("custom endpoints accepted App credentials")
	} else if !strings.Contains(err.Error(), "github.com endpoints") {
		t.Fatal(err)
	}
	_, api := appForTest(t)
	f := &manifestFixture{appFixture: api, origin: q.cfg.Origin}
	q.p.registration.transport = f
	fallback := q.p.passwords
	q.p.passwords = nil
	path := "/api/teams/" + own.TeamID + "/integrations"
	public := func(ready bool) {
		t.Helper()
		w := q.request("GET", "/api/public-config", "", nil, nil)
		config := decodeQA[struct {
			GitHubClientID                string
			GitHubAppLogin, PasswordLogin bool
		}](t, w)
		if config.PasswordLogin != (q.p.passwords != nil) || config.GitHubClientID != "" || config.GitHubAppLogin != ready || strings.Contains(w.Body.String(), "fixture-app-") {
			t.Fatal("incorrect public login or device configuration")
		}
	}
	public(false)
	requireStatus(t, q.request("GET", "/auth/github", "", nil, nil), 404)
	const startPath = "/auth/github-app/setup"
	headers := map[string]string{"Origin": q.cfg.Origin, "Content-Type": "application/json"}
	requireStatus(t, q.request("POST", startPath, "", nil, nil), 403)
	requireStatus(t, q.request("POST", startPath, "", nil, map[string]string{"Origin": "https://other.invalid", "Content-Type": "application/json"}), 403)
	requireStatus(t, q.request("POST", startPath, "", nil, map[string]string{"Origin": q.cfg.Origin, "Content-Type": "text/plain"}), 403)
	setup.DashboardLogin = false
	requireStatus(t, q.request("POST", startPath, "", nil, headers), 404)
	setup.DashboardLogin = true
	untouched := func() {
		t.Helper()
		var count int
		if err := q.p.store.db.QueryRow("SELECT (SELECT count(*) FROM lc_portal_app)+(SELECT count(*) FROM lc_portal_sessions)").Scan(&count); err != nil || count != 0 || q.p.app.Load() != nil || q.p.appLogin.Load() != nil {
			t.Fatal("activated registration or session before verified operator admin")
		}
	}
	begin := func() (string, *browserQA) {
		t.Helper()
		start := q.request("POST", startPath, "", nil, headers)
		requireStatus(t, start, 200)
		result := decodeQA[struct {
			Action   string
			Manifest struct {
				Callbacks    []string `json:"callback_urls"`
				Redirect     string   `json:"redirect_url"`
				InstallOAuth *bool    `json:"request_oauth_on_install"`
			}
		}](t, start)
		m := result.Manifest
		if len(m.Callbacks) != 1 || m.Callbacks[0] != q.cfg.Origin+"/auth/callback" || m.Redirect != q.cfg.Origin+"/auth/github-app/setup/return" || m.InstallOAuth == nil || *m.InstallOAuth || !strings.HasPrefix(result.Action, setup.formURL()+"?state=") {
			t.Fatal("unexpected manifest")
		}
		action, err := url.Parse(result.Action)
		if err != nil {
			t.Fatal(err)
		}
		c := start.Result().Cookies()[0]
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 600 || strings.Contains(start.Body.String(), c.Value) || strings.Contains(start.Body.String(), own.TeamID) {
			t.Fatal("manifest browser binding")
		}
		return "/auth/github-app/setup/return?code=" + testCode + "&state=" + action.Query().Get("state"), &browserQA{cookie: c}
	}
	route, browser := begin()
	secondRoute, other := begin()
	requireStatus(t, q.request("GET", route, "", other, nil), 403)
	requireStatus(t, q.request("GET", route+"&state=extra", "", browser, nil), 403)
	if f.conversions != 0 {
		t.Fatal("unbound exchange")
	}
	for _, bad := range []string{"wrong org", "wrong origin", "missing client", "excess permission", "subscribed"} {
		f.failure = bad
		badRoute, badBrowser := begin()
		requireStatus(t, q.request("GET", badRoute, "", badBrowser, nil), 502)
		requireStatus(t, q.request("GET", badRoute, "", badBrowser, nil), 403)
	}
	f.failure = ""
	authorize := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		requireStatus(t, w, 302)
		u, err := url.Parse(w.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		v := u.Query()
		if v.Has("scope") || v.Get("client_id") != "fixture-app-id" || v.Get("code_challenge_method") != "S256" || !strings.HasPrefix(v.Get("state"), "setup-") || strings.Contains(w.Header().Get("Location")+w.Body.String(), "fixture-app-secret") {
			t.Fatal("expected independent App authorization")
		}
		q.mu.Lock()
		q.challenge = v.Get("code_challenge")
		q.mu.Unlock()
		return "/auth/callback?state=" + v.Get("state")
	}
	convert := func(route string, b *browserQA) (string, *browserQA) {
		t.Helper()
		w := q.request("GET", route, "", b, nil)
		callback := authorize(w)
		requireStatus(t, q.request("GET", route, "", b, nil), 403)
		for _, c := range w.Result().Cookies() {
			if c.Name == q.p.cookieName("pending") && c.HttpOnly && c.Secure && c.MaxAge == 600 {
				return callback, &browserQA{cookie: c}
			}
		}
		t.Fatal("missing pending cookie")
		return "", nil
	}
	stale, expired := convert(secondRoute, other)
	callbackURL, pending := convert(route, browser)
	untouched()
	public(false)
	requireStatus(t, q.request("GET", callbackURL+"&code=alice", "", expired, nil), 403)
	requireStatus(t, q.request("GET", callbackURL+"&code=alice", "", nil, nil), 403)
	q.p.registration.mu.Lock()
	q.p.registration.pending[expired.cookie.Value].until = time.Now().Add(-time.Minute)
	q.p.registration.mu.Unlock()
	requireStatus(t, q.request("GET", stale+"&code=alice", "", expired, nil), 403)
	requireStatus(t, q.request("GET", callbackURL+"&code=recycled", "", pending, nil), 403)
	requireStatus(t, q.request("GET", callbackURL+"&code=alice", "", pending, nil), 403)
	untouched()
	if !strings.Contains(q.request("GET", "/api/public-config", "", pending, nil).Body.String(), `"githubAppPending":true`) || !strings.Contains(q.request("POST", startPath, "", pending, headers).Body.String(), `"resume":true`) {
		t.Fatal("retry would create another App")
	}
	retry := func() string { return authorize(q.request("GET", "/auth/github", "", pending, nil)) }
	requireStatus(t, q.request("GET", retry()+"&error=access_denied", "", pending, nil), 403)
	requireStatus(t, q.request("GET", retry()+"&code=bob", "", pending, nil), 403)
	// Other clients can refresh the shared profile independently of the
	// configured import and the account verified during App authorization.
	profile := func(login string) {
		t.Helper()
		if err := q.p.store.UpsertUser(t.Context(), User{ID: own.Owner.ID, Login: login}); err != nil {
			t.Fatal(err)
		}
	}
	profile("renamed")
	requireStatus(t, q.request("GET", retry()+"&code=renamed", "", pending, nil), 403)
	untouched()
	setRole := func(role string) {
		if _, err := q.p.store.db.Exec("UPDATE lc_portal_members SET role=$1 WHERE team_id=$2 AND user_id='1'", role, own.TeamID); err != nil {
			t.Fatal(err)
		}
	}
	setRole("reader")
	requireStatus(t, q.request("GET", retry()+"&code=alice", "", pending, nil), 403)
	untouched()
	setRole("admin")
	success := retry() + "&code=alice"
	finish := q.request("GET", success, "", pending, nil)
	requireStatus(t, finish, 303)
	if finish.Header().Get("Location") != "/teams/"+own.TeamID+"/settings" || f.conversions != 7 {
		t.Fatal("wrong settings destination or duplicate conversion")
	}
	requireStatus(t, q.request("GET", success, "", pending, nil), 403)
	requireStatus(t, q.request("POST", startPath, "", nil, headers), 404)
	var initial *browserQA
	for _, c := range finish.Result().Cookies() {
		if c.Name == q.p.cookieName("session") {
			initial = &browserQA{cookie: c}
		}
	}
	// The profile still has the wrong login when the first session loads.
	requireStatus(t, q.request("GET", path, "", initial, nil), 200)
	q.p.passwords = fallback
	first := passwordBrowser(t, q, initialTestPassword)
	public(true)
	var sealed string
	if err := q.p.store.db.QueryRow("SELECT sealed FROM lc_portal_app").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	value, err := q.p.unseal(sealed, q.p.registrationPurpose())
	if err != nil || strings.Contains(sealed, "fixture-app-") || !strings.Contains(value, "fixture-app-secret") || strings.Contains(value, "unused-secret") {
		t.Fatal("credential storage")
	}
	q.p.appLogin.Store(nil)
	q.p.app.Store(nil)
	if err = q.p.loadRegistration(t.Context()); err != nil {
		t.Fatal(err)
	}
	public(true)
	callback := func(user string, want int) *browserQA {
		t.Helper()
		cookie, query := q.begin()
		if query.Has("scope") || query.Get("client_id") != "fixture-app-id" || query.Get("redirect_uri") != q.cfg.Origin+"/auth/callback" || query.Get("client_secret") != "" {
			t.Fatal("unscoped App login expected")
		}
		route := "/auth/callback?state=" + query.Get("state") + "&code=" + user
		b := &browserQA{cookie: cookie}
		requireStatus(t, q.request("GET", route, "", nil, nil), 403)
		finish := q.request("GET", route, "", b, nil)
		requireStatus(t, finish, want)
		requireStatus(t, q.request("GET", route, "", b, nil), 403)
		if want != 303 {
			return nil
		}
		if finish.Header().Get("Location") != "/teams/"+own.TeamID+"/settings" {
			t.Fatal("lost operator settings route")
		}
		for _, c := range finish.Result().Cookies() {
			if c.Name == q.p.cookieName("session") && c.Secure && c.HttpOnly && c.MaxAge > 0 && c.MaxAge < 3600 {
				session, err := q.p.store.Session(t.Context(), c.Value)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = q.p.decrypt(session.EncryptedToken); err == nil {
					t.Fatal("legacy OAuth accepted App-only session")
				}
				return &browserQA{cookie: c, csrf: session.CSRF}
			}
		}
		t.Fatal("missing bounded App session")
		return nil
	}
	profile("renamed")
	callback("renamed", 403)
	callback("recycled", 403)
	callback("bob", 403)
	q.mu.Lock()
	q.tokenExpiresIn = 3600
	q.mu.Unlock()
	second := callback("alice", 303)
	profile("stale")
	info := q.request("GET", "/api/session", "", second, nil)
	requireStatus(t, info, 200)
	current := decodeQA[struct {
		User                                              User
		AuthMethod                                        string
		CanChangePassword, CanCreateTeam, CanManageGitHub bool
		Projects                                          []Project
		Teams                                             []Team
	}](t, info)
	if current.User != own.Owner || current.AuthMethod != "github-app" || current.CanChangePassword || current.CanCreateTeam || current.CanManageGitHub || len(current.Teams) != 1 || current.Teams[0].ID != own.TeamID || len(current.Projects) != 1 || current.Projects[0].ID != own.Config.ProjectID {
		t.Fatal("App session exceeded or lost operator scope")
	}
	raw, err := q.p.store.Session(t.Context(), second.cookie.Value)
	if err != nil || raw.User.Login != "stale" {
		t.Fatal("App session mutated the shared profile")
	}
	raw.User.ID = "2"
	if q.p.authenticateSession(&raw) == nil {
		t.Fatal("App marker accepted a different session owner")
	}
	profile(own.Owner.Login)
	settings := q.request("GET", path, "", second, nil)
	requireStatus(t, settings, 200)
	if strings.Contains(info.Body.String()+settings.Body.String(), "fixture-app-") || !strings.Contains(settings.Body.String(), own.Config.ProjectID) {
		t.Fatal("settings projection")
	}
	for _, route := range []string{"/api/teams", "/api/teams/" + own.TeamID + "/invitations", "/api/teams/" + own.TeamID + "/projects", "/api/password/change"} {
		requireStatus(t, q.request("POST", route, "{}", second, nil), 403)
	}
	setup.DashboardLogin = false
	public(false)
	requireStatus(t, q.request("GET", path, "", second, nil), 401)
	requireStatus(t, q.request("GET", path, "", first, nil), 200)
	requireStatus(t, q.request("GET", "/auth/github", "", nil, nil), 404)
	if q.p.app.Load() == nil {
		t.Fatal("login toggle disabled installation reads")
	}
	setup.DashboardLogin = true
	q.p.cfg.GitHubClientID, q.p.cfg.GitHubClientSecret = q.cfg.GitHubClientID, q.cfg.GitHubClientSecret
	_, legacy := q.begin()
	if legacy.Get("client_id") != q.cfg.GitHubClientID || legacy.Get("scope") != "read:user repo" {
		t.Fatal("legacy provider displaced")
	}
	q.p.cfg.GitHubClientID, q.p.cfg.GitHubClientSecret = "", ""
	if _, err = q.p.store.db.Exec("DELETE FROM lc_portal_members WHERE team_id=$1", own.TeamID); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, q.request("GET", path, "", second, nil), 403)
	callback("alice", 403)
}

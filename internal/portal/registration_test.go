package portal

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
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
	body := fmt.Sprintf(`{"owner":{"login":"example","id":12345,"type":"Organization"},"external_url":%q,"permissions":%s,"events":[],"id":71,"slug":"cache-test","pem":%q,"client_secret":"unused-secret","webhook_secret":"unused-secret"}`, f.origin, appPermissions, key)
	switch f.failure {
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
		if result.Manifest["public"] != true || result.Manifest["redirect_url"] != q.cfg.Origin+"/auth/github-app/"+own.TeamID || result.Manifest["hook_attributes"] != nil {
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
	q.p.app.Store(nil)
	setup.OrganizationID++
	if q.p.loadRegistration(t.Context()) == nil {
		t.Fatal("rebound stored key to another organization")
	}
	setup.OrganizationID--
	if err := q.p.loadRegistration(t.Context()); err != nil {
		t.Fatal(err)
	}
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

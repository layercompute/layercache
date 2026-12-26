package portal

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/access"
	"github.com/layercache/layercache/internal/githubapp"
)

type appFixture struct {
	t               *testing.T
	key             *rsa.PrivateKey
	failure         string
	allRepositories bool
	calls           int
}

const appPermissions = `{"actions":"read","pull_requests":"read","contents":"read","metadata":"read"}`
const fixtureFleetSecret = "synthetic-fleet-control-plane-access"

func appForTest(t *testing.T) (*githubapp.App, *appFixture) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	api := &appFixture{t: t, key: key}
	gh, err := githubapp.New(71, "cache-test", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), api)
	if err != nil {
		t.Fatal(err)
	}
	return gh, api
}

func (f *appFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls++
	if req.URL.Host != "api.github.com" || req.URL.Scheme != "https" {
		f.t.Fatal("unexpected App origin")
	}
	token := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
	response := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	}
	path := req.URL.Path
	if path == "/repos/acme/alpha/installation" || path == "/app/installations/99/access_tokens" {
		parts := strings.Split(token, ".")
		if len(parts) != 3 {
			f.t.Fatal("missing app assertion")
		}
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
		payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var claims struct{ Iss, Iat, Exp int64 }
		if rsa.VerifyPKCS1v15(&f.key.PublicKey, crypto.SHA256, sum[:], signature) != nil || json.Unmarshal(payload, &claims) != nil || claims.Iss != 71 || claims.Exp <= time.Now().Unix() || claims.Exp-claims.Iat > 600 {
			f.t.Fatal("invalid app assertion")
		}
	} else if token != "fixture-installation-token" {
		f.t.Fatal("wrong API credential")
	}
	switch path {
	case "/repos/acme/alpha/installation":
		data := `{"id":99,"app_id":71,"app_slug":"cache-test","account":{"id":55,"login":"acme","type":"Organization"},"suspended_at":null,"repository_selection":"selected","permissions":` + appPermissions + `}`
		if f.failure == "unknown selection" {
			data = strings.Replace(data, "selected", "unknown", 1)
		} else if f.allRepositories {
			data = strings.Replace(data, "selected", "all", 1)
		}
		switch f.failure {
		case "personal":
			data = strings.Replace(data, "Organization", "User", 1)
		case "unsupported":
			data = strings.Replace(data, "Organization", "Enterprise", 1)
		case "wrong login":
			data = strings.Replace(data, "acme", "another", 1)
		case "moved":
			return response(301, "")
		case "uninstalled":
			return response(404, "")
		case "offline":
			return response(503, "")
		case "suspended":
			data = strings.Replace(data, "null", `"2026"`, 1)
		case "wrong app":
			data = strings.Replace(data, "71", "72", 1)
		case "different account":
			data = strings.Replace(data, "55", "66", 1)
		case "write":
			data = strings.Replace(data, "read", "write", 1)
		case "changed installation":
			data = strings.Replace(data, "99", "98", 1)
		}
		return response(200, data)
	case "/app/installations/99/access_tokens":
		b, err := io.ReadAll(req.Body)
		if err != nil || req.Method != "POST" || string(b) != `{"permissions":{"actions":"read","contents":"read","pull_requests":"read"},"repository_ids":[123]}` {
			f.t.Fatal("token scope was not limited to this repository and three reads")
		}
		// Keep the owner ID in the timestamp too, so a change to the wrong field fails this test.
		expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Minute).Add(55 * time.Second)
		repoID, ownerID := 123, 55
		switch f.failure {
		case "wrong owner":
			ownerID = 56
		case "wrong repo":
			repoID = 124
		}
		data := fmt.Sprintf(`{"token":"fixture-installation-token","expires_at":%q,"permissions":%s,"repository_selection":"selected","repositories":[{"id":%d,"full_name":"acme/alpha","owner":{"id":%d,"login":"acme"}}]}`, expiry.Format(time.RFC3339), appPermissions, repoID, ownerID)
		switch f.failure {
		case "all token":
			data = strings.Replace(data, "selected", "all", 1)
		case "missing token selection":
			data = strings.Replace(data, `"repository_selection":"selected",`, "", 1)
		case "extra repo":
			data = strings.Replace(data, "[{", `[{}, {`, 1)
		case "token scope":
			data = strings.Replace(data, "read", "write", 1)
		case "expired":
			return response(201, `{"token":"fixture-installation-token"}`)
		}
		return response(201, data)
	case "/repos/acme/alpha/collaborators/alice/permission":
		if f.failure == "reader" {
			return response(200, `{"permission":"read","user":{"id":1,"login":"alice"}}`)
		}
		if f.failure == "renamed" {
			return response(200, `{"permission":"admin","user":{"id":3,"login":"alice"}}`)
		}
		return response(200, `{"permission":"admin","user":{"id":1,"login":"alice"}}`)
	case "/repos/acme/alpha/git/commits/" + strings.Repeat("a", 40):
		return response(200, fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, strings.Repeat("a", 40), strings.Repeat("b", 40)))
	default:
		f.t.Fatal("unexpected GitHub request")
	}
	return nil, nil
}

func TestAppConnectionAndFleetGrants(t *testing.T) {
	for _, selection := range []string{"selected", "all"} {
		t.Run(selection, func(t *testing.T) {
			testAppConnectionAndFleetGrants(t, selection)
		})
	}
}

func testAppConnectionAndFleetGrants(t *testing.T, selection string) {
	app, api := appForTest(t)
	api.allRepositories = selection == "all"
	digest := sha256.Sum256([]byte(fixtureFleetSecret))
	cfg := &FleetConfig{CredentialSHA256: hex.EncodeToString(digest[:]), Pairings: []FleetPair{{Team: "team-example", Project: "example", RepositoryID: "123", FleetProject: "ios-qa"}}}
	q := newPortalQA(t, func(c *Config) { c.App = app; c.Fleet = cfg })
	alice, bob := q.login("alice"), q.login("bob")
	team := q.team(alice, "Team")
	project := q.project(alice, team, "acme/alpha")
	cfg.Pairings[0].Project, cfg.Pairings[0].Team = project.ID, team.ID
	mustJoin(t, q.p.store, "1", team.ID, "2", "writer")
	url := "/api/teams/" + team.ID + "/integrations"
	body := func(action, version string) string {
		return fmt.Sprintf(`{"project":%q,"revision":%q,"action":%q}`, project.ID, version, action)
	}
	connect := body("connect", "")
	requireStatus(t, q.request("GET", url, "", bob, nil), 403)
	requireStatus(t, q.request("POST", url, connect, bob, nil), 403)
	requireStatus(t, q.request("POST", url, connect, alice, map[string]string{"Origin": "https://other.invalid"}), 403)
	requireStatus(t, q.request("POST", url, connect, alice, map[string]string{"X-CSRF-Token": "wrong"}), 403)
	if api.calls != 0 {
		t.Fatal("unprivileged installation lookup")
	}
	for _, bad := range []string{"unsupported", "wrong login", "wrong owner", "moved", "uninstalled", "offline", "suspended", "unknown selection", "all token", "missing token selection", "wrong app", "different account", "write", "wrong repo", "extra repo", "token scope", "expired", "reader", "renamed"} {
		api.failure = bad
		before := api.calls
		w := q.request("POST", url, connect, alice, nil)
		if bad == "all token" || bad == "missing token selection" || bad == "extra repo" || bad == "token scope" {
			requireStatus(t, w, http.StatusForbidden)
			if api.calls != before+2 || !strings.Contains(w.Body.String(), "read-only access limited to acme/alpha") {
				t.Fatal("expected scoped token refusal before collaborator lookup")
			}
		}
		if w.Code < 400 || strings.Contains(w.Body.String(), "fixture-installation-token") {
			t.Fatal("invalid connection accepted", bad)
		}
	}
	api.failure = ""
	reader := q.p.ConfigureCheckReader(project.ID, project.Repository, "123")
	if _, _, err := reader.BeginEvidence(t.Context()); err == nil {
		t.Fatal("read before explicit connection")
	}
	cfg.Pairings[0].Project = "other" // Existing connection before operator pairing.
	requireStatus(t, q.request("POST", url, connect, alice, nil), 204)
	status := func() connection {
		w := q.request("GET", url, "", alice, nil)
		requireStatus(t, w, 200)
		if strings.Contains(w.Body.String(), "fixture-installation-token") || strings.Contains(w.Body.String(), fixtureFleetSecret) {
			t.Fatal("credential in projection")
		}
		rows := decodeQA[struct{ Projects []connection }](t, w).Projects
		if len(rows) != 1 {
			t.Fatal("wrong project count")
		}
		return rows[0]
	}
	c := status()
	if c.InstallationID != 99 || c.AccountID != 55 || c.Revision == "" {
		t.Fatal("incorrect initial settings")
	}
	requireStatus(t, q.request("POST", url, body("verify", c.Revision), alice, nil), 204)
	api.failure = "changed installation"
	if _, _, err := reader.BeginEvidence(t.Context()); err == nil {
		t.Fatal("accepted changed installation")
	}
	api.failure = ""
	x := fleetRequest{Project: project.ID, FleetProject: "ios-qa", RepositoryID: "123", Repository: project.Repository, Commit: strings.Repeat("a", 40), Tree: strings.Repeat("b", 40), Build: "b12345", Integration: "xcode", Compatibility: "xcr-derived-data-v1", Mode: "write", Key: "xcr-derived-v1/" + strings.Repeat("c", 64)}
	g := x
	g.Integration, g.Compatibility, g.Key = "gradle", "layerfleet-gradle-v1-"+strings.Repeat("d", 64), ""
	type grant struct {
		Token, NativeKey, Endpoint string
		ExpiresAt                  time.Time
	}
	samples := make(chan grantSample, 1)
	q.p.grantLog.out = samples
	issue := func(in fleetRequest, secret string, want int) grant {
		t.Helper()
		data, _ := json.Marshal(in)
		w := q.request("POST", "/v1/layerfleet/grants", string(data), nil, map[string]string{"Authorization": "Bearer " + secret})
		if w.Code != want {
			t.Fatalf("grant got %d want %d", w.Code, want)
		}
		var sample grantSample
		select {
		case sample = <-samples:
		default:
			t.Fatal("missing portal grant diagnostic")
		}
		if sample.status != want || sample.elapsed < sample.installation+sample.commit {
			t.Fatal("incorrect grant status or duration")
		}
		if want == 401 || want == 400 {
			if sample.integration != "-" || sample.mode != "-" {
				t.Fatal("unvalidated request fields reached diagnostics")
			}
		} else if sample.integration != in.Integration || sample.mode != in.Mode {
			t.Fatal("wrong validated integration or mode")
		}
		expected := map[int]string{401: "service_auth", 400: "request", 403: "pairing", 503: "installation", 200: "issued"}[want]
		if want == 403 && in.Tree != x.Tree {
			expected = "commit"
		}
		if want == 403 && api.failure == "uninstalled" {
			expected = "installation"
		}
		if sample.result != expected {
			t.Fatalf("grant result %q, want %q", sample.result, expected)
		}
		if want != 200 {
			if w.Body.Len() != 0 {
				t.Fatal("diagnostic exposed in response")
			}
			return grant{}
		}
		result := decodeQA[grant](t, w)
		if result.Token == "" || result.Endpoint != q.cfg.Origin || !result.ExpiresAt.After(time.Now()) || time.Until(result.ExpiresAt) > 15*time.Minute || strings.Contains(w.Body.String(), "fixture-installation-token") {
			t.Fatal("invalid grant response")
		}
		return result
	}
	issue(x, "invalid", 401)
	issue(x, fixtureFleetSecret, 403)
	issue(g, fixtureFleetSecret, 403)
	cfg.Pairings[0].Project = project.ID
	w := q.request("GET", url, "", alice, nil)
	if status().Revision != c.Revision || !strings.Contains(w.Body.String(), `"pairedFleetProjectId":"ios-qa"`) {
		t.Fatal("late pairing required a settings change")
	}
	requireStatus(t, q.request("POST", url, body("builds", c.Revision), alice, nil), 400)
	requireStatus(t, q.request("POST", url, body("disconnect", "stale"), alice, nil), 409)
	for _, change := range []func(*fleetRequest){
		func(in *fleetRequest) { in.RepositoryID = "124" }, func(in *fleetRequest) { in.FleetProject = "other" },
		func(in *fleetRequest) { in.Repository = "acme/other" }, func(in *fleetRequest) { in.Tree = strings.Repeat("d", 40) },
	} {
		bad := x
		change(&bad)
		issue(bad, fixtureFleetSecret, 403)
	}
	bad := x
	bad.Key = "other/" + strings.Repeat("c", 64)
	issue(bad, fixtureFleetSecret, 400)
	api.failure = "uninstalled"
	issue(x, fixtureFleetSecret, 403)
	api.failure = "offline"
	issue(g, fixtureFleetSecret, 503)
	api.failure = ""
	xg, gg := issue(x, fixtureFleetSecret, 200), issue(g, fixtureFleetSecret, 200)
	native, err := access.SnapshotNativeKey(project.ID, x.Compatibility, x.Key)
	if err != nil || xg.NativeKey != native || gg.NativeKey != "" {
		t.Fatal("wrong cache coordinates")
	}
	xp, gp := "/v8/artifacts/"+native, "/v1/gradle-cache/abc"
	get := func(method, path string, grant grant) *httptest.ResponseRecorder {
		auth := "Bearer " + grant.Token
		if strings.HasPrefix(path, "/v1/gradle-cache/") {
			auth = "Basic " + base64.StdEncoding.EncodeToString([]byte("layercache:"+grant.Token))
		}
		return q.request(method, path, "cache-data", nil, map[string]string{"Authorization": auth})
	}
	for path, token := range map[string]grant{xp: xg, gp: gg} {
		requireStatus(t, get("GET", path, token), 404)
		requireStatus(t, get("PUT", path, token), 200)
		w := get("GET", path, token)
		if w.Code != 200 || w.Body.String() != "cache-data" {
			t.Fatal("cache roundtrip failed", w.Code)
		}
	}
	head := get("HEAD", xp, xg)
	if head.Code != 200 || head.Header().Get("Content-Length") != "10" || !strings.HasPrefix(head.Header().Get("x-layercache-digest"), "sha256:") {
		t.Fatal("missing Xcode metadata")
	}
	for _, w := range []*httptest.ResponseRecorder{get("GET", xp+"extra", xg), get("GET", gp, xg), get("GET", xp, gg), get("GET", "/v1/status", xg), get("GET", xp+"?team=other", xg)} {
		if w.Code < 400 {
			t.Fatal("grant escaped native route")
		}
	}
	x.Mode, g.Mode = "read", "read"
	for path, token := range map[string]grant{xp: issue(x, fixtureFleetSecret, 200), gp: issue(g, fixtureFleetSecret, 200)} {
		if get("PUT", path, token).Code < 400 {
			t.Fatal("reader published")
		}
	}
	gh, active, err := reader.BeginEvidence(t.Context())
	if err != nil || !active(t.Context()) {
		t.Fatal("missing live evidence reader")
	}
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/acme/alpha/git/commits/"+x.Commit, nil)
	if resp, err := gh.RoundTrip(req); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}
	req.URL.Host = "other.invalid"
	if _, err := gh.RoundTrip(req); err == nil {
		t.Fatal("unexpected API host")
	}
	api.failure = "offline"
	requireStatus(t, q.request("POST", url, body("disconnect", status().Revision), alice, nil), 204)
	for path, token := range map[string]grant{xp: xg, gp: gg} {
		if get("GET", path, token).Code < 400 {
			t.Fatal("grant survived disconnect")
		}
	}
	if active(t.Context()) {
		t.Fatal("in-flight evidence survived disconnect")
	}
	api.failure = ""
	requireStatus(t, q.request("POST", url, connect, alice, nil), 204)
	issue(x, fixtureFleetSecret, 200)
	issue(g, fixtureFleetSecret, 200)
	cfg.Pairings[0].FleetProject = "other"
	retargeted := x
	retargeted.FleetProject = "other"
	issue(retargeted, fixtureFleetSecret, 403)
	cfg.Pairings[0].FleetProject = "ios-qa"
	if get("GET", xp, xg).Code < 400 {
		t.Fatal("old grant revived")
	}
}

func TestAppConnectionsAreIndependentAcrossTeams(t *testing.T) {
	app, _ := appForTest(t)
	q := newPortalQA(t, func(c *Config) { c.App = app })
	alice := q.login("alice")
	connect := func(name string) connection {
		team := q.team(alice, name)
		project := q.project(alice, team, "acme/alpha")
		body := fmt.Sprintf(`{"project":%q,"action":"connect"}`, project.ID)
		requireStatus(t, q.request("POST", "/api/teams/"+team.ID+"/integrations", body, alice, nil), 204)
		c, err := q.p.store.connection(t.Context(), project.ID)
		if err != nil || c.Team != team.ID {
			t.Fatal("missing or incorrect team connection", err)
		}
		return c
	}
	first, second := connect("First team"), connect("Second team")
	if first.Binding != second.Binding || first.RepositoryID != second.RepositoryID || first.Revision == second.Revision {
		t.Fatal("expected independent connections to the same installation and repository")
	}
	body := fmt.Sprintf(`{"project":%q,"action":"disconnect","revision":%q}`, first.Project, first.Revision)
	requireStatus(t, q.request("POST", "/api/teams/"+second.Team+"/integrations", body, alice, nil), 403)
	requireStatus(t, q.request("POST", "/api/teams/"+first.Team+"/integrations", body, alice, nil), 204)
	if c, err := q.p.store.connection(t.Context(), second.Project); err != nil || c != second {
		t.Fatal("disconnect changed the other team")
	}
}

func TestGrantDiagnosticsBounded(t *testing.T) {
	out := make(chan grantSample, 2*grantSampleLimit)
	d := grantDiagnostics{out: out}
	for range 2 * grantSampleLimit {
		d.report(grantSample{status: 401})
		d.report(grantSample{status: 200})
	}
	if len(out) != grantSampleLimit+1 {
		t.Fatalf("got %d samples", len(out))
	}
	d.until = time.Time{}
	d.report(grantSample{status: 401})
	d.report(grantSample{status: 200})
	if len(out) != grantSampleLimit+3 {
		t.Fatal("sampling window did not reset")
	}

	d.out = make(chan grantSample)
	done := make(chan struct{})
	go func() {
		d.report(grantSample{status: 200})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked log sink delayed a grant")
	}
}

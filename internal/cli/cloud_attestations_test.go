package cli

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/layercache/layercache/internal/attest"
	"github.com/layercache/layercache/internal/config"
	"github.com/layercache/layercache/internal/portal"
)

func TestCloudCheckAttestations(t *testing.T) {
	dir := t.TempDir()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := cloudAttestations{
		DeploymentFile:      filepath.Join(dir, "deployment"),
		SignerSeedFile:      filepath.Join(dir, "seed"),
		GitHubReadTokenFile: filepath.Join(dir, "read"),
	}
	policy := attest.Policy{
		Project: "github.com/example/app", Repository: "example/app", RepositoryID: "123",
		RunnerEnvironment: "self-hosted", Workflow: ".github/workflows/check.yml",
		PolicySHA256: strings.Repeat("a", 64), Labels: map[string][]string{"lint": {"linux"}},
		Steps: map[string]map[string]int{"lint": {"Lint": 1}},
	}
	data, err := json.Marshal(map[string]any{"policy": policy, "publicKey": base64.StdEncoding.EncodeToString(pub), "maxAgeSeconds": 3600})
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string][]byte{f.SignerSeedFile: key.Seed(), f.DeploymentFile: data} {
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	op := portal.OperatorProject{RepositoryID: "123", Config: config.Config{ProjectID: policy.Project, ActionsRepository: policy.Repository, ActionsDefaultRef: "refs/heads/main"}}
	cfg := portal.Config{DataDir: dir, OperatorProjects: []portal.OperatorProject{op}}
	h, store, err := f.open(t.Context(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{attest.ObservePath, attest.ResolvePath, attest.LookupPath} {
		req := httptest.NewRequest("POST", route, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 401 || w.Body.Len() != 0 {
			t.Fatal("missing OIDC accepted", route)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	appConfig := f
	appConfig.GitHubReadTokenFile = ""
	if _, _, err := appConfig.open(t.Context(), cfg, nil); err == nil {
		t.Fatal("reader not configured")
	}
	cfg.AppSetup = &portal.AppSetup{Organization: "example", OrganizationID: 1, Operator: "1", Team: "example"}
	_, appStore, err := appConfig.open(t.Context(), cfg, &portal.Portal{})
	if err != nil {
		t.Fatal(err)
	}
	if err = appStore.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.AppSetup = nil
	for _, change := range []func(*portal.OperatorProject){
		func(o *portal.OperatorProject) { o.RepositoryID = "124" },
		func(o *portal.OperatorProject) { o.Config.ProjectID = "unrelated" },
		func(o *portal.OperatorProject) { o.Config.ActionsRepository = "other/name" },
		func(o *portal.OperatorProject) { o.Config.ActionsDefaultRef = "refs/heads/release" },
	} {
		cfg.OperatorProjects[0] = op
		change(&cfg.OperatorProjects[0])
		if _, _, err := f.open(t.Context(), cfg, nil); err == nil {
			t.Fatal("operator mismatch accepted")
		}
	}
	cfg.OperatorProjects[0] = op
	for _, path := range []string{f.SignerSeedFile, f.DeploymentFile} {
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.open(t.Context(), cfg, nil); err == nil {
			t.Fatal("insecure file accepted")
		}
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(f.SignerSeedFile, make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.open(t.Context(), cfg, nil); err == nil {
		t.Fatal("wrong signer accepted")
	}
}

type checkTransport func(*http.Request) (*http.Response, error)

func (f checkTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCloudCheckReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	const api = "https://api.github.com/repos/example/app"
	var seen []string
	g := githubCheckReader{repository: "example/app", tokenFile: path, transport: checkTransport(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r.Header.Get("Authorization"))
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://elsewhere.invalid"}}}, nil
	})}
	read := func(method, url string, ok bool) {
		t.Helper()
		req, err := http.NewRequest(method, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.RoundTrip(req); (err == nil) != ok || req.Header.Get("Authorization") != "" {
			t.Fatal("unexpected read or credential mutation", url)
		}
	}
	read("GET", api+"/actions/runs", false)
	for _, v := range []string{"fixture1", "fixture2"} {
		if err := os.WriteFile(path, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
		read("GET", api+"/actions/runs", true)
	}
	read("POST", api+"/actions/runs", false)
	for _, url := range []string{"https://example.invalid/repos/example/app/jobs", api + "2/actions/runs", api + "/../other", strings.Replace(api, "https", "http", 1) + "/actions/runs"} {
		read("GET", url, false)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	read("GET", api+"/actions/runs", false)
	if strings.Join(seen, ",") != "Bearer fixture1,Bearer fixture2" {
		t.Fatal("credential was not scoped or rotated")
	}
}

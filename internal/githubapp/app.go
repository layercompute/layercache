// Package githubapp verifies GitHub installations and obtains
// short-lived read access to a single, already provisioned repository.
package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const api = "https://api.github.com"

var (
	ErrAccess      = errors.New("GitHub installation or permission unavailable")
	ErrTokenScope  = fmt.Errorf("%w: unverified single-repository grant", ErrAccess)
	ErrMoved       = errors.New("GitHub repository identity changed")
	ErrUnavailable = errors.New("GitHub verification unavailable")
	slugPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)
	repoPattern    = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9_.-]{1,100}$`)
	loginPattern   = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}$`)
)

type App struct {
	id        int64
	slug      string
	key       *rsa.PrivateKey
	transport http.RoundTripper
}

func New(id int64, slug string, data []byte, transport http.RoundTripper) (*App, error) {
	block, rest := pem.Decode(data)
	if transport == nil || id <= 0 || !slugPattern.MatchString(slug) || block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil, ErrAccess
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, _ = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		parsed, _ := x509.ParsePKCS8PrivateKey(block.Bytes)
		key, _ = parsed.(*rsa.PrivateKey)
	}
	if key == nil || key.N.BitLen() < 2048 || key.Validate() != nil {
		return nil, ErrAccess
	}
	return &App{id: id, slug: slug, key: key, transport: transport}, nil
}

func (a *App) ID() int64          { return a.id }
func (a *App) InstallURL() string { return "https://github.com/apps/" + a.slug + "/installations/new" }

func (a *App) jwt(now time.Time) (string, error) {
	enc := base64.RawURLEncoding.EncodeToString
	payload, _ := json.Marshal(map[string]int64{"iss": a.id, "iat": now.Add(-time.Minute).Unix(), "exp": now.Add(8 * time.Minute).Unix()})
	msg := enc([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc(payload)
	sum := sha256.Sum256([]byte(msg))
	signature, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", ErrUnavailable
	}
	return msg + "." + enc(signature), nil
}

type Binding struct {
	AppID          int64 `json:"appId"`
	InstallationID int64 `json:"installationId"`
	AccountID      int64 `json:"accountId"`
}

type account struct {
	ID          int64
	Login, Type string
}
type repository struct {
	ID    int64
	Name  string `json:"full_name"`
	Owner account
}

// Each session is used for one operation. Nothing persists the installation token.
type Session struct {
	Binding
	app         *App
	repo, token string
	expires     time.Time
}

func (a *App) request(ctx context.Context, token, path string, body any, out any) error {
	method, status := http.MethodGet, http.StatusOK
	var data []byte
	if body != nil {
		method, status = http.MethodPost, http.StatusCreated
		data, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, api+path, bytes.NewReader(data))
	if err != nil {
		return ErrAccess
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	// RoundTrip deliberately does not follow redirects, including repository moves.
	res, err := a.transport.RoundTrip(req)
	if err != nil {
		return ErrUnavailable
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 301, 302, 307, 308:
		return ErrMoved
	case 401, 403, 404, 422:
		return ErrAccess
	}
	if res.StatusCode != status {
		return ErrUnavailable
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil || len(b) > 1<<20 || json.Unmarshal(b, out) != nil {
		return ErrUnavailable
	}
	return nil
}

func permissionsOK(got map[string]string) bool {
	for key, v := range got {
		if v != "read" || (key != "actions" && key != "contents" && key != "pull_requests" && key != "metadata") {
			return false
		}
	}
	return got["actions"] == "read" && got["contents"] == "read" && got["pull_requests"] == "read"
}

// Open discovers an installation by repository, never by a browser-supplied
// installation ID. After connection every read must match the pinned binding.
func (a *App) Open(ctx context.Context, repo, id string, pinned *Binding) (*Session, error) {
	rid, err := strconv.ParseInt(id, 10, 64)
	owner, name, _ := strings.Cut(repo, "/")
	if err != nil || rid <= 0 || strconv.FormatInt(rid, 10) != id || !repoPattern.MatchString(repo) || name == "." || name == ".." {
		return nil, ErrAccess
	}
	jwt, err := a.jwt(time.Now())
	if err != nil {
		return nil, err
	}
	var install struct {
		ID          int64
		AppID       int64  `json:"app_id"`
		AppSlug     string `json:"app_slug"`
		Account     account
		Selection   string          `json:"repository_selection"`
		Suspended   json.RawMessage `json:"suspended_at"`
		Permissions map[string]string
	}
	path := "/repos/" + repo
	if err = a.request(ctx, jwt, path+"/installation", nil, &install); err != nil {
		return nil, err
	}
	b := Binding{a.id, install.ID, install.Account.ID}
	if install.ID <= 0 || install.AppID != a.id || install.AppSlug != a.slug || string(install.Suspended) != "null" || !permissionsOK(install.Permissions) {
		return nil, ErrAccess
	}
	if b.AccountID <= 0 || (install.Account.Type != "Organization" && install.Account.Type != "User") || !strings.EqualFold(install.Account.Login, owner) || pinned != nil && b != *pinned {
		return nil, ErrMoved
	}
	// Installation scope controls which repositories are eligible. Always
	// request a narrower token for exactly the configured numeric repository.
	if install.Selection != "selected" && install.Selection != "all" {
		return nil, ErrAccess
	}
	body := map[string]any{"repository_ids": []int64{rid}, "permissions": map[string]string{"actions": "read", "contents": "read", "pull_requests": "read"}}
	var result struct {
		Token        string
		Expires      time.Time `json:"expires_at"`
		Selection    string    `json:"repository_selection"`
		Permissions  map[string]string
		Repositories []repository
	}
	if err = a.request(ctx, jwt, "/app/installations/"+strconv.FormatInt(b.InstallationID, 10)+"/access_tokens", body, &result); err != nil {
		return nil, err
	}
	now := time.Now()
	if result.Token == "" || strings.ContainsAny(result.Token, " \r\n\t") || !result.Expires.After(now.Add(10*time.Second)) || result.Expires.After(now.Add(65*time.Minute)) {
		return nil, ErrAccess
	}
	if !permissionsOK(result.Permissions) || result.Selection != "selected" || len(result.Repositories) != 1 {
		return nil, ErrTokenScope
	}
	selected := result.Repositories[0]
	if selected.ID != rid || !strings.EqualFold(selected.Name, repo) || selected.Owner.ID != b.AccountID || !strings.EqualFold(selected.Owner.Login, owner) {
		return nil, ErrMoved
	}
	return &Session{Binding: b, app: a, repo: repo, token: result.Token, expires: result.Expires}, nil
}

func (s *Session) VerifyAdmin(ctx context.Context, login, userID string) error {
	if !loginPattern.MatchString(login) {
		return ErrAccess
	}
	var result struct {
		Permission string
		User       account
	}
	if err := s.app.request(ctx, s.token, "/repos/"+s.repo+"/collaborators/"+login+"/permission", nil, &result); err != nil {
		return err
	}
	if result.Permission != "admin" || result.User.ID <= 0 || strconv.FormatInt(result.User.ID, 10) != userID || !strings.EqualFold(result.User.Login, login) {
		return ErrAccess
	}
	return nil
}

var gitSHA = regexp.MustCompile(`^[a-f0-9]{40}$`)

func (s *Session) VerifyCommit(ctx context.Context, commit, tree string) error {
	if !gitSHA.MatchString(commit) || !gitSHA.MatchString(tree) {
		return ErrAccess
	}
	var got struct {
		SHA  string
		Tree struct{ SHA string }
	}
	if err := s.app.request(ctx, s.token, "/repos/"+s.repo+"/git/commits/"+commit, nil, &got); err != nil {
		return err
	}
	if got.SHA != commit || got.Tree.SHA != tree {
		return ErrAccess
	}
	return nil
}

func (s *Session) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL
	if req.Method != http.MethodGet || u.Scheme != "https" || u.Host != "api.github.com" || req.Host != u.Host || u.User != nil || u.Opaque != "" || u.RawPath != "" || !strings.HasPrefix(u.Path, "/repos/"+s.repo+"/") || strings.Contains(u.Path, "/../") || !s.expires.After(time.Now()) {
		return nil, ErrAccess
	}
	out := req.Clone(req.Context())
	out.Header.Set("Authorization", "Bearer "+s.token)
	return s.app.transport.RoundTrip(out)
}

// Registration is the only part of a manifest response retained by the portal.
// The portal stores the client credentials only for opted-in dashboard login.
type Registration struct {
	ID           int64
	Slug         string
	PEM          string
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
}

var conversionCode = regexp.MustCompile(`^[a-zA-Z0-9_-]{20,128}$`)

func Convert(ctx context.Context, transport http.RoundTripper, code, org string, orgID int64, origin string) (Registration, error) {
	if transport == nil || !conversionCode.MatchString(code) {
		return Registration{}, ErrAccess
	}
	var result struct {
		Registration
		Owner       account
		URL         string `json:"external_url"`
		Permissions map[string]string
		Events      []string
	}
	client := &App{transport: transport}
	if err := client.request(ctx, "", "/app-manifests/"+code+"/conversions", struct{}{}, &result); err != nil {
		return Registration{}, err
	}
	if result.Owner.Type != "Organization" || result.Owner.ID != orgID || !strings.EqualFold(result.Owner.Login, org) || strings.TrimSuffix(result.URL, "/") != origin || !permissionsOK(result.Permissions) || result.Events == nil || len(result.Events) > 0 {
		return Registration{}, ErrAccess
	}
	return result.Registration, nil
}

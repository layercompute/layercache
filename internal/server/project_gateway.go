package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/layercache/layercache/internal/access"
	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/config"
	"github.com/layercache/layercache/internal/telemetry"
)

// ProjectGatewayConfig is an explicit project allowlist, not dynamic discovery
// from untrusted request fields. Each project retains its own signing secret,
// persistence, quota and membership policy. Origin is the shared HTTPS origin.
type ProjectGatewayConfig struct {
	FleetCurrent                func(context.Context, access.Claims) bool
	PreserveExistingMemberships bool
	Authority                   ProjectAuthority
	StoragePool                 StoragePoolConfig
	Origin                      string
	Projects                    map[string]config.Config
	RegistryURL                 string
	RegistryUsername            string
	RegistryPassword            string
}

type ProjectGateway struct {
	fleetCurrent func(context.Context, access.Claims) bool
	mu           sync.RWMutex
	origin       string
	authority    ProjectAuthority
	closed       bool
	pool         StoragePoolConfig
	projects     map[string]*Server
	aliases      map[string]*Server
	registry     *httputil.ReverseProxy
	telemetry    *telemetry.Runtime
}

var projectAlias = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// Early denials do not reach the project mux. Resolve the known Turbo write
// routes without dispatching a handler or inspecting request data.
var gatewayTurboPatterns = []string{
	turboArtifactRoute, turboReportRoute, turboEventsRoute,
	turboBeginUploadRoute, turboCommitUploadRoute, turboCompleteReadRoute,
}

var gatewayTurboRoutes = func() *http.ServeMux {
	mux := http.NewServeMux()
	for _, route := range gatewayTurboPatterns {
		mux.Handle(route, http.NotFoundHandler())
	}
	return mux
}()

func NewProjectGateway(ctx context.Context, cfg ProjectGatewayConfig) (_ *ProjectGateway, err error) {
	if cfg.PreserveExistingMemberships && cfg.Authority != nil {
		return nil, errors.New("existing membership preservation cannot override a managed authority")
	}
	if err := cfg.StoragePool.validate(); err != nil {
		return nil, err
	}
	origin, err := url.Parse(cfg.Origin)
	if err != nil || origin.Host == "" || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" || origin.Path != "" ||
		(origin.Scheme != "https" && !(origin.Scheme == "http" && isGatewayLoopback(origin.Hostname()))) {
		return nil, errors.New("gateway origin must be an HTTPS origin, or loopback HTTP, without a path")
	}
	if (len(cfg.Projects) == 0 && cfg.Authority == nil) || len(cfg.Projects) > 128 {
		return nil, errors.New("gateway requires 1 to 128 projects")
	}
	gateway := &ProjectGateway{fleetCurrent: cfg.FleetCurrent, projects: map[string]*Server{}, aliases: map[string]*Server{}, pool: cfg.StoragePool, origin: cfg.Origin, authority: cfg.Authority}
	defer func() {
		if err != nil {
			_ = gateway.Close()
		}
	}()
	telemetryContext, cancelTelemetrySetup := context.WithTimeout(ctx, 5*time.Second)
	var telemetryErr error
	gateway.telemetry, telemetryErr = telemetry.NewFromEnvironment(telemetryContext, telemetry.Options{
		ServiceName: "layercache", Role: "team",
	})
	cancelTelemetrySetup()
	if telemetryErr != nil {
		log.Print("project gateway OpenTelemetry initialization degraded")
	}
	secrets := map[string]bool{}
	bazelBackends := map[string]bool{}
	for alias, project := range cfg.Projects {
		if !cfg.StoragePool.contains(project.DataDir) {
			return nil, errors.New("project data must be inside the bounded storage pool")
		}
		if !projectAlias.MatchString(alias) || project.Role != "team" {
			return nil, errors.New("gateway projects require valid aliases and Team Cache configurations")
		}
		if _, exists := gateway.projects[project.ProjectID]; exists || secrets[project.LocalToken] {
			return nil, errors.New("gateway projects must have distinct identities and signing secrets")
		}
		project.ActionsArchiveBaseURL = cfg.Origin
		if err := project.Validate(); err != nil {
			return nil, fmt.Errorf("invalid project %s configuration: %w", alias, err)
		}
		if project.BazelRemote != nil {
			if bazelBackends[project.BazelRemote.URL] {
				return nil, errors.New("projects must have dedicated Bazel cache backends")
			}
			bazelBackends[project.BazelRemote.URL] = true
		}
		var instance *Server
		var openErr error
		if cfg.PreserveExistingMemberships {
			instance, openErr = NewWithExistingMembership(ctx, project)
		} else {
			instance, openErr = NewWithProjectAuthority(ctx, project, cfg.Authority)
		}
		if openErr != nil {
			return nil, fmt.Errorf("open project %s: %w", alias, openErr)
		}
		instance.fleetCurrent = cfg.FleetCurrent
		instance.storagePool = cfg.StoragePool
		gateway.projects[project.ProjectID], gateway.aliases[alias] = instance, instance
		secrets[project.LocalToken] = true
	}
	if cfg.RegistryURL != "" {
		target, parseErr := url.Parse(cfg.RegistryURL)
		if parseErr != nil || target.Host == "" || target.User != nil || target.Path != "" || target.RawQuery != "" || target.Fragment != "" ||
			(target.Scheme != "https" && !(target.Scheme == "http" && isGatewayLoopback(target.Hostname()))) || cfg.RegistryUsername == "" || cfg.RegistryPassword == "" {
			return nil, errors.New("registry requires an HTTPS or loopback HTTP origin and protected backend credentials")
		}
		gateway.registry = &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				pr.Out.Host = target.Host
				pr.Out.Header.Del("Forwarded")
				pr.Out.Header.Del("X-Forwarded-For")
				pr.Out.Header.Del("X-Forwarded-Host")
				pr.Out.Header.Del("X-Forwarded-Proto")
				pr.Out.Header.Del("X-LayerCache-Project")
				pr.Out.SetBasicAuth(cfg.RegistryUsername, cfg.RegistryPassword)
			},
			ModifyResponse: func(response *http.Response) error {
				if response.StatusCode == http.StatusOK && response.Request.Method == http.MethodGet {
					if repo, _, ok := strings.Cut(strings.TrimPrefix(response.Request.URL.Path, "/v2/"), "/manifests/"); ok {
						gateway.pool.touchRegistry(repo, response.Header.Get("Docker-Content-Digest"))
					}
				}
				// Do not leak internal credentials, auth realms or upload origins.
				response.Header.Del("WWW-Authenticate")
				if location := response.Header.Get("Location"); location != "" {
					parsed, err := url.Parse(location)
					if err != nil || parsed.User != nil || parsed.Fragment != "" || (parsed.IsAbs() && (parsed.Scheme != target.Scheme || parsed.Host != target.Host)) || (!parsed.IsAbs() && parsed.Host != "") {
						return errors.New("invalid registry redirect")
					}
					alias := strings.Split(strings.TrimPrefix(response.Request.URL.Path, "/v2/"), "/")[0]
					if parsed.RawPath != "" || !strings.HasPrefix(parsed.Path, "/v2/"+alias+"/") || !canonicalGatewayPath(parsed.Path) {
						return errors.New("registry redirect leaves project namespace")
					}
					parsed.Scheme, parsed.Host = "", ""
					response.Header.Set("Location", parsed.String())
				}
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
				http.Error(w, "registry unavailable", http.StatusBadGateway)
			},
			ErrorLog: log.New(io.Discard, "", 0),
		}
	} else if cfg.RegistryUsername != "" || cfg.RegistryPassword != "" {
		return nil, errors.New("registry credentials require a registry origin")
	}
	return gateway, nil
}

func isGatewayLoopback(host string) bool {
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}
func canonicalGatewayPath(value string) bool {
	return !strings.ContainsAny(value, "\\\x00\r\n") && (value == "/" || path.Clean(value) == strings.TrimSuffix(value, "/"))
}

func (gateway *ProjectGateway) Close() error {
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	gateway.closed = true
	var errs []error
	for _, project := range gateway.projects {
		errs = append(errs, project.Close())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	errs = append(errs, gateway.telemetry.Shutdown(ctx))
	return errors.Join(errs...)
}

// AddProject publishes a provisioned project without replacing existing runtime
// instances or configured membership. The caller owns durable project records.
func (gateway *ProjectGateway) AddProject(ctx context.Context, alias string, cfg config.Config) error {
	return gateway.addProject(ctx, alias, cfg, false)
}

// AddStandaloneProject adopts an existing private cloud runtime while retaining
// its original SQL membership and revocation checks instead of the gateway's
// managed membership authority.
func (gateway *ProjectGateway) AddStandaloneProject(ctx context.Context, alias string, cfg config.Config) error {
	return gateway.addProject(ctx, alias, cfg, true)
}

func (gateway *ProjectGateway) addProject(ctx context.Context, alias string, cfg config.Config, standalone bool) error {
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	if gateway.closed || gateway.authority == nil {
		return errors.New("gateway is not accepting managed projects")
	}
	if current := gateway.projects[cfg.ProjectID]; current != nil {
		if gateway.aliases[alias] == current && current.config.LocalToken == cfg.LocalToken {
			return nil
		}
		return errors.New("project identity already exists")
	}
	if len(gateway.projects) >= 128 || gateway.aliases[alias] != nil || !projectAlias.MatchString(alias) || cfg.Role != "team" || !gateway.pool.contains(cfg.DataDir) {
		return errors.New("invalid managed project or project limit reached")
	}
	for _, current := range gateway.projects {
		if current.config.LocalToken == cfg.LocalToken {
			return errors.New("project signing secrets must be distinct")
		}
		if cfg.BazelRemote != nil && current.config.BazelRemote != nil && cfg.BazelRemote.URL == current.config.BazelRemote.URL {
			return errors.New("projects must have dedicated Bazel cache backends")
		}
	}
	cfg.ActionsArchiveBaseURL = gateway.origin
	if err := cfg.Validate(); err != nil {
		return err
	}
	var instance *Server
	var err error
	if standalone {
		instance, err = NewWithExistingMembership(ctx, cfg)
	} else {
		instance, err = NewWithProjectAuthority(ctx, cfg, gateway.authority)
	}
	if err != nil {
		return err
	}
	instance.fleetCurrent = gateway.fleetCurrent
	instance.storagePool = gateway.pool
	gateway.projects[cfg.ProjectID], gateway.aliases[alias] = instance, instance
	return nil
}

func (gateway *ProjectGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	// Reject new growth while preserving restores, cancellation and deletion.
	// Atomic kernel allocation inside the bounded filesystem is the hard cap
	// under concurrent requests; Content-Length is only an early admission hint.
	pruning := r.Method == http.MethodPost && r.URL.Path == "/v1/gc"
	if (r.Method == http.MethodPut || r.Method == http.MethodPost || r.Method == http.MethodPatch) && !strings.HasPrefix(r.URL.Path, "/v1/auth/") && !pruning {
		requested := max(r.ContentLength, 1<<20)
		denial := telemetry.StorageDenialPoolReserve
		if requested <= 1<<62 {
			denial = gateway.pool.admissionDenial(requested * 2)
		}
		if denial != "" {
			if r.Method == http.MethodPut && nxArtifactPath(r.URL.Path) {
				http.Error(w, "cache capacity unavailable", http.StatusForbidden)
				return
			}
			if r.Method == http.MethodPut && gradleArtifactPath(r.URL.Path) {
				http.Error(w, "cache capacity unavailable", http.StatusRequestEntityTooLarge)
				return
			}
			gateway.rejectStorageGrowth(w, r, denial)
			return
		}
		if gateway.pool.Path != "" && r.Body != nil {
			body := &poolAdmissionBody{ReadCloser: r.Body, pool: gateway.pool}
			r = r.WithContext(context.WithValue(r.Context(), poolAdmissionContextKey{}, body))
			r.Body = body
		}
	}
	if !canonicalGatewayPath(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]string{"status": "ok"})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v2/") {
		gateway.serveRegistry(w, r)
		return
	}
	project, ok := gateway.routeProject(w, r)
	if !ok {
		return
	}
	project.Handler().ServeHTTP(w, r)
}

func (gateway *ProjectGateway) rejectStorageGrowth(w http.ResponseWriter, r *http.Request, reason telemetry.StorageDenialReason) {
	gateway.telemetry.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := gatewayTurboRoutes.Handler(r)
		r.Pattern = ""
		// ServeMux can return a request-derived path for a redirect.
		if slices.Contains(gatewayTurboPatterns, pattern) {
			r.Pattern = pattern
		}
		telemetry.MarkStorageDenial(w, reason)
		writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": "storage pool has insufficient headroom"})
	})).ServeHTTP(w, r)
}

func (p StoragePoolConfig) admits(bytes int64) bool {
	return p.admissionDenial(bytes) == ""
}

type poolAdmissionContextKey struct{}

type poolAdmissionBody struct {
	io.ReadCloser
	pool   StoragePoolConfig
	denial telemetry.StorageDenialReason
}

func (body *poolAdmissionBody) Read(buffer []byte) (int, error) {
	if denial := body.pool.admissionDenial(int64(len(buffer)) * 2); denial != "" {
		body.denial = denial
		return 0, fmt.Errorf("storage pool has insufficient streaming headroom: %w", artifact.ErrQuota)
	}
	return body.ReadCloser.Read(buffer)
}

func (gateway *ProjectGateway) routeProject(w http.ResponseWriter, r *http.Request) (*Server, bool) {
	selected := ""
	selectProject := func(value string) bool {
		if value == "" || (selected != "" && selected != value) {
			return false
		}
		selected = value
		return true
	}
	deny := func() (*Server, bool) {
		if gradleArtifactPath(r.URL.Path) {
			w.Header().Set("WWW-Authenticate", `Basic realm="Layer Cache"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		} else {
			http.NotFound(w, r)
		}
		return nil, false
	}
	for _, key := range []string{"teamId", "teamSlug", "team", "slug"} {
		if values, present := r.URL.Query()[key]; present && (len(values) != 1 || !selectProject(values[0])) {
			return deny()
		}
	}
	if values := r.Header.Values("X-LayerCache-Project"); len(values) > 0 && (len(values) != 1 || !selectProject(values[0])) {
		return deny()
	}
	if len(r.Header.Values("Authorization")) > 1 {
		return deny()
	}
	token := ""
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		token = strings.TrimPrefix(auth, "Bearer ")
	}
	if gradleArtifactPath(r.URL.Path) {
		if nativeToken, ok := gradleCapability(r); ok {
			token = nativeToken
		}
	}
	if strings.HasPrefix(token, "lc2.") {
		parts := strings.Split(token, ".")
		if len(parts) != 3 || len(token) > 32<<10 {
			return deny()
		}
		value, err := routingProject(parts[1])
		if err != nil || !selectProject(value) {
			return deny()
		}
	}
	if r.URL.Path == "/v1/auth/github/exchange" || r.URL.Path == "/v1/auth/github-oidc/exchange" || r.URL.Path == snapshotExchangePath {
		if r.Method != http.MethodPost {
			return deny()
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
		_ = r.Body.Close()
		if err != nil {
			http.Error(w, "invalid exchange request", 400)
			return nil, false
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var input struct {
			Project string `json:"project"`
		}
		if json.Unmarshal(body, &input) != nil || !selectProject(input.Project) {
			return deny()
		}
	}
	if values, present := r.URL.Query()["authority"]; present {
		if len(values) != 1 {
			return deny()
		}
		value, err := routingProject(values[0])
		if err != nil || !selectProject(value) {
			return deny()
		}
	}
	gateway.mu.RLock()
	project := gateway.projects[selected]
	gateway.mu.RUnlock()
	if project == nil {
		return deny()
	}
	// All decoded fields above are routing hints ONLY. The selected server
	// verifies the bearer signature or signed archive URL before any data access.
	return project, true
}

func routingProject(encoded string) (string, error) {
	if len(encoded) > 24<<10 {
		return "", errors.New("routing hint too large")
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	var hint struct {
		Project string `json:"project"`
	}
	if err := json.Unmarshal(data, &hint); err != nil || hint.Project == "" {
		return "", errors.New("invalid project hint")
	}
	return hint.Project, nil
}

func (gateway *ProjectGateway) serveRegistry(w http.ResponseWriter, r *http.Request) {
	release, err := gateway.pool.registryLease()
	if err != nil {
		http.Error(w, "registry maintenance in progress", http.StatusServiceUnavailable)
		return
	}
	defer release()
	w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
	deny := func() {
		w.Header().Set("WWW-Authenticate", `Basic realm="Layer Cache"`)
		http.Error(w, "unauthorized", 401)
	}
	alias, password, ok := r.BasicAuth()
	gateway.mu.RLock()
	project := gateway.aliases[alias]
	gateway.mu.RUnlock()
	if !ok || project == nil || len(password) > 32<<10 || len(r.Header.Values("Authorization")) != 1 || r.URL.RawPath != "" {
		deny()
		return
	}
	probe := r.Clone(r.Context())
	probe.Header.Set("Authorization", "Bearer "+password)
	claims, ok := project.authenticateRequest(probe, "buildkit")
	required := access.CapabilityRead
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodPost, http.MethodPut, http.MethodPatch:
		required = access.CapabilityWrite
	case http.MethodDelete:
		required = access.CapabilityAdmin
	default:
		deny()
		return
	}
	if !ok || !claims.Allows(required) || (claims.Integration != "" && claims.Integration != "buildkit") || !project.authorizesSelectors(probe, claims) || !project.currentMembershipAllows(r.Context(), claims, required) {
		deny()
		return
	}
	if values := r.Header.Values("X-LayerCache-Project"); len(values) > 0 && (len(values) != 1 || values[0] != claims.Project) {
		deny()
		return
	}
	if r.URL.Path == "/v2/" {
		if required != access.CapabilityRead || r.URL.RawQuery != "" {
			deny()
			return
		}
		writeJSON(w, 200, map[string]any{})
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/v2/"+alias+"/") {
		deny()
		return
	}
	// No cross-project blob mounts, global catalog, or cross-project listing.
	if from, present := r.URL.Query()["from"]; present {
		if len(from) != 1 || !strings.HasPrefix(from[0], alias+"/") || !canonicalGatewayPath("/"+from[0]) {
			deny()
			return
		}
	}
	if gateway.registry == nil {
		http.Error(w, "registry unavailable", 503)
		return
	}
	gateway.registry.ServeHTTP(w, r)
}

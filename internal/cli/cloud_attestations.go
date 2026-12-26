package cli

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/attest"
	"github.com/layercache/layercache/internal/portal"
)

// Separate protected files keep the signer and repository credential outside
// project configuration, ordinary cache namespaces and the dashboard.
type cloudAttestations struct {
	DeploymentFile      string `json:"deploymentFile"`
	SignerSeedFile      string `json:"signerSeedFile"`
	GitHubReadTokenFile string `json:"githubReadTokenFile"`
}

func (f cloudAttestations) open(ctx context.Context, cfg portal.Config, gateway *portal.Portal) (http.Handler, *artifact.Store, error) {
	if !filepath.IsAbs(f.DeploymentFile) || !filepath.IsAbs(f.SignerSeedFile) || (f.GitHubReadTokenFile != "" && !filepath.IsAbs(f.GitHubReadTokenFile)) ||
		filepath.Clean(f.SignerSeedFile) == filepath.Clean(f.GitHubReadTokenFile) {
		return nil, nil, errors.New("check attestations require distinct absolute protected file paths")
	}
	data, err := readProtectedFileUpTo(f.DeploymentFile, attest.MaxBytes)
	if err != nil {
		return nil, nil, errors.New("cannot read check attestation deployment")
	}
	p, err := attest.DeploymentPolicy(data)
	if err != nil {
		return nil, nil, err
	}
	matched := false
	for _, op := range cfg.OperatorProjects {
		if op.Config.ProjectID == p.Project && op.Config.ActionsRepository == p.Repository && op.RepositoryID == p.RepositoryID && op.Config.ActionsDefaultRef == "refs/heads/main" {
			matched = true
		}
	}
	if !matched {
		return nil, nil, errors.New("check attestation policy does not match an operator project on main")
	}
	seed, err := readProtectedFileUpTo(f.SignerSeedFile, ed25519.SeedSize)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, nil, errors.New("invalid protected attestation signer seed")
	}
	defer clear(seed)
	dir := filepath.Join(cfg.DataDir, "check-attestations")
	if err := ensureRealDirectory(dir, 0700); err != nil {
		return nil, nil, err
	}
	store, err := artifact.Open(ctx, dir, 64<<20, 0)
	if err != nil {
		return nil, nil, err
	}
	var reader http.RoundTripper
	switch {
	case f.GitHubReadTokenFile != "":
		reader = githubCheckReader{repository: p.Repository, tokenFile: f.GitHubReadTokenFile, transport: http.DefaultTransport}
	case (cfg.App != nil || cfg.AppSetup != nil) && gateway != nil:
		reader = gateway.ConfigureCheckReader(p.Project, p.Repository, p.RepositoryID)
	default:
		store.Close()
		return nil, nil, errors.New("check attestations require a GitHub App or explicit reader")
	}
	handler, err := attest.NewHandler(data, store, reader, ed25519.NewKeyFromSeed(seed))
	if err != nil {
		store.Close()
		return nil, nil, err
	}
	return handler, store, nil
}

type githubCheckReader struct {
	repository, tokenFile string
	transport             http.RoundTripper
}

func (g githubCheckReader) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL
	if req.Method != http.MethodGet || u.Scheme != "https" || u.Host != "api.github.com" || req.Host != "api.github.com" ||
		u.User != nil || u.Opaque != "" || u.RawPath != "" || !strings.HasPrefix(u.Path, "/repos/"+g.repository+"/") || strings.Contains(u.Path, "/../") {
		return nil, errors.New("unexpected GitHub check read")
	}
	// Load only for authenticated evidence reads. Rotation requires no restart.
	// Missing or unreadable access leaves PR observations available but cannot
	// issue or return a receipt.
	token, err := readSecretFile(g.tokenFile)
	if err != nil || token == "" || strings.ContainsAny(token, " \t") {
		return nil, errors.New("GitHub check reader unavailable")
	}
	out := req.Clone(req.Context())
	out.Header.Set("Authorization", "Bearer "+token)
	// RoundTrip never follows redirects.
	return g.transport.RoundTrip(out)
}

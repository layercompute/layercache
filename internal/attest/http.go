package attest

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/githubauth"
)

const (
	ObservePath = "/v1/attestations/observe"
	ResolvePath = "/v1/attestations/resolve"
	LookupPath  = "/v1/attestations/lookup"
)

type deployment struct {
	Policy        Policy `json:"policy"`
	PublicKey     string `json:"publicKey"`
	MaxAgeSeconds int    `json:"maxAgeSeconds"`
}

// DeploymentPolicy exposes the project binding for comparison with the
// operator project. NewHandler also validates the full policy and key pair.
func DeploymentPolicy(config []byte) (Policy, error) {
	var cfg deployment
	if err := decode(config, &cfg); err != nil {
		return Policy{}, errors.New("invalid attestation deployment JSON")
	}
	return cfg.Policy, nil
}

// NewHandler validates a single project's deployment before use. The private
// key and authenticated transport are separate server-held dependencies.
// Construction never installs a route or makes a network request.
func NewHandler(config []byte, store *artifact.Store, github http.RoundTripper, signer ed25519.PrivateKey) (http.Handler, error) {
	var cfg deployment
	if err := decode(config, &cfg); err != nil {
		return nil, errors.New("invalid attestation deployment JSON")
	}
	p := cfg.Policy
	id, err := strconv.ParseUint(p.RepositoryID, 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != p.RepositoryID || !repositoryName.MatchString(p.Repository) ||
		len(p.Repository) > 512 || !validLabel(p.Project) || !workflowPath.MatchString(p.Workflow) ||
		!digest.MatchString(p.PolicySHA256) || (p.RunnerEnvironment != "github-hosted" && p.RunnerEnvironment != "self-hosted") ||
		len(p.Steps) == 0 || len(p.Labels) != len(p.Steps) || cfg.MaxAgeSeconds < 1 || cfg.MaxAgeSeconds > int(MaxAge/time.Second) {
		return nil, errors.New("invalid project attestation policy")
	}
	for check, steps := range p.Steps {
		if !validLabel(check) || check == "check" || len(steps) == 0 || !approvedLabels(p.Labels[check]) {
			return nil, errors.New("invalid attestation job, steps or labels")
		}
		for name, count := range steps {
			if !validLabel(name) || count <= 0 {
				return nil, errors.New("invalid attestation step requirement")
			}
		}
	}
	key, err := base64.StdEncoding.Strict().DecodeString(cfg.PublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(key) != cfg.PublicKey ||
		len(signer) != ed25519.PrivateKeySize || !signer.Equal(ed25519.NewKeyFromSeed(signer.Seed())) ||
		!signer.Public().(ed25519.PublicKey).Equal(ed25519.PublicKey(key)) || store == nil || github == nil {
		return nil, errors.New("attestation registry requires storage, GitHub access and matching signing keys")
	}
	return &handler{
		inflight: make(chan struct{}, 8),
		registry: Registry{
			reads: make(chan struct{}, 6), Policy: p, Store: store,
			Signer: ed25519.NewKeyFromSeed(signer.Seed()), PublicKey: key,
			GitHub: github, OIDC: &githubauth.OIDCVerifier{},
		},
		maxAge: time.Duration(cfg.MaxAgeSeconds) * time.Second,
	}, nil
}

type handler struct {
	inflight chan struct{}
	registry Registry
	maxAge   time.Duration
}

func (h *handler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	// HTTP/1 can drain an unread body before flushing even a rejection.
	// Close on early returns and bound the final body close as well.
	started := time.Now()
	controller := http.NewResponseController(w)
	bounded := controller.SetReadDeadline(started.Add(3*time.Second)) == nil
	closeUnread := req.ProtoMajor == 1 && req.ContentLength != 0 && w.Header().Get("Connection") == ""
	if closeUnread {
		w.Header().Set("Connection", "close")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	path := req.URL.EscapedPath()
	if (path != ObservePath && path != ResolvePath && path != LookupPath) || req.URL.RawQuery != "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	media, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(req.Header.Values("Content-Type")) != 1 || req.Header.Get("Content-Encoding") != "" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || len(token) > 32<<10 || strings.ContainsAny(token, " \r\n\t") || len(req.Header.Values("Authorization")) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	workerOwnsSlot := false
	select {
	case h.inflight <- struct{}{}:
		defer func() {
			if !workerOwnsSlot {
				<-h.inflight
			}
		}()
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, req.Body, MaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		return
	}
	if bounded {
		_ = controller.SetReadDeadline(time.Time{})
	}
	if closeUnread {
		w.Header().Del("Connection")
	}
	if path == ObservePath {
		if decode(data, &struct{}{}) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := h.registry.observe(req.Context(), token); errors.Is(err, errPlanner) {
			w.WriteHeader(http.StatusForbidden)
		} else if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
		return
	}
	expected, err := ParseExpected(data)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// Include body time in the budget. A shared flight, filesystem sync
	// or database lock may outlive cancellation. Keep counting that work
	// against admission until it exits, without retaining the HTTP writer.
	ctx, cancel := context.WithDeadline(req.Context(), started.Add(resolutionBudget))
	defer cancel()
	type result struct {
		envelope []byte
		err      error
	}
	done := make(chan result, 1)
	workerOwnsSlot = true
	go func() {
		var res result
		defer func() {
			// net/http cannot recover a panic on a separate worker.
			if recover() != nil {
				res = result{err: artifact.ErrNotFound}
			}
			<-h.inflight
			done <- res
		}()
		res.envelope, res.err = h.registry.resolve(ctx, token, expected, h.maxAge, path == ResolvePath)
	}()
	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
	}
	if deadline, _ := ctx.Deadline(); ctx.Err() != nil || !time.Now().Before(deadline) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if errors.Is(res.err, errPlanner) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if res.err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(res.envelope)
}

// Package attest verifies signed, per-check CI results. Registry keys locate
// candidate evidence. They never authorize skipping a check.
package attest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/layercache/layercache/internal/publictrust"
)

const (
	PredicateType = "https://layercache.com/attestations/ci-check/v1"
	statementType = "https://in-toto.io/Statement/v1"
	payloadType   = "application/vnd.in-toto+json"
	MaxBytes      = 32 << 10
	MaxAge        = 24 * time.Hour
)

var (
	repositoryName = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)
	gitSHA         = regexp.MustCompile(`^[a-f0-9]{40}$`)
	digest         = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// Expected comes from the trusted planner. MergeSHA is the original PR merge
// commit, while BaseSHA and TreeSHA come from the push base and current tree.
type Expected struct {
	Project         string `json:"project"`
	Repository      string `json:"repository"`
	RepositoryID    string `json:"repositoryId"`
	BaseSHA         string `json:"baseSha"`
	TreeSHA         string `json:"treeSha"`
	Check           string `json:"check"`
	Scope           string `json:"scope"`
	WorkflowSHA256  string `json:"workflowSha256"`
	ToolchainSHA256 string `json:"toolchainSha256"`
	PolicySHA256    string `json:"policySha256"`
	RunID           string `json:"runId"`
	RunAttempt      string `json:"runAttempt"`
	MergeSHA        string `json:"mergeSha"`
	CheckRunID      string `json:"checkRunId"`
}

func validLabel(s string) bool {
	return len(s) > 0 && len(s) <= 512 && strings.TrimSpace(s) == s && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n")
}

func (e Expected) Key() (string, error) {
	for _, s := range []string{e.Project, e.Repository, e.Check, e.Scope} {
		if !validLabel(s) {
			return "", errors.New("invalid project, repository, check or scope")
		}
	}
	if !repositoryName.MatchString(e.Repository) || !gitSHA.MatchString(e.BaseSHA) || !gitSHA.MatchString(e.TreeSHA) || !gitSHA.MatchString(e.MergeSHA) || e.BaseSHA == e.MergeSHA ||
		!digest.MatchString(e.WorkflowSHA256) || !digest.MatchString(e.ToolchainSHA256) || !digest.MatchString(e.PolicySHA256) {
		return "", errors.New("invalid repository or input digest")
	}
	for _, id := range []string{e.RepositoryID, e.RunID, e.RunAttempt, e.CheckRunID} {
		n, err := strconv.ParseUint(id, 10, 64)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != id {
			return "", errors.New("invalid GitHub identity")
		}
	}
	fields := []string{
		PredicateType, e.Project, e.Repository, e.RepositoryID, e.BaseSHA, e.TreeSHA,
		e.Check, e.Scope, e.WorkflowSHA256, e.ToolchainSHA256, e.PolicySHA256,
		e.RunID, e.RunAttempt, e.MergeSHA, e.CheckRunID,
	}
	return hash([]byte(strings.Join(fields, "\x00"))), nil
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type Predicate struct {
	Expected
	Result      string    `json:"result"`
	CompletedAt time.Time `json:"completedAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

type subject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}
type statement struct {
	Type          string    `json:"_type"`
	Subject       []subject `json:"subject"`
	PredicateType string    `json:"predicateType"`
	Predicate     Predicate `json:"predicate"`
}

func encode(private ed25519.PrivateKey, p Predicate) ([]byte, error) {
	key, err := p.Key()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(statement{statementType, []subject{{p.Repository, map[string]string{"sha256": key}}}, PredicateType, p})
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(private, publictrust.PreAuthEncoding(payloadType, body))
	return json.Marshal(publictrust.Envelope{PayloadType: payloadType, Payload: base64.StdEncoding.EncodeToString(body),
		Signatures: []publictrust.Signature{{KeyID: "sha256:" + hash(private.Public().(ed25519.PublicKey)), Sig: base64.StdEncoding.EncodeToString(sig)}}})
}

// Verify uses only a caller-pinned key and current expectation. A registry
// hit, the envelope key ID and the signed predicate cannot select that key.
func Verify(data []byte, public ed25519.PublicKey, expected Expected, now time.Time, maxAge time.Duration) (Predicate, error) {
	key, err := expected.Key()
	if err != nil {
		return Predicate{}, err
	}
	body, err := verifyEnvelope(data, public)
	if err != nil {
		return Predicate{}, err
	}
	var s statement
	if decode(body, &s) != nil || s.Type != statementType || s.PredicateType != PredicateType || len(s.Subject) != 1 ||
		s.Subject[0].Name != expected.Repository || len(s.Subject[0].Digest) != 1 || s.Subject[0].Digest["sha256"] != key ||
		s.Predicate.Expected != expected || s.Predicate.Result != "success" {
		return Predicate{}, errors.New("CI attestation does not match the required check")
	}
	p := s.Predicate
	if !p.fresh(now, maxAge) {
		return Predicate{}, errors.New("CI attestation outside freshness window")
	}
	return p, nil
}

// Only the signature format is shared. Each verifier must enforce its own
// predicate type, identity and freshness after authentication.
func verifyEnvelope(data []byte, public ed25519.PublicKey) ([]byte, error) {
	var env publictrust.Envelope
	if len(public) != ed25519.PublicKeySize || decode(data, &env) != nil || env.PayloadType != payloadType || len(env.Signatures) != 1 || env.Signatures[0].KeyID != "sha256:"+hash(public) {
		return nil, errors.New("invalid CI attestation envelope or untrusted key")
	}
	body, err := base64.StdEncoding.Strict().DecodeString(env.Payload)
	sig, sigErr := base64.StdEncoding.Strict().DecodeString(env.Signatures[0].Sig)
	if err != nil || sigErr != nil || strings.ContainsAny(env.Payload+env.Signatures[0].Sig, "\r\n") || !ed25519.Verify(public, publictrust.PreAuthEncoding(payloadType, body), sig) {
		return nil, errors.New("invalid CI attestation signature")
	}
	return body, nil
}

func (p Predicate) fresh(now time.Time, maxAge time.Duration) bool {
	return maxAge > 0 && maxAge <= MaxAge && !p.CompletedAt.IsZero() && !p.CompletedAt.After(now) &&
		now.Before(p.ExpiresAt) && !p.ExpiresAt.After(p.CompletedAt.Add(MaxAge)) && now.Before(p.CompletedAt.Add(maxAge))
}

func ParseExpected(data []byte) (Expected, error) {
	var e Expected
	if err := decode(data, &e); err != nil {
		return Expected{}, err
	}
	_, err := e.Key()
	return e, err
}

// Reject ambiguous input, including duplicate fields that encoding/json
// otherwise merges and case aliases of a JSON field.
func decode(data []byte, dst any) error {
	if len(data) > MaxBytes || !utf8.Valid(data) {
		return errors.New("invalid attestation JSON size or encoding")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing attestation JSON")
	}
	canonical, err := json.Marshal(dst)
	if err != nil {
		return err
	}
	// A round trip through the typed value gives the exact allowed field names.
	// Compare token counts as maps would otherwise hide duplicate members.
	var original, typed any
	if json.Unmarshal(data, &original) != nil || json.Unmarshal(canonical, &typed) != nil || !reflect.DeepEqual(original, typed) {
		return errors.New("unexpected attestation JSON fields")
	}
	if tokens(data) != tokens(canonical) {
		return errors.New("duplicate attestation JSON field")
	}
	return nil
}

func tokens(data []byte) int {
	d := json.NewDecoder(bytes.NewReader(data))
	n := 0
	for {
		if _, err := d.Token(); err != nil {
			return n
		}
		n++
	}
}

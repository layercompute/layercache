package attest

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	TaskPredicateType = "https://layercache.com/attestations/managed-task/v1"
	MaxTaskAge        = time.Hour
)

// Task is derived independently by the planner and the managed executor.
// The dependency digest must cover the complete transitive input closure.
type Task struct {
	Project            string   `json:"project"`
	Repository         string   `json:"repository"`
	Task               string   `json:"task"`
	Command            []string `json:"command"`
	InputsSHA256       string   `json:"inputsSha256"`
	DependenciesSHA256 string   `json:"dependenciesSha256"`
	ToolchainSHA256    string   `json:"toolchainSha256"`
	Platform           string   `json:"platform"`
	PolicySHA256       string   `json:"policySha256"`
}

type taskTrust struct {
	Project    string `json:"project"`
	Repository string `json:"repository"`
	Task       string `json:"task"`
	Executor   string `json:"executor"`
	PublicKey  string `json:"publicKey"`
}

type taskStatement struct {
	Type          string    `json:"_type"`
	Subject       []subject `json:"subject"`
	PredicateType string    `json:"predicateType"`
	Predicate     struct {
		Task
		Executor    string    `json:"executor"`
		Result      string    `json:"result"`
		CompletedAt time.Time `json:"completedAt"`
		ExpiresAt   time.Time `json:"expiresAt"`
	} `json:"predicate"`
}

func taskLabel(s string) bool {
	// encoding/json substitutes RuneError for unpaired surrogate escapes.
	return validLabel(s) && !strings.ContainsRune(s, utf8.RuneError)
}

func ParseTask(data []byte) (Task, error) {
	var task Task
	if err := decode(data, &task); err != nil {
		return Task{}, err
	}
	_, err := task.Key()
	return task, err
}

// Key is a lookup hint, never a successful verification.
func (t Task) Key() (string, error) {
	if !taskLabel(t.Project) || !repositoryName.MatchString(t.Repository) || !taskLabel(t.Task) || !taskLabel(t.Platform) ||
		!digest.MatchString(t.InputsSHA256) || !digest.MatchString(t.DependenciesSHA256) ||
		!digest.MatchString(t.ToolchainSHA256) || !digest.MatchString(t.PolicySHA256) ||
		len(t.Command) == 0 || !taskLabel(t.Command[0]) {
		return "", errors.New("invalid managed task identity")
	}
	for _, arg := range t.Command {
		if !utf8.ValidString(arg) || strings.ContainsAny(arg, "\x00\uFFFD") {
			return "", errors.New("invalid managed task argument")
		}
	}
	fields := []string{TaskPredicateType, t.Project, t.Repository, t.Task, t.InputsSHA256,
		t.DependenciesSHA256, t.ToolchainSHA256, t.Platform, t.PolicySHA256}
	return hash([]byte(strings.Join(append(fields, t.Command...), "\x00"))), nil
}

// VerifyTask requires an operator pin supplied separately from the candidate.
// It returns the signed completion time only after checking the entire task.
func VerifyTask(data, trust []byte, expected Task, now time.Time, maxAge time.Duration) (time.Time, error) {
	verifier, err := NewTaskVerifier(trust, expected)
	if err != nil {
		return time.Time{}, err
	}
	return verifier.Verify(data, now, maxAge)
}

// TaskVerifier binds an expectation to its independent pin before lookup.
// A missing candidate must never mask invalid trust.
type TaskVerifier struct {
	expected Task
	key      string
	executor string
	public   ed25519.PublicKey
}

func NewTaskVerifier(trust []byte, expected Task) (TaskVerifier, error) {
	key, err := expected.Key()
	if err != nil {
		return TaskVerifier{}, err
	}
	var pin taskTrust
	if decode(trust, &pin) != nil || pin.Project != expected.Project || pin.Repository != expected.Repository ||
		pin.Task != expected.Task || !taskLabel(pin.Executor) {
		return TaskVerifier{}, errors.New("missing or mismatched managed task trust")
	}
	public, err := base64.StdEncoding.Strict().DecodeString(pin.PublicKey)
	if err != nil || len(public) != ed25519.PublicKeySize || strings.ContainsAny(pin.PublicKey, "\r\n") {
		return TaskVerifier{}, errors.New("invalid managed executor public key")
	}
	expected.Command = slices.Clone(expected.Command)
	return TaskVerifier{expected: expected, key: key, executor: pin.Executor, public: public}, nil
}

func (v TaskVerifier) Key() string { return v.key }

func (v TaskVerifier) Verify(data []byte, now time.Time, maxAge time.Duration) (time.Time, error) {
	body, err := verifyEnvelope(data, v.public)
	if err != nil {
		return time.Time{}, err
	}
	var s taskStatement
	if decode(body, &s) != nil || s.Type != statementType || s.PredicateType != TaskPredicateType ||
		len(s.Subject) != 1 || s.Subject[0].Name != v.expected.Repository || len(s.Subject[0].Digest) != 1 ||
		s.Subject[0].Digest["sha256"] != v.key || !reflect.DeepEqual(s.Predicate.Task, v.expected) ||
		s.Predicate.Executor != v.executor || s.Predicate.Result != "success" {
		return time.Time{}, errors.New("receipt does not match the required managed task")
	}
	p := s.Predicate
	if maxAge <= 0 || maxAge > MaxTaskAge || p.CompletedAt.IsZero() || p.CompletedAt.After(now) ||
		p.CompletedAt.Location() != time.UTC || p.ExpiresAt.Location() != time.UTC ||
		!now.Before(p.ExpiresAt) || p.ExpiresAt.After(p.CompletedAt.Add(MaxTaskAge)) || !now.Before(p.CompletedAt.Add(maxAge)) {
		return time.Time{}, errors.New("managed task receipt outside freshness window")
	}
	return p.CompletedAt, nil
}

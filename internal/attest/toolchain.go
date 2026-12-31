package attest

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
)

// Field order, path order and compact JSON are part of Relay's v1 digest.
// Hash the Git object IDs, not file contents decoded by the client.
type toolchain struct {
	Files  [4][2]string `json:"files"`
	Labels []string     `json:"labels"`
}

var runnerLabel = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

func approvedLabels(labels []string) bool {
	if len(labels) == 0 {
		return false
	}
	for i, label := range labels {
		if !runnerLabel.MatchString(label) || (i > 0 && labels[i-1] >= label) {
			return false
		}
	}
	return true
}

func (tc toolchain) verify(labels, approved []string, want string) error {
	tc.Labels = slices.Clone(labels)
	slices.Sort(tc.Labels)
	if !approvedLabels(approved) || !slices.Equal(tc.Labels, approved) {
		return errRunnerLabels
	}
	data, err := json.Marshal(tc)
	if err != nil || hash(data) != want {
		return errToolchain
	}
	return nil
}

type gitTree struct {
	SHA       string
	Truncated *bool
	Tree      []struct{ Path, Type, Mode, SHA string }
}

func (t gitTree) object(name, kind string) (string, error) {
	var id string
	for _, entry := range t.Tree {
		if entry.Path != name {
			continue
		}
		if id != "" || entry.Type != kind || !gitSHA.MatchString(entry.SHA) ||
			(kind == "tree" && entry.Mode != "040000") || (kind == "blob" && entry.Mode != "100644" && entry.Mode != "100755") {
			return "", errors.New("invalid or ambiguous toolchain input")
		}
		id = entry.SHA
	}
	if id == "" {
		return "", errors.New("missing toolchain input")
	}
	return id, nil
}

func (r *Registry) tree(ctx context.Context, id string) (gitTree, error) {
	var t gitTree
	if err := r.github(ctx, "/git/trees/"+id, &t); err != nil {
		return gitTree{}, err
	}
	if t.SHA != id || t.Truncated == nil || *t.Truncated {
		return gitTree{}, errors.New("incomplete toolchain tree")
	}
	return t, nil
}

func (r *Registry) toolchain(ctx context.Context, treeSHA string) (toolchain, error) {
	var tc toolchain
	root, err := r.tree(ctx, treeSHA)
	if err != nil {
		return tc, err
	}
	for i, name := range []string{".node-version", "package.json", "pnpm-lock.yaml"} {
		id, err := root.object(name, "blob")
		if err != nil {
			return tc, err
		}
		tc.Files[i+1] = [2]string{name, id}
	}
	dir, err := root.object(".github", "tree")
	if err != nil {
		return tc, err
	}
	github, err := r.tree(ctx, dir)
	if err != nil {
		return tc, err
	}
	actions, err := github.object("actions", "tree")
	if err != nil {
		return tc, err
	}
	tc.Files[0] = [2]string{".github/actions", actions}
	return tc, nil
}

package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/layercache/layercache/internal/config"
	"github.com/layercache/layercache/internal/nativestores"
)

// Native stores are mutable, local and never published as artifact blobs.
// Leave package import methods, trust settings and tool versions to the client.
func miseStores(root string) ([]byte, error) {
	// Literal TOML strings still undergo mise template expansion.
	if !filepath.IsAbs(root) || !utf8.ValidString(root) || strings.ContainsAny(root, `'"{}\`) ||
		strings.IndexFunc(root, unicode.IsControl) >= 0 {
		return nil, errors.New("native cache path must be absolute and safe for a literal mise value")
	}
	var buf bytes.Buffer
	buf.WriteString("# Managed by layercache integration mise\n[env]\n")
	for _, store := range nativestores.Stores {
		// A literal mise setting would replace even a job's explicitly
		// assigned storage. Resolve overrides when mise runs, never here.
		for _, key := range store.Variables {
			value := fmt.Sprintf(`"%s"`, filepath.ToSlash(filepath.Join(root, store.Name)))
			for _, group := range [][]string{store.Overrides, store.Variables} {
				for i := len(group) - 1; i >= 0; i-- {
					if group[i] != key {
						value = fmt.Sprintf("env.%s | default(value=%s)", group[i], value)
					}
				}
			}
			fmt.Fprintf(&buf, "%s = '{{ env.%s | default(value=%s) }}'\n", key, key, value)
		}
	}
	return buf.Bytes(), nil
}

func runMiseIntegration(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	defaultPath, err := config.DefaultPath()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("integration mise", flag.ContinueOnError)
	flags.SetOutput(stderr)
	cfgPath := flags.String("config", defaultPath, "local Layer Cache configuration")
	apply := flags.Bool("apply", false, "write mise's layercache.toml drop-in for this user")
	asJSON := flags.Bool("json", false, "print JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("integration mise accepts no positional arguments")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if cfg.Role != "local" || cfg.RemoteOnly {
		return errors.New("mise requires a Local Cache with local storage")
	}
	dir := os.Getenv("MISE_CONFIG_DIR")
	if dir == "" {
		xdg := os.Getenv("XDG_CONFIG_HOME")
		if xdg == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			xdg = filepath.Join(home, ".config")
		}
		dir = filepath.Join(xdg, "mise")
	}
	if !filepath.IsAbs(dir) {
		return errors.New("mise configuration directory must be absolute")
	}
	// mise matches ignores against the configured path, including any
	// symlink spelling. Only filesystem writes and ownership use the real path.
	if err := validateMiseDiscovery(filepath.Join(dir, "conf.d", "layercache.toml")); err != nil {
		return err
	}
	dir, err = resolveThroughExistingAncestor(dir)
	if err != nil {
		return err
	}
	target := filepath.Join(dir, "conf.d", "layercache.toml")
	if integrationParentRedirected(target) {
		return fmt.Errorf("refusing to use a redirected mise drop-in directory at %s", filepath.Dir(target))
	}
	root := filepath.Join(cfg.DataDir, nativestores.Directory)
	contents, err := miseStores(root)
	if err != nil {
		return err
	}
	if *apply {
		unlock, err := lockIntegrationApplication(ctx, cfg, *cfgPath, "mise")
		if err != nil {
			return err
		}
		defer unlock()
	}
	state, err := loadIntegrationState(cfg)
	if err != nil {
		return err
	}
	if err = validateOwnedIntegrationTarget(state, "mise", target); err != nil {
		return err
	}
	record := state.Records["mise"]
	current, exists, err := readRegularFile(target, 1<<20)
	if err != nil {
		return err
	}
	if exists && (!record.OwnershipCaptured || record.Digest != contentDigest(current)) {
		return fmt.Errorf("refusing to overwrite an unowned or edited mise file at %s", target)
	}
	changed := !exists || !bytes.Equal(current, contents)
	if *apply {
		if err := ensureRealDirectory(root, 0700); err != nil {
			return err
		}
		info, err := os.Lstat(root)
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("native store directory must be private: %s", root)
		}
		for _, store := range nativestores.Stores {
			if err := ensureRealDirectory(filepath.Join(root, store.Name), 0700); err != nil {
				return fmt.Errorf("prepare %s store: %w", store.Name, err)
			}
		}
		if changed {
			record.Name = "mise"
			record.Path = target
			record.AppliedAt = time.Now().UTC()
			if _, err := commitOwnedFile(cfg, "mise", state, record, contents); err != nil {
				return err
			}
		}
	}
	return printIntegrationResult(stdout, *asJSON, map[string]any{
		"integration": "mise", "preview": !*apply, "changed": changed, "path": target, "nativeRoot": root,
		"content": string(contents), "artifactQuotaApplies": false,
	}, fmt.Sprintf("mise %s (preview=%t, changed=%t)\n%sNative stores use their own retention outside the artifact quota.", target, !*apply, changed, contents))
}

// A project below HOME can discover the drop-in through its ancestor search
// even when a single-file override has disabled global discovery. Jobs outside
// that tree must be able to find it too.
func validateMiseDiscovery(target string) error {
	for _, key := range []string{"MISE_GLOBAL_CONFIG_FILE", "MISE_CONFIG_FILE"} {
		if os.Getenv(key) != "" {
			return fmt.Errorf("%s selects a single file; mise integration requires global conf.d discovery", key)
		}
	}
	switch strings.ToLower(os.Getenv("MISE_NO_CONFIG")) {
	case "1", "true", "yes", "y", "on":
		return errors.New("MISE_NO_CONFIG disables mise configuration discovery")
	}
	for _, path := range filepath.SplitList(os.Getenv("MISE_IGNORED_CONFIG_PATHS")) {
		if path == "" {
			continue
		}
		if path == "~" || strings.HasPrefix(path, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			path = filepath.Join(home, strings.TrimPrefix(path[1:], "/"))
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		// Globs match the full config path. A match on a parent alone
		// only excludes descendants for literal directory entries.
		if strings.ContainsAny(path, "*?[{") {
			match, err := doublestar.PathMatch(absolute, target)
			if err != nil {
				return fmt.Errorf("invalid MISE_IGNORED_CONFIG_PATHS glob: %w", err)
			}
			if match {
				return errors.New("MISE_IGNORED_CONFIG_PATHS excludes the LayerCache mise drop-in")
			}
			continue
		}
		if rel, err := filepath.Rel(absolute, target); err == nil && filepath.IsLocal(rel) {
			return errors.New("MISE_IGNORED_CONFIG_PATHS excludes the LayerCache mise drop-in")
		}
	}
	return nil
}

//go:build linux || darwin

package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/compatibility"
	"github.com/layercache/layercache/internal/localtask"
	"github.com/layercache/layercache/internal/project"
)

const localTurboVersion = "2.10.12"

type localTurbo struct {
	binary, project, compatibility, trust, target string
}

func runLocalTurbo(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var opt localTurbo
	flags := flag.NewFlagSet("local-turbo", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&opt.binary, "turbo", "", "absolute path to the native Turbo "+localTurboVersion+" executable")
	flags.StringVar(&opt.project, "project", "", "canonical github.com/owner/repo matching the Git origin")
	flags.StringVar(&opt.compatibility, "compatibility", "", "complete local toolchain and environment profile")
	flags.StringVar(&opt.trust, "trust-scope", "", "private trust partition for this user")
	wait := flags.Duration("wait", 30*time.Second, "maximum wait for another caller (1ms to 5m)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	opt.target = flags.Arg(0)
	if flags.NArg() != 1 || !regexp.MustCompile(`^((@[A-Za-z0-9._-]+/)?[A-Za-z0-9_][A-Za-z0-9._-]*#|//#)?[A-Za-z0-9_][A-Za-z0-9:._-]*$`).MatchString(opt.target) {
		return errors.New("local-turbo requires exactly one task or package#task without extra options")
	}
	if !filepath.IsAbs(opt.binary) || opt.project == "" || compatibility.Validate(opt.compatibility) != nil || compatibility.Validate(opt.trust) != nil || *wait < time.Millisecond || *wait > 5*time.Minute {
		return errors.New("local-turbo requires absolute --turbo, --project, valid --compatibility and --trust-scope, and --wait from 1ms to 5m")
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	env, err := localTurboEnv(os.Environ())
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	identity, err := project.RootOrigin(ctx, wd)
	if err != nil || identity.Project != opt.project {
		return errors.New("run local-turbo from the Git root with a matching GitHub origin")
	}
	dir, err := opt.privateDir(identity.SourceRepository)
	if err != nil {
		return err
	}
	argv, err := opt.arguments(dir)
	if err != nil {
		return err
	}
	hash, err := opt.plan(ctx, argv, env, stderr)
	if err != nil {
		return err
	}
	task := localtask.Task{
		Key:    artifact.Key{Integration: "turbo", Project: opt.project, Compatibility: opt.compatibility, Native: hash, Version: localTurboVersion},
		Origin: identity.SourceRepository, TrustScope: opt.trust, Argv: append([]string{"turbo"}, argv...),
	}
	return localtask.RunNative(ctx, dir, task, *wait, func(ctx context.Context, waited bool) error {
		if waited {
			// Avoid running changed inputs, a different graph or a persistent
			// task under the original lock after a wait. Turbo owns the hit/miss.
			origin, err := project.RootOrigin(ctx, wd)
			if err != nil || origin.SourceRepository != identity.SourceRepository {
				return errors.New("Git origin changed while acquiring ownership")
			}
			current, err := opt.arguments(dir)
			if err != nil {
				return err
			}
			if !slices.Equal(current, argv) {
				return errors.New("Turbo workspace changed during planning")
			}
			next, err := opt.plan(ctx, current, env, stderr)
			if err != nil {
				return err
			}
			if next != hash {
				return errors.New("Turbo task inputs changed while acquiring ownership")
			}
		}
		cmd := exec.CommandContext(ctx, opt.binary, argv...)
		cmd.Env, cmd.Stdout, cmd.Stderr = env, stdout, stderr
		return cmd.Run()
	})
}

// Partition the actual Turbo cache as well as the locks. A lock alone would
// allow a later caller with a different trust scope to restore the same hash.
func (o localTurbo) privateDir(origin string) (string, error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	scope := sha256.Sum256([]byte(strings.Join([]string{o.project, origin, o.compatibility, o.trust, localTurboVersion}, "\x00")))
	for _, name := range []string{"layercache", "local-turbo", fmt.Sprintf("%x", scope), "cache"} {
		root = filepath.Join(root, name)
		if err := ensureRealDirectory(root, 0700); err != nil {
			return "", err
		}
		info, err := os.Lstat(root)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return "", errors.New("local-turbo requires private current-user cache directories (0700)")
		}
	}
	return filepath.Dir(root), nil
}

func localTurboEnv(env []string) ([]string, error) {
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "TURBO_") && key != "TURBO_TELEMETRY_DISABLED" && key != "TURBO_NO_UPDATE_NOTIFIER" {
			return nil, errors.New("clear inherited TURBO_* settings before using local-turbo")
		}
	}
	return append(env, "TURBO_TELEMETRY_DISABLED=1", "TURBO_NO_UPDATE_NOTIFIER=1", "DO_NOT_TRACK=1", "COREPACK_ENABLE_NETWORK=0", "npm_config_offline=true", "npm_config_update_notifier=false", "GIT_NO_LAZY_FETCH=1"), nil
}

func (o localTurbo) arguments(dir string) ([]string, error) {
	// Skip version inference (including any package download). Turbo needs
	// the single-package hint explicitly when its launcher is bypassed.
	raw, _, err := readJSONFile("package.json", 1<<20)
	var pkg struct{ Workspaces json.RawMessage }
	if err != nil || json.Unmarshal(raw, &pkg) != nil {
		return nil, errors.New("local-turbo requires a regular package.json")
	}
	raw, _, err = readJSONFile("turbo.json", 1<<20)
	var cfg map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &cfg) != nil || cfg == nil || cfg["experimentalObservability"] != nil || cfg["experimentalSpaces"] != nil {
		return nil, errors.New("local-turbo requires plain turbo.json without external reporting")
	}
	argv := []string{"run", o.target, "--cache=local:rw,remote:", "--cache-dir=" + filepath.Join(dir, "cache"), "--env-mode=strict", "--concurrency=1", "--no-update-notifier", "--skip-infer", "--ui=stream"}
	if _, err := os.Stat("pnpm-workspace.yaml"); errors.Is(err, os.ErrNotExist) && pkg.Workspaces == nil {
		argv = append(argv, "--single-package")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return argv, nil
}

// Do not embed bytes.Buffer. Its ReadFrom would bypass Write in os/exec.
type turboPlanOutput struct {
	data  bytes.Buffer
	limit int
}

func (b *turboPlanOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.data.Len() {
		return 0, errors.New("Turbo plan exceeds size limit")
	}
	return b.data.Write(p)
}

func (o localTurbo) plan(ctx context.Context, argv, env []string, stderr io.Writer) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out := turboPlanOutput{limit: maximumTurboSummaryBytes}
	var log limitedBuffer
	cmd := exec.CommandContext(ctx, o.binary, append(argv, "--dry=json")...)
	cmd.Env, cmd.Stdout, cmd.Stderr = env, &out, &log
	if err := cmd.Run(); err != nil {
		_, _ = io.WriteString(stderr, log.String())
		return "", fmt.Errorf("Turbo dry plan: %w", err)
	}
	return localTurboHash(out.data.Bytes(), o.target)
}

func localTurboHash(data []byte, target string) (string, error) {
	type env struct{ Passthrough []string }
	var plan struct {
		Version, TurboVersion, EnvMode string
		GlobalCacheInputs              struct{ EnvironmentVariables env }
		Tasks                          []struct {
			TaskID, Hash, Command, EnvMode   string
			Dependencies, With, CLIArguments []string
			EnvironmentVariables             env
			ResolvedTaskDefinition           struct{ Cache, Persistent, Interactive *bool }
		}
	}
	if json.Unmarshal(data, &plan) != nil || plan.Version != "1" || plan.TurboVersion != localTurboVersion || plan.EnvMode != "strict" || len(plan.Tasks) != 1 {
		return "", errors.New("expected a strict Turbo " + localTurboVersion + " dry plan with exactly one task")
	}
	t := plan.Tasks[0]
	d := t.ResolvedTaskDefinition
	if t.TaskID != target || !regexp.MustCompile(`^[a-f0-9]{16}$`).MatchString(t.Hash) || strings.TrimSpace(t.Command) == "" || t.Command == "<NONEXISTENT>" ||
		t.EnvMode != "strict" || len(plan.GlobalCacheInputs.EnvironmentVariables.Passthrough)+len(t.EnvironmentVariables.Passthrough) != 0 ||
		len(t.Dependencies)+len(t.With)+len(t.CLIArguments) != 0 || d.Cache == nil || !*d.Cache || d.Persistent == nil || *d.Persistent || d.Interactive == nil || *d.Interactive {
		return "", errors.New("local-turbo requires an executable, cacheable, noninteractive task without dependencies, companions or active passthrough variables")
	}
	return t.Hash, nil
}

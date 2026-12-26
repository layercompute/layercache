//go:build linux || darwin

package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const localPlan = `{"version":"1","turboVersion":"2.10.12","envMode":"strict",
"globalCacheInputs":{"environmentVariables":{"passthrough":null}},
"tasks":[{"taskId":"app#build","hash":"abc0123456789def","command":"tsc","envMode":"strict",
"dependencies":[],"with":[],"cliArguments":[],"environmentVariables":{"passthrough":null},
"resolvedTaskDefinition":{"cache":true,"persistent":false,"interactive":false}}]}`

func TestLocalTurboPlan(t *testing.T) {
	const target = "app#build"
	if hash, err := localTurboHash([]byte(localPlan), target); err != nil || hash != "abc0123456789def" {
		t.Fatal(hash, err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"wrong client", "2.10.12", "2.10.11"},
		{"scope", "app#build", "other#build"},
		{"loose", "strict", "loose"},
		{"bad hash", "abc0123456789def", ""},
		{"no executable", "tsc", "<NONEXISTENT>"},
		{"blank", "tsc", " "},
		{"dependency", `"dependencies":[]`, `"dependencies":["pre"]`},
		{"companion", `"with":[]`, `"with":["serve"]`},
		{"arguments", `"cliArguments":[]`, `"cliArguments":["--other"]`},
		{"no cache", `"cache":true`, `"cache":false`},
		{"missing policy", `"cache":true,`, ""},
		{"persistent", `"persistent":false`, `"persistent":true`},
		{"unknown duration", `"persistent":false,`, ""},
		{"interactive", `"interactive":false`, `"interactive":true`},
		{"unkeyed env", `"passthrough":null`, `"passthrough":["VALUE"]`},
		{"multiple", `"tasks":[`, `"tasks":[{},`},
		{"trailing", `}]}`, `}]}{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := strings.Replace(localPlan, tc.from, tc.to, 1)
			if plan == localPlan {
				t.Fatal("ineffective fixture")
			}
			if _, err := localTurboHash([]byte(plan), target); err == nil {
				t.Fatal("unsafe plan accepted")
			}
		})
	}
}

func TestLocalTurboPlanStreamLimit(t *testing.T) {
	out := &turboPlanOutput{limit: 4}
	// Hide strings.Reader.WriteTo so io.Copy uses the same path as a pipe.
	src := struct{ io.Reader }{strings.NewReader("12345")}
	if _, err := io.Copy(out, src); err == nil || out.data.Len() > 4 {
		t.Fatal("oversized dry plan accepted")
	}
}

func TestLocalTurboModes(t *testing.T) {
	for _, key := range []string{"TURBO_TOKEN", "TURBO_FORCE", "TURBO_REMOTE_ONLY", "TURBO_CACHE", "TURBO_API", "TURBO_ENV_MODE", "TURBO_DRY_RUN"} {
		if _, err := localTurboEnv([]string{key + "=unsafe"}); err == nil {
			t.Fatal(key)
		}
	}
	env, err := localTurboEnv([]string{"TURBO_TELEMETRY_DISABLED=0", "PATH=/bin"})
	if err != nil || environmentValue(env, "TURBO_TELEMETRY_DISABLED") != "1" || environmentValue(env, "COREPACK_ENABLE_NETWORK") != "0" {
		t.Fatal(err)
	}
	base := []string{"local-turbo", "--turbo", "/usr/bin/turbo", "--project", "github.com/acme/widgets", "--compatibility", "node24", "--trust-scope", "personal"}
	for _, args := range [][]string{{"build", "--force"}, {"--", "--force"}, {"build", "other"}, {"--wait", "1h", "build"}, {"--", "*"}, {"--cache-dir", "/tmp", "build"}, {"--", "build --dry=json"}} {
		if err := Run(t.Context(), append(base, args...), io.Discard, io.Discard); err == nil || strings.Contains(err.Error(), "Git root") {
			t.Fatal(args)
		}
	}
}

func localTurboTestCache(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
}

func TestLocalTurboPrivateStorage(t *testing.T) {
	localTurboTestCache(t)
	opt := localTurbo{project: "github.com/acme/widgets", compatibility: "linux-node24", trust: "personal"}
	dir := func(o localTurbo, origin string) string {
		t.Helper()
		path, err := o.privateDir(origin)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	const origin = "https://github.com/acme/widgets"
	root := dir(opt, origin)
	other := opt
	other.trust = "review"
	if dir(other, origin) == root || dir(opt, origin+"2") == root {
		t.Fatal("trust or origin shared storage")
	}
	other = opt
	other.compatibility = "linux-node25"
	if dir(other, origin) == root {
		t.Fatal("toolchains shared storage")
	}
	if err := os.Remove(filepath.Join(root, "cache")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "cache")); err != nil {
		t.Fatal(err)
	}
	if _, err := opt.privateDir(origin); err == nil {
		t.Fatal("followed alternate cache root")
	}
}

// Explicitly opt in with a locally installed, trusted native binary. No
// package download, script helper or service is required.
func TestLocalTurboNative(t *testing.T) {
	turbo := os.Getenv("LAYERCACHE_TEST_TURBO")
	if turbo == "" {
		t.Skip("requires local Turbo " + localTurboVersion)
	}
	localTurboTestCache(t)
	root := t.TempDir()
	initCLIRepository(t, root, "main", "input")
	t.Chdir(root)
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"name":"fixture","version":"1.0.0","packageManager":"npm@11.6.2","scripts":{"build":"echo run >> count && cp fixture.txt result","fail":"exit 13","unsafe":"touch unwanted"}}`)
	write("package-lock.json", `{"name":"fixture","lockfileVersion":3,"packages":{"":{"name":"fixture","version":"1.0.0"}}}`)
	write("turbo.json", `{"tasks":{"build":{"inputs":["fixture.txt"],"outputs":["result"]},"fail":{},"unsafe":{"cache":false}}}`)
	args := []string{"local-turbo", "--turbo", turbo, "--project", "github.com/acme/widgets", "--compatibility", "node24", "--trust-scope", "personal"}
	call := func(ctx context.Context, target string, want int) {
		t.Helper()
		var output bytes.Buffer
		err := Run(ctx, append(args, target), &output, &output)
		if (err == nil) != (want == 0) || err != nil && ExitCode(err) != want {
			t.Fatalf("%v: %s", err, output.String())
		}
	}
	check := func(name, expected string) {
		t.Helper()
		got, err := os.ReadFile(name)
		if err != nil || string(got) != expected {
			t.Fatalf("%s = %q, %v", name, got, err)
		}
	}
	call(t.Context(), "build", 0)
	if err := os.Remove("result"); err != nil {
		t.Fatal(err)
	}
	call(t.Context(), "build", 0)
	check("result", "input\n")
	check("count", "run\n")
	write("fixture.txt", "new")
	call(t.Context(), "build", 0)
	check("result", "new")
	check("count", "run\nrun\n")
	args[8] = "other"
	call(t.Context(), "build", 0)
	check("count", "run\nrun\nrun\n")
	call(t.Context(), "fail", 13)
	call(t.Context(), "unsafe", 1)
	if _, err := os.Stat("unwanted"); !os.IsNotExist(err) {
		t.Fatal("uncacheable task ran")
	}
	runCLIGit(t, root, "remote", "set-url", "origin", "https://github.com/other/widgets.git")
	call(t.Context(), "build", 1)
}

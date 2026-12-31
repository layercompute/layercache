package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMiseIntegrationLifecycle(t *testing.T) {
	cfg, data := setupLocalConfig(t)
	base := filepath.Join(filepath.Dir(cfg), "tools with spaces")
	t.Setenv("MISE_CONFIG_DIR", base)
	target := filepath.Join(base, "conf.d", "layercache.toml")
	root := filepath.Join(data, "native-stores")
	args := []string{"integration", "mise", "--config", cfg, "--json"}
	preview, _ := runCLI(t, args...)
	if strings.Contains(preview, "local-secret") || !json.Valid([]byte(preview)) {
		t.Fatal("invalid preview")
	}
	for _, p := range []string{base, root} {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("preview changed %q", p)
		}
	}
	args = append(args, "--apply")
	runCLI(t, args...)
	b, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"pnpm_config_store_dir", "npm_config_store_dir", "npm_config_cache", "YARN_CACHE_FOLDER", "PIP_CACHE_DIR", "UV_CACHE_DIR", "GOCACHE", "CP_CACHE_DIR"} {
		if !bytes.Contains(b, []byte(key+" = '{{ env."+key+" | default(value=")) {
			t.Errorf("missing %s", key)
		}
	}
	if !bytes.Contains(b, []byte(`env.XCR_PNPM_STORE_DIR | default(value="`+filepath.ToSlash(root)+`/pnpm")`)) {
		t.Errorf("worker override or native fallback missing: %s", b)
	}
	for path, mode := range map[string]fs.FileMode{target: 0600, root: 0700} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != mode {
			t.Errorf("wrong mode on %s: %v %v", path, st, err)
		}
	}
	out, _ := runCLI(t, args...)
	var result struct {
		Changed *bool `json:"changed"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Changed == nil || *result.Changed {
		t.Fatal(out)
	}
	runCLI(t, "uninstall", "--config", cfg, "--preserve-cache", "--json")
	if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("owned drop-in not removed")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal(err)
	}
}

func TestMiseIntegrationPreservesEdits(t *testing.T) {
	for _, owned := range []bool{false, true} {
		cfg, _ := setupLocalConfig(t)
		dir := filepath.Join(filepath.Dir(cfg), "mise")
		t.Setenv("MISE_CONFIG_DIR", "")
		t.Setenv("XDG_CONFIG_HOME", filepath.Dir(cfg))
		target := filepath.Join(dir, "conf.d", "layercache.toml")
		args := []string{"integration", "mise", "--config", cfg, "--apply"}
		if owned {
			runCLI(t, args...)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("# user"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := callCLI(args...); err == nil {
			t.Error("overwrote user file")
		}
		runCLI(t, "uninstall", "--config", cfg, "--preserve-cache", "--json")
		if b, err := os.ReadFile(target); err != nil || string(b) != "# user" {
			t.Fatal("lost edit", err)
		}
	}
}

func TestMiseIntegrationRejectsInvalidPaths(t *testing.T) {
	for _, root := range []string{"relative", "/tmp/x'y", `/tmp/x"y`, `/tmp/x\y`, "/tmp/{{foo}}", "/tmp/x\ny", "/tmp/a\x00b", "/tmp/\xff"} {
		if _, err := miseStores(root); err == nil {
			t.Errorf("accepted %q", root)
		}
	}
	cfg, data := setupLocalConfig(t)
	t.Setenv("MISE_CONFIG_DIR", filepath.Join(filepath.Dir(cfg), "mise"))
	if err := os.Symlink(t.TempDir(), filepath.Join(data, "native-stores")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := callCLI("integration", "mise", "--config", cfg, "--apply"); err == nil {
		t.Fatal("accepted symlinked root")
	}
}

func TestMiseIntegrationRejectsSharedOrRedirectedStores(t *testing.T) {
	cfg, data := setupLocalConfig(t)
	t.Setenv("MISE_CONFIG_DIR", t.TempDir())
	root := filepath.Join(data, "native-stores")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	args := []string{"integration", "mise", "--config", cfg, "--apply"}
	if _, _, err := callCLI(args...); err == nil {
		t.Fatal("accepted shared directory")
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "pnpm")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := callCLI(args...); err == nil {
		t.Fatal("accepted redirected store")
	}
}

func TestMiseIntegrationLeavesRedirectedParentsAlone(t *testing.T) {
	for _, redirect := range []string{"conf.d", "mise"} {
		t.Run(redirect, func(t *testing.T) {
			cfg, _ := setupLocalConfig(t)
			base := filepath.Join(filepath.Dir(cfg), "mise")
			t.Setenv("MISE_CONFIG_DIR", base)
			args := []string{"integration", "mise", "--config", cfg, "--apply"}
			runCLI(t, args...)
			parent := filepath.Join(base, "conf.d")
			if redirect == "mise" {
				parent = base
			}
			moved := parent + "-moved"
			if err := os.Rename(parent, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, parent); err != nil {
				t.Fatal(err)
			}
			if _, _, err := callCLI(args...); err == nil {
				t.Error("reapplied through a redirected parent")
			}
			_, stderr := runCLI(t, "uninstall", "--config", cfg, "--preserve-cache", "--json")
			if !strings.Contains(stderr, "mise=left-redirected") {
				t.Errorf("no cleanup warning: %s", stderr)
			}
			if link, err := os.Readlink(parent); err != nil || link != moved {
				t.Errorf("replacement link changed: %q, %v", link, err)
			}
			if _, err := os.Stat(filepath.Join(base, "conf.d", "layercache.toml")); err != nil {
				t.Errorf("redirected file not preserved: %v", err)
			}
		})
	}
}

func TestMiseIntegrationRejectsDisabledDiscovery(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"MISE_GLOBAL_CONFIG_FILE", "custom.toml"},
		{"MISE_CONFIG_FILE", "custom.toml"},
		{"MISE_NO_CONFIG", "1"},
		{"MISE_NO_CONFIG", "true"},
		{"MISE_IGNORED_CONFIG_PATHS", "~/.config/mise"},
		{"MISE_IGNORED_CONFIG_PATHS", "~/.config/mise/conf.d/*.toml"},
		{"MISE_IGNORED_CONFIG_PATHS", "~/.config/**/layercache.toml"},
		{"MISE_IGNORED_CONFIG_PATHS", "**/conf.d/*.toml"},
		{"MISE_IGNORED_CONFIG_PATHS", "~/.config/mise/conf.d/{other,layercache}.toml"},
		{"MISE_IGNORED_CONFIG_PATHS", "~/.config/mise/conf.d/[al]*.toml"},
		{"MISE_IGNORED_CONFIG_PATHS", "/other:~/.config/mise/conf.d/layercache.toml"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			cfg, data := setupLocalConfig(t)
			home := filepath.Dir(cfg)
			base := filepath.Join(home, ".config", "mise")
			t.Chdir(home)
			t.Setenv("HOME", home)
			t.Setenv("MISE_CONFIG_DIR", base)
			t.Setenv(tc.key, tc.value)
			args := []string{"integration", "mise", "--config", cfg, "--json"}
			for _, invocation := range [][]string{args, append(args, "--apply")} {
				if _, _, err := callCLI(invocation...); err == nil || !strings.Contains(err.Error(), tc.key) {
					t.Fatalf("expected discovery error for %s, got %v", tc.key, err)
				}
			}
			for _, path := range []string{base, filepath.Join(data, "native-stores")} {
				if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("unexpected filesystem change at %s: %v", path, err)
				}
			}
		})
	}
}

func TestMiseIntegrationAllowsUnrelatedIgnorePaths(t *testing.T) {
	cfg, _ := setupLocalConfig(t)
	base := filepath.Join(filepath.Dir(cfg), "mise")
	t.Setenv("MISE_CONFIG_DIR", base)
	t.Chdir(t.TempDir())
	t.Setenv("MISE_NO_CONFIG", "false")
	t.Setenv("MISE_IGNORED_CONFIG_PATHS", "**/conf.d/*.toml:"+base+"-other:"+filepath.Join(base, "conf.d", "other*.toml")+":"+filepath.Join(base, "*"))
	runCLI(t, "integration", "mise", "--config", cfg, "--apply")
}

func TestMiseIntegrationDiscoveryUsesConfiguredPath(t *testing.T) {
	cfg, _ := setupLocalConfig(t)
	home := filepath.Dir(cfg)
	realDir := filepath.Join(home, "dotfiles")
	link := filepath.Join(home, "mise")
	if err := os.Mkdir(realDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MISE_CONFIG_DIR", link)
	args := []string{"integration", "mise", "--config", cfg, "--json"}
	for _, suffix := range []string{"conf.d/*.toml", "conf.d", "conf.d/layercache.toml"} {
		t.Setenv("MISE_IGNORED_CONFIG_PATHS", filepath.Join(link, suffix))
		for _, invocation := range [][]string{args, append(args, "--apply")} {
			if _, _, err := callCLI(invocation...); err == nil || !strings.Contains(err.Error(), "MISE_IGNORED_CONFIG_PATHS") {
				t.Errorf("configured ignore %q was missed: %v", suffix, err)
			}
		}
	}
	t.Setenv("MISE_IGNORED_CONFIG_PATHS", filepath.Join(realDir, "conf.d", "*.toml")+":"+filepath.Join(realDir, "conf.d"))
	target := filepath.Join(realDir, "conf.d", "layercache.toml")
	for _, invocation := range [][]string{args, append(args, "--apply")} {
		out, _ := runCLI(t, invocation...)
		var result struct{ Path string }
		if err := json.Unmarshal([]byte(out), &result); err != nil || result.Path != target {
			t.Fatalf("expected canonical target %q, got %s", target, out)
		}
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	runCLI(t, "uninstall", "--config", cfg, "--preserve-cache", "--json")
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("canonical drop-in was not cleaned up: %v", err)
	}
}

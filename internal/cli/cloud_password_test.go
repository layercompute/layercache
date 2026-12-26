//go:build linux || darwin

package cli

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"

	"github.com/layercache/layercache/internal/config"
	"github.com/layercache/layercache/internal/portal"
	"github.com/layercache/layercache/internal/server"
)

func TestCloudPasswordConfigurationDoesNotRequireOAuthSecrets(t *testing.T) {
	root := t.TempDir()
	cfg, err := config.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	template := filepath.Join(root, "template.json")
	if err = config.Save(template, cfg); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(root, "session-key")
	if err = os.WriteFile(key, bytes.Repeat([]byte{42}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	accounts := filepath.Join(root, "password-accounts.json")
	if err = os.WriteFile(accounts, []byte(`{"accounts":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	file := cloudFile{Listen: "127.0.0.1:8080", Origin: "https://cloud.example", DataDir: filepath.Join(root, "data"), TeamCreatorIDs: []string{"123"}, PasswordAccountsFile: accounts, SessionKeyFile: key, ProjectTemplateFile: template, StoragePool: server.StoragePoolConfig{Path: root, MaxBytes: 1 << 30}}
	filename := filepath.Join(root, "cloud.json")
	save := func() {
		t.Helper()
		data, err := json.Marshal(file)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filename, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save()
	_, loaded, err := loadCloud(filename)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PasswordAccountsFile != accounts || loaded.GitHubClientID != "" || loaded.GitHubClientSecret != "" {
		t.Fatal("password-only mode invented OAuth credentials")
	}
	appKey := filepath.Join(root, "app.pem")
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(appKey, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(private)}), 0600); err != nil {
		t.Fatal(err)
	}
	file.GitHubApp = &appKeyFile{ID: 1, Slug: "reader", PrivateKeyFile: appKey}
	save()
	if _, loaded, err = loadCloud(filename); err != nil || loaded.App == nil || loaded.App.ID() != 1 {
		t.Fatal("protected App configuration rejected", err)
	}
	if err = os.Chmod(appKey, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err = loadCloud(filename); err == nil {
		t.Fatal("readable App key accepted")
	}
	file.GitHubApp = nil
	file.GitHubClientID = "missing-secret"
	save()
	if _, _, err = loadCloud(filename); err == nil {
		t.Fatal("partial OAuth config accepted")
	}
	file.GitHubClientID = ""
	file.PasswordAccountsFile = "relative.json"
	save()
	if _, _, err = loadCloud(filename); err == nil {
		t.Fatal("relative password file accepted")
	}
	file.PasswordAccountsFile = accounts
	os.Chmod(accounts, 0644)
	save()
	if _, _, err = loadCloud(filename); err == nil {
		t.Fatal("unprotected password file accepted")
	}
	os.Chmod(accounts, 0600)
	fifo := filepath.Join(root, "fifo")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	file.PasswordAccountsFile = fifo
	save()
	if _, _, err = loadCloud(filename); err == nil {
		t.Fatal("FIFO password file accepted")
	}
	file.PasswordAccountsFile = ""
	save()
	if _, _, err = loadCloud(filename); err == nil {
		t.Fatal("cloud accepted without any sign-in method")
	}

	file.AppSetup = &portal.AppSetup{DashboardLogin: true, Organization: "example", OrganizationID: 456, Team: "operator-example", Operator: "123"}
	save()
	if _, loaded, err = loadCloud(filename); err != nil || loaded.PasswordAccountsFile != "" || loaded.AppSetup == nil || !loaded.AppSetup.DashboardLogin {
		t.Fatal("GitHub-first setup requires fallback credentials", err)
	}
}

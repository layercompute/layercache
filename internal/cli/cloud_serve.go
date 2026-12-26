package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/layercache/layercache/internal/config"
	"github.com/layercache/layercache/internal/githubapp"
	"github.com/layercache/layercache/internal/portal"
	"github.com/layercache/layercache/internal/server"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type appKeyFile struct {
	ID             int64  `json:"id"`
	Slug           string `json:"slug"`
	PrivateKeyFile string `json:"privateKeyFile"`
}

type cloudFile struct {
	AppSetup                *portal.AppSetup                 `json:"githubAppSetup,omitempty"`
	GitHubApp               *appKeyFile                      `json:"githubApp,omitempty"`
	Fleet                   *portal.FleetConfig              `json:"layerFleet,omitempty"`
	CheckAttestations       *cloudAttestations               `json:"checkAttestations,omitempty"`
	PasswordAccountsFile    string                           `json:"passwordAccountsFile,omitempty"`
	DashboardCostsFile      string                           `json:"dashboardCostsFile,omitempty"`
	GitHubAPIURL            string                           `json:"githubApiUrl,omitempty"`
	GitHubAuthorizeURL      string                           `json:"githubAuthorizeUrl,omitempty"`
	GitHubTokenURL          string                           `json:"githubTokenUrl,omitempty"`
	Listen                  string                           `json:"listen"`
	Origin                  string                           `json:"origin"`
	DataDir                 string                           `json:"dataDir"`
	PostgresURLFile         string                           `json:"postgresUrlFile,omitempty"`
	GitHubClientID          string                           `json:"githubClientId"`
	TeamCreatorIDs          []string                         `json:"teamCreatorIds"`
	GitHubClientSecretFile  string                           `json:"githubClientSecretFile"`
	SessionKeyFile          string                           `json:"sessionKeyFile"`
	ProjectTemplateFile     string                           `json:"projectTemplateFile"`
	StoragePool             server.StoragePoolConfig         `json:"storagePool"`
	HostedStoragePools      map[string]hostedStoragePoolFile `json:"hostedStoragePools,omitempty"`
	StoragePlans            map[string]portal.StoragePlan    `json:"storagePlans,omitempty"`
	DefaultStoragePlan      string                           `json:"defaultStoragePlan,omitempty"`
	TeamCreatorStoragePlans map[string]string                `json:"teamCreatorStoragePlans,omitempty"`
	OperatorProjects        []operatorProjectFile            `json:"operatorProjects,omitempty"`
	RegistryURL             string                           `json:"registryUrl,omitempty"`
	RegistryUsername        string                           `json:"registryUsername,omitempty"`
	RegistryPasswordFile    string                           `json:"registryPasswordFile,omitempty"`
}

type operatorProjectFile struct {
	RepositoryMoved   bool        `json:"repositoryMoved,omitempty"`
	ProjectConfigFile string      `json:"projectConfigFile"`
	Name              string      `json:"name"`
	RepositoryID      string      `json:"repositoryId"`
	Owner             portal.User `json:"owner"`
	TeamID            string      `json:"teamId"`
	TeamName          string      `json:"teamName"`
	Alias             string      `json:"alias,omitempty"`
}

type hostedStoragePoolFile struct {
	ProjectTemplateFile string `json:"projectTemplateFile"`
}

func loadCloud(path string) (cloudFile, portal.Config, error) {
	var file cloudFile
	var cfg portal.Config
	data, err := readProtectedFile(path)
	if err != nil {
		return file, cfg, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&file); err != nil {
		return file, cfg, errors.New("invalid cloud configuration")
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return file, cfg, errors.New("trailing cloud configuration data")
	}
	host, _, err := net.SplitHostPort(file.Listen)
	if err != nil || (host != "127.0.0.1" && host != "::1") {
		return file, cfg, errors.New("cloud must listen on loopback behind a TLS gateway")
	}
	if err = portal.ValidateOrigin(file.Origin); err != nil {
		return file, cfg, err
	}
	if err = portal.ValidateTeamCreatorIDs(file.TeamCreatorIDs); err != nil {
		return file, cfg, err
	}
	for _, p := range []string{file.DataDir, file.SessionKeyFile, file.ProjectTemplateFile} {
		if !filepath.IsAbs(p) {
			return file, cfg, errors.New("cloud data, template and secret paths must be absolute")
		}
	}
	if !filepath.IsAbs(file.StoragePool.Path) || file.StoragePool.MaxBytes <= 0 {
		return file, cfg, errors.New("cloud requires an absolute storagePool.path and explicit positive storagePool.maxBytes quota")
	}
	if _, err = readProtectedFile(file.ProjectTemplateFile); err != nil {
		return file, cfg, errors.New("project template must be protected")
	}
	cfg.ProjectTemplate, err = config.Load(file.ProjectTemplateFile)
	if err != nil {
		return file, cfg, errors.New("invalid project template")
	}
	if (file.GitHubClientID == "") != (file.GitHubClientSecretFile == "") || (file.GitHubClientID == "" && file.PasswordAccountsFile == "" && (file.AppSetup == nil || !file.AppSetup.DashboardLogin)) {
		return file, cfg, errors.New("cloud requires GitHub OAuth credentials, GitHub App dashboard login or protected operator password accounts")
	}
	if file.GitHubClientSecretFile != "" {
		if !filepath.IsAbs(file.GitHubClientSecretFile) {
			return file, cfg, errors.New("GitHub OAuth secret path must be absolute")
		}
		cfg.GitHubClientSecret, err = readSecretFile(file.GitHubClientSecretFile)
		if err != nil || cfg.GitHubClientSecret == "" {
			return file, cfg, errors.New("cannot read protected GitHub OAuth secret")
		}
	}
	if file.PasswordAccountsFile != "" {
		if !filepath.IsAbs(file.PasswordAccountsFile) {
			return file, cfg, errors.New("password accounts path must be absolute")
		}
		if _, err = readProtectedFile(file.PasswordAccountsFile); err != nil {
			return file, cfg, errors.New("cannot read protected password accounts")
		}
		cfg.PasswordAccountsFile = file.PasswordAccountsFile
	}
	cfg.SessionKey, err = readProtectedFile(file.SessionKeyFile)
	if err != nil || len(cfg.SessionKey) != 32 {
		return file, cfg, errors.New("session key must be a protected file containing exactly 32 raw bytes")
	}
	if file.PostgresURLFile != "" {
		if !filepath.IsAbs(file.PostgresURLFile) {
			return file, cfg, errors.New("Postgres secret path must be absolute")
		}
		cfg.PostgresURL, err = readSecretFile(file.PostgresURLFile)
		if err != nil {
			return file, cfg, errors.New("cannot read protected Postgres URL")
		}
	}
	cfg.GitHubAPIURL, cfg.GitHubAuthorizeURL, cfg.GitHubTokenURL = file.GitHubAPIURL, file.GitHubAuthorizeURL, file.GitHubTokenURL
	cfg.Origin = file.Origin
	if app := file.GitHubApp; app != nil {
		if !filepath.IsAbs(app.PrivateKeyFile) {
			return file, cfg, errors.New("absolute GitHub App key path required")
		}
		raw, err := readProtectedFileUpTo(app.PrivateKeyFile, 32<<10)
		if err != nil {
			return file, cfg, errors.New("cannot read protected GitHub App key")
		}
		cfg.App, err = githubapp.New(app.ID, app.Slug, raw, http.DefaultTransport)
		clear(raw)
		if err != nil {
			return file, cfg, errors.New("invalid GitHub App configuration")
		}
	}
	cfg.AppSetup = file.AppSetup
	cfg.Fleet = file.Fleet
	cfg.DataDir = file.DataDir
	cfg.GitHubClientID = file.GitHubClientID
	cfg.DashboardCostsFile = file.DashboardCostsFile
	cfg.TeamCreatorIDs = file.TeamCreatorIDs
	cfg.StoragePool = file.StoragePool
	cfg.HostedStoragePools = make(map[string]config.Config, len(file.HostedStoragePools))
	for id, pool := range file.HostedStoragePools {
		if !filepath.IsAbs(pool.ProjectTemplateFile) {
			return file, cfg, errors.New("hosted storage template paths must be absolute")
		}
		if _, err := readProtectedFile(pool.ProjectTemplateFile); err != nil {
			return file, cfg, errors.New("hosted storage templates must be protected")
		}
		template, err := config.Load(pool.ProjectTemplateFile)
		if err != nil {
			return file, cfg, errors.New("invalid hosted storage template")
		}
		cfg.HostedStoragePools[id] = template
	}
	cfg.StoragePlans = file.StoragePlans
	cfg.DefaultStoragePlan = file.DefaultStoragePlan
	cfg.TeamCreatorStoragePlans = file.TeamCreatorStoragePlans
	cfg.RegistryURL, cfg.RegistryUsername = file.RegistryURL, file.RegistryUsername
	if file.RegistryPasswordFile != "" {
		if !filepath.IsAbs(file.RegistryPasswordFile) {
			return file, cfg, errors.New("registry credential path must be absolute")
		}
		cfg.RegistryPassword, err = readSecretFile(file.RegistryPasswordFile)
		if err != nil {
			return file, cfg, errors.New("cannot read protected registry credential")
		}
	}
	if len(file.OperatorProjects) > 128 {
		return file, cfg, errors.New("operator adoption is limited to 128 projects")
	}
	for _, project := range file.OperatorProjects {
		if !filepath.IsAbs(project.ProjectConfigFile) {
			return file, cfg, errors.New("operator project paths must be absolute")
		}
		if _, err := readProtectedFile(project.ProjectConfigFile); err != nil {
			return file, cfg, errors.New("operator project configurations must be protected")
		}
		projectConfig, err := config.Load(project.ProjectConfigFile)
		if err != nil {
			return file, cfg, errors.New("invalid operator project configuration")
		}
		cfg.OperatorProjects = append(cfg.OperatorProjects, portal.OperatorProject{RepositoryMoved: project.RepositoryMoved, Config: projectConfig, Name: project.Name, RepositoryID: project.RepositoryID, Owner: project.Owner, TeamID: project.TeamID, TeamName: project.TeamName, Alias: project.Alias})
	}
	if err := portal.ValidateStorageConfiguration(cfg); err != nil {
		return file, cfg, err
	}
	return file, cfg, nil
}
func runServeCloud(ctx context.Context, args []string, stderr io.Writer) error {
	flags := flag.NewFlagSet("serve-cloud", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "", "protected cloud service configuration")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *configPath == "" || flags.NArg() != 0 {
		return errors.New("serve-cloud requires --config and no positional arguments")
	}
	file, cfg, err := loadCloud(*configPath)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	gateway, err := portal.New(ctx, cfg)
	if err != nil {
		return err
	}
	defer gateway.Close()
	if file.CheckAttestations != nil {
		handler, store, err := file.CheckAttestations.open(ctx, cfg, gateway)
		if err != nil {
			return err
		}
		defer store.Close()
		gateway.RegisterCheckAttestations(handler)
	}
	listener, err := net.Listen("tcp", file.Listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	httpServer := &http.Server{Handler: gateway, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 64 << 10}
	finished := make(chan struct{})
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := httpServer.Shutdown(shutdown); err != nil {
				_ = httpServer.Close()
			}
		case <-finished:
		}
	}()
	_, _ = fmt.Fprintf(stderr, "Layer Cache cloud listening on http://%s\n", file.Listen)
	err = httpServer.Serve(listener)
	close(finished)
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

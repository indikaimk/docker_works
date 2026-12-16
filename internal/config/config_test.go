package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadConfig(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "config.yaml")

	yamlContent := `
server:
  enabled: true
  listen: ":9090"
  webhook_secret: "supersecret"

defaults:
  git_poll_interval: "30s"
  registry_poll_interval: "1m"
  state_dir: "/tmp/docker-works"

apps:
  - name: "my-app"
    git:
      repo: "https://github.com/example/repo.git"
      branch: "production"
    registry:
      watch_images:
        - "myorg/my-app:latest"
    hooks:
      pre_deploy: "echo pre"
      post_deploy: "echo post"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if cfg.Server.Listen != ":9090" {
		t.Errorf("expected listen :9090, got %s", cfg.Server.Listen)
	}
	if len(cfg.Apps) != 1 {
		t.Fatalf("expected 1 app, got %d", len(cfg.Apps))
	}

	app := cfg.Apps[0]
	if app.Name != "my-app" {
		t.Errorf("expected app name my-app, got %s", app.Name)
	}
	if app.Git.Branch != "production" {
		t.Errorf("expected branch production, got %s", app.Git.Branch)
	}
	if app.Git.PollInterval != 30*time.Second {
		t.Errorf("expected git poll interval 30s, got %v", app.Git.PollInterval)
	}
	if app.Registry.PollInterval != 1*time.Minute {
		t.Errorf("expected registry poll interval 1m, got %v", app.Registry.PollInterval)
	}
	if app.WorkDir != "/tmp/docker-works/apps/my-app" {
		t.Errorf("expected default workdir /tmp/docker-works/apps/my-app, got %s", app.WorkDir)
	}
	if !app.IsAutoRollbackEnabled(true) {
		t.Errorf("expected auto_rollback to be true by default")
	}
}

func TestConfigValidation(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "invalid.yaml")

	// Missing watcher
	yamlContent := `
apps:
  - name: "invalid-app"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	_, err := Load(cfgPath)
	if err == nil {
		t.Fatalf("expected validation error for app with no watchers, got nil")
	}
}

func TestPodmanRuntimeDefaults(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "podman.yaml")

	yamlContent := `
defaults:
  runtime: "PODMAN"

apps:
  - name: "podman-app"
    git:
      repo: "https://github.com/example/repo.git"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load podman config: %v", err)
	}

	if cfg.Defaults.Runtime != RuntimePodman {
		t.Errorf("expected normalized runtime %q, got %q", RuntimePodman, cfg.Defaults.Runtime)
	}
	if cfg.Defaults.ComposeCommand != "podman compose" {
		t.Errorf("expected default compose_command 'podman compose', got %q", cfg.Defaults.ComposeCommand)
	}
}

func TestInvalidRuntimeValidation(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "bad-runtime.yaml")

	yamlContent := `
defaults:
  runtime: "containerd"

apps:
  - name: "my-app"
    git:
      repo: "https://github.com/example/repo.git"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	_, err := Load(cfgPath)
	if err == nil {
		t.Fatalf("expected validation error for unsupported runtime, got nil")
	}
}

func TestQuadletConfigDefaultsAndValidation(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "quadlet.yaml")

	yamlContent := `
defaults:
  runtime: "podman"

apps:
  - name: "web-quadlet"
    quadlet:
      user_mode: false
    git:
      repo: "https://github.com/example/quadlets.git"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load quadlet config: %v", err)
	}

	app := cfg.Apps[0]
	if app.Mode != ModeQuadlet {
		t.Errorf("expected mode %q, got %q", ModeQuadlet, app.Mode)
	}
	if app.Quadlet == nil || app.Quadlet.Dir != "/etc/containers/systemd" {
		t.Errorf("expected quadlet dir /etc/containers/systemd, got %+v", app.Quadlet)
	}

	// Quadlet mode with docker runtime should fail validation
	badCfgPath := filepath.Join(tempDir, "bad-quadlet.yaml")
	badYaml := `
defaults:
  runtime: "docker"

apps:
  - name: "web-quadlet"
    mode: "quadlet"
    git:
      repo: "https://github.com/example/quadlets.git"
`
	if err := os.WriteFile(badCfgPath, []byte(badYaml), 0644); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}
	if _, err := Load(badCfgPath); err == nil {
		t.Fatalf("expected validation error for quadlet mode with docker runtime")
	}
}

func TestSecurityValidation(t *testing.T) {
	tempDir := t.TempDir()

	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "path traversal in app name",
			yaml: "apps:\n  - name: \"../evil\"\n    git:\n      repo: \"https://github.com/example/repo.git\"\n",
		},
		{
			name: "slash in app name",
			yaml: "apps:\n  - name: \"foo/bar\"\n    git:\n      repo: \"https://github.com/example/repo.git\"\n",
		},
		{
			name: "git repo flag injection",
			yaml: "apps:\n  - name: \"app1\"\n    git:\n      repo: \"--upload-pack=evil\"\n",
		},
		{
			name: "git branch flag injection",
			yaml: "apps:\n  - name: \"app1\"\n    git:\n      repo: \"https://github.com/example/repo.git\"\n      branch: \"--evil\"\n",
		},
		{
			name: "git path traversal",
			yaml: "apps:\n  - name: \"app1\"\n    git:\n      repo: \"https://github.com/example/repo.git\"\n      path: \"../outside\"\n",
		},
	}

	for _, tc := range cases {
		cfgPath := filepath.Join(tempDir, strings.ReplaceAll(tc.name, " ", "_")+".yaml")
		if err := os.WriteFile(cfgPath, []byte(tc.yaml), 0644); err != nil {
			t.Fatalf("failed to write test config: %v", err)
		}
		if _, err := Load(cfgPath); err == nil {
			t.Errorf("%s: expected validation error, got nil", tc.name)
		}
	}
}

func TestTemplatesConfigDefaultsAndValidation(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "templates.yaml")

	yamlContent := `
apps:
  - name: "prom-app"
    git:
      repo: "https://github.com/example/repo.git"
    templates:
      vars_files:
        - "vars.yaml"
      files:
        - source: "prometheus.yml.tmpl"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load templates config: %v", err)
	}

	if got := cfg.Apps[0].Templates.Files[0].Target; got != "prometheus.yml" {
		t.Errorf("expected default target prometheus.yml, got %q", got)
	}
}

func TestAppsDirAndConfigGit(t *testing.T) {
	tempDir := t.TempDir()
	appsDir := filepath.Join(tempDir, "apps.d")
	if err := os.MkdirAll(appsDir, 0755); err != nil {
		t.Fatal(err)
	}

	app1 := `
name: "nginx-app"
git:
  repo: "https://github.com/example/nginx.git"
`
	app2 := `
apps:
  - name: "redis-app"
    registry:
      watch_images:
        - "redis:alpine"
`
	if err := os.WriteFile(filepath.Join(appsDir, "01-nginx.yaml"), []byte(app1), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appsDir, "02-redis.yml"), []byte(app2), 0644); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(tempDir, "config.yaml")
	mainYAML := `
apps_dir: "apps.d"
config_git:
  repo: "https://github.com/example/infra-configs.git"
  path: "hosts/prod-01"
`
	if err := os.WriteFile(cfgPath, []byte(mainYAML), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load config with apps_dir and config_git: %v", err)
	}
	if len(cfg.Apps) != 2 {
		t.Fatalf("expected 2 apps from apps_dir, got %d", len(cfg.Apps))
	}
	if cfg.ConfigGit == nil || cfg.ConfigGit.Branch != "main" || cfg.ConfigGit.ConfigFile != "config.yaml" {
		t.Errorf("unexpected config_git defaults: %+v", cfg.ConfigGit)
	}
}

func TestDefaultsGitInheritance(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "monorepo.yaml")

	yamlContent := `
defaults:
  git:
    repo: "https://gitlab.example.com/team/monorepo.git"
    branch: "production"
    poll_interval: "90s"
    auth:
      token: "shared-token"

apps:
  - name: "prom-nfv-a1"
    git:
      path: "docker-works-apps/prom-nfv-a1"
  - name: "prom-nfv-a2"
    git:
      path: "docker-works-apps/prom-nfv-a2"
      branch: "staging"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load monorepo config: %v", err)
	}

	a1 := cfg.Apps[0]
	if a1.Git.Repo != "https://gitlab.example.com/team/monorepo.git" || a1.Git.Branch != "production" || a1.Git.Auth.Token != "shared-token" {
		t.Errorf("app1 did not inherit defaults.git properly: %+v", a1.Git)
	}
	if a1.Git.PollInterval != 90*time.Second {
		t.Errorf("expected inherited poll_interval 90s, got %v", a1.Git.PollInterval)
	}

	a2 := cfg.Apps[1]
	if a2.Git.Branch != "staging" || a2.Git.Repo != "https://gitlab.example.com/team/monorepo.git" {
		t.Errorf("app2 branch override or repo inheritance failed: %+v", a2.Git)
	}
}

func TestBlueGreenConfigDefaultsAndValidation(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "bg.yaml")

	yamlContent := `
apps:
  - name: "web-bg"
    blue_green:
      traefik_file: "/etc/traefik/dynamic/web-bg.yml"
      router_rule: "Host(\"web.example.com\")"
      port: 8080
    git:
      repo: "https://github.com/example/web.git"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load blue_green config: %v", err)
	}

	app := cfg.Apps[0]
	if app.Strategy != StrategyBlueGreen {
		t.Errorf("expected strategy %q, got %q", StrategyBlueGreen, app.Strategy)
	}
	if app.BlueGreen.DrainTimeout != 5*time.Second {
		t.Errorf("expected default drain_timeout 5s, got %v", app.BlueGreen.DrainTimeout)
	}
}

func TestGitAuthTokenFileInheritanceAndOverride(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "config.yaml")

	yamlContent := `
defaults:
  git:
    repo: "https://gitlab.example.com/team/monorepo.git"
    auth:
      token_file: "secrets/default_token"

apps:
  - name: "app-inherit"
    git:
      path: "apps/a1"
  - name: "app-override"
    git:
      repo: "https://github.com/other/repo.git"
      auth:
        token: "inline-override"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	wantFile := filepath.Join(tempDir, "secrets", "default_token")
	if cfg.Apps[0].Git.Auth.TokenFile != wantFile {
		t.Errorf("expected resolved token_file %q, got %q", wantFile, cfg.Apps[0].Git.Auth.TokenFile)
	}
	if cfg.Apps[1].Git.Auth.TokenFile != "" || cfg.Apps[1].Git.Auth.Token != "inline-override" {
		t.Errorf("expected inline token to override defaults.git.auth.token_file, got %+v", cfg.Apps[1].Git.Auth)
	}
}

func TestExpandHomeInQuadletAndWorkDir(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", "/home/testuser")
	cfgPath := filepath.Join(tempDir, "config.yaml")

	yamlContent := `
defaults:
  runtime: "podman"

apps:
  - name: "quad-tilde"
    mode: "quadlet"
    work_dir: "~/apps/quad-tilde"
    quadlet:
      dir: "~/.config/containers/systemd"
      user_mode: true
    git:
      repo: "https://github.com/example/repo.git"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	app := cfg.Apps[0]
	if app.WorkDir != "/home/testuser/apps/quad-tilde" {
		t.Errorf("expected expanded work_dir, got %q", app.WorkDir)
	}
	if app.Quadlet.Dir != "/home/testuser/.config/containers/systemd" {
		t.Errorf("expected expanded quadlet.dir, got %q", app.Quadlet.Dir)
	}
}

func TestDefaultsGitUsedWhenAppGitOmitted(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "config.yaml")

	yamlContent := `
defaults:
  git:
    repo: "https://gitlab.example.com/team/app.git"
    branch: "main"
    path: "deploy"
    auth:
      token: "tok"

apps:
  - name: "no-git-block-app"
  - name: "registry-only-app"
    registry:
      watch_images:
        - "nginx:alpine"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if cfg.Apps[0].Git == nil || cfg.Apps[0].Git.Repo != "https://gitlab.example.com/team/app.git" || cfg.Apps[0].Git.Path != "deploy" {
		t.Errorf("expected no-git-block-app to inherit defaults.git, got %+v", cfg.Apps[0].Git)
	}
	if cfg.Apps[1].Git != nil {
		t.Errorf("expected registry-only-app NOT to inherit defaults.git, got %+v", cfg.Apps[1].Git)
	}
}

func TestSopsConfigDefaultsAndValidation(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "sops.yaml")

	yamlContent := `
apps:
  - name: "sops-app"
    git:
      repo: "https://github.com/example/repo.git"
    sops:
      age_key_file: "/etc/docker-works/keys/age.key"
      files:
        - source: "secrets.enc.env"
        - source: "config/app.enc.yaml"
          output_type: "yaml"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load sops config: %v", err)
	}

	files := cfg.Apps[0].Sops.Files
	if files[0].Target != "secrets.env" {
		t.Errorf("expected default target secrets.env, got %q", files[0].Target)
	}
	if files[1].Target != "config/app.yaml" {
		t.Errorf("expected default target config/app.yaml, got %q", files[1].Target)
	}

	// Traversal should fail
	badPath := filepath.Join(tempDir, "bad-sops.yaml")
	badYaml := `
apps:
  - name: "sops-bad"
    git:
      repo: "https://github.com/example/repo.git"
    sops:
      files:
        - source: "../secret.enc.env"
`
	if err := os.WriteFile(badPath, []byte(badYaml), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(badPath); err == nil {
		t.Errorf("expected validation error for sops source traversal")
	}
}

func TestDefaultStateDir(t *testing.T) {
	if os.Geteuid() == 0 {
		if got := DefaultStateDir(); got != "/var/lib/docker-works" {
			t.Errorf("expected /var/lib/docker-works for root, got %s", got)
		}
		return
	}

	customXDG := filepath.Join(t.TempDir(), "xdg-data")
	t.Setenv("XDG_DATA_HOME", customXDG)
	want := filepath.Join(customXDG, "docker-works")
	if got := DefaultStateDir(); got != want {
		t.Errorf("expected %s with XDG_DATA_HOME, got %s", want, got)
	}

	t.Setenv("XDG_DATA_HOME", "")
	got := DefaultStateDir()
	if !strings.HasSuffix(got, filepath.Join(".local", "share", "docker-works")) {
		t.Errorf("expected ~/.local/share/docker-works fallback, got %s", got)
	}
}

func TestAppStateDefaultsAndValidation(t *testing.T) {
	tempDir := t.TempDir()
	cfgPath := filepath.Join(tempDir, "state.yaml")
	content := `
apps:
  - name: "present-app"
    git:
      repo: "https://github.com/example/app1.git"
  - name: "absent-app"
    state: "absent"
    git:
      repo: "https://github.com/example/app2.git"
`
	if err := os.WriteFile(cfgPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("failed to load state config: %v", err)
	}
	if cfg.Apps[0].State != StatePresent || cfg.Apps[0].IsAbsent() {
		t.Errorf("expected default state=present, got %q", cfg.Apps[0].State)
	}
	if cfg.Apps[1].State != StateAbsent || !cfg.Apps[1].IsAbsent() {
		t.Errorf("expected state=absent, got %q", cfg.Apps[1].State)
	}

	badPath := filepath.Join(tempDir, "bad-state.yaml")
	badContent := `
apps:
  - name: "bad-app"
    state: "deleted"
    git:
      repo: "https://github.com/example/app3.git"
`
	if err := os.WriteFile(badPath, []byte(badContent), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(badPath); err == nil {
		t.Errorf("expected validation error for unsupported state")
	}
}

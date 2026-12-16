package engine

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/indikaimk/docker_works/internal/compose"
	"github.com/indikaimk/docker_works/internal/config"
	"github.com/indikaimk/docker_works/internal/gitops"
)

type mockRunner struct {
	commands []string
}

func (m *mockRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	cmdStr := name + " " + strings.Join(args, " ")
	m.commands = append(m.commands, cmdStr)

	if len(args) > 0 && args[0] == "ls-remote" {
		return "abc123commit456\trefs/heads/main\n", nil
	}
	if len(args) > 0 && args[0] == "rev-parse" {
		return "abc123commit456\n", nil
	}
	return "ok", nil
}

type mockRegistryChecker struct {
	digest string
}

func (m *mockRegistryChecker) GetRemoteDigest(ctx context.Context, imageRef string, authMap map[string]config.RegistryAuth) (string, error) {
	return m.digest, nil
}

func TestEngineCheckAndDeployGit(t *testing.T) {
	runner := &mockRunner{}
	composeSvc := compose.NewService(runner, nil)
	gitSyncer := gitops.NewSyncer(runner, nil)
	regChecker := &mockRegistryChecker{digest: "sha256:111"}

	tempDir := t.TempDir()
	cfg := &config.Config{
		Defaults: config.DefaultsConfig{
			StateDir:       tempDir,
			ComposeCommand: "docker compose",
		},
		Apps: []config.AppConfig{
			{
				Name:    "demo-app",
				WorkDir: tempDir + "/app",
				Git: &config.GitConfig{
					Repo:         "https://github.com/test/repo.git",
					Branch:       "main",
					PollInterval: time.Minute,
				},
			},
		},
	}

	eng := NewEngine(cfg, composeSvc, gitSyncer, regChecker, nil)

	// First run should detect the commit "abc123commit456" and deploy
	deployed, err := eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !deployed {
		t.Fatalf("expected deployment to be triggered on new commit")
	}

	// Second run with same commit should NOT trigger deploy
	deployed2, err := eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err != nil {
		t.Fatalf("unexpected error on second run: %v", err)
	}
	if deployed2 {
		t.Fatalf("expected no deployment when commit is unchanged")
	}
}

func TestEngineCheckAndDeployRegistry(t *testing.T) {
	runner := &mockRunner{}
	composeSvc := compose.NewService(runner, nil)
	gitSyncer := gitops.NewSyncer(runner, nil)
	regChecker := &mockRegistryChecker{digest: "sha256:first-digest"}

	tempDir := t.TempDir()
	cfg := &config.Config{
		Defaults: config.DefaultsConfig{
			StateDir:       tempDir,
			ComposeCommand: "docker compose",
		},
		Apps: []config.AppConfig{
			{
				Name:    "reg-app",
				WorkDir: tempDir + "/reg-app",
				Registry: &config.RegistryConfig{
					WatchImages:  []string{"myorg/app:latest"},
					PollInterval: time.Minute,
				},
			},
		},
	}

	eng := NewEngine(cfg, composeSvc, gitSyncer, regChecker, nil)

	// First run: records initial digest without deploying
	deployed1, err := eng.CheckAndDeployRegistry(context.Background(), &cfg.Apps[0])
	if err != nil {
		t.Fatalf("first registry check failed: %v", err)
	}
	if deployed1 {
		t.Errorf("expected first check to record baseline digest without redeploying")
	}

	// Update remote digest
	regChecker.digest = "sha256:second-digest"

	// Second run: detects digest change and deploys
	deployed2, err := eng.CheckAndDeployRegistry(context.Background(), &cfg.Apps[0])
	if err != nil {
		t.Fatalf("second registry check failed: %v", err)
	}
	if !deployed2 {
		t.Errorf("expected deployment when image digest changes")
	}
}

type conditionalRunner struct {
	commands      []string
	headCommit    string
	currentCommit string
}

func (c *conditionalRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	cmdStr := name + " " + strings.Join(args, " ")
	c.commands = append(c.commands, cmdStr)

	if len(args) > 0 && args[0] == "ls-remote" {
		return c.headCommit + "\trefs/heads/main\n", nil
	}
	if len(args) > 0 && args[0] == "rev-parse" {
		return c.currentCommit + "\n", nil
	}
	if len(args) >= 3 && args[0] == "reset" && args[1] == "--hard" {
		if strings.HasPrefix(args[2], "origin/") {
			c.currentCommit = c.headCommit
		} else {
			c.currentCommit = args[2]
		}
		return "HEAD is now at " + c.currentCommit, nil
	}
	if len(args) >= 4 && args[0] == "clone" {
		c.currentCommit = c.headCommit
		return "cloned", nil
	}
	if len(args) > 0 && args[len(args)-1] == "json" {
		if c.currentCommit == "badcommit222" {
			return `[{"Name":"web-1","Service":"web","State":"running","Health":"unhealthy"}]`, nil
		}
		return `[{"Name":"web-1","Service":"web","State":"running","Health":"healthy"}]`, nil
	}
	return "ok", nil
}

func TestEngineRollbackOnHealthCheckFailure(t *testing.T) {
	runner := &conditionalRunner{
		headCommit:    "goodcommit111",
		currentCommit: "goodcommit111",
	}
	composeSvc := compose.NewService(runner, nil)
	gitSyncer := gitops.NewSyncer(runner, nil)
	regChecker := &mockRegistryChecker{}

	tempDir := t.TempDir()
	autoRollback := true
	cfg := &config.Config{
		Defaults: config.DefaultsConfig{
			StateDir:           tempDir,
			ComposeCommand:     "docker compose",
			HealthCheckTimeout: 1 * time.Second,
			AutoRollback:       &autoRollback,
		},
		Apps: []config.AppConfig{
			{
				Name:               "rollback-demo",
				WorkDir:            tempDir + "/rollback-demo",
				HealthCheckTimeout: 1 * time.Second,
				Git: &config.GitConfig{
					Repo:         "https://github.com/test/repo.git",
					Branch:       "main",
					PollInterval: time.Minute,
				},
			},
		},
	}

	eng := NewEngine(cfg, composeSvc, gitSyncer, regChecker, nil)

	// Step 1: Deploy good commit
	deployed, err := eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err != nil || !deployed {
		t.Fatalf("expected successful initial deployment of good commit: %v", err)
	}

	appState := eng.getAppState("rollback-demo")
	if appState.LastGitCommit != "goodcommit111" {
		t.Fatalf("expected LastGitCommit to be goodcommit111, got %s", appState.LastGitCommit)
	}

	// Step 2: New commit arrives, but containers fail health check
	runner.headCommit = "badcommit222"

	_, err = eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err == nil {
		t.Fatalf("expected deployment to fail and trigger rollback, but got nil error")
	}

	// Verify rollback took place: LastGitCommit remains goodcommit111, LastFailedCommit is badcommit222
	appState = eng.getAppState("rollback-demo")
	if appState.LastGitCommit != "goodcommit111" {
		t.Errorf("expected LastGitCommit to remain goodcommit111 after rollback, got %s", appState.LastGitCommit)
	}
	if appState.LastFailedCommit != "badcommit222" {
		t.Errorf("expected LastFailedCommit to be badcommit222, got %s", appState.LastFailedCommit)
	}
	if appState.LastRollback == nil || appState.LastRollback.Target != "goodcommit111" {
		t.Errorf("expected rollback event targeting goodcommit111, got %+v", appState.LastRollback)
	}

	// Step 3: Verify loop prevention - next poll of badcommit222 does NOT re-trigger deploy
	runner.commands = nil
	deployedAgain, err := eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err != nil {
		t.Fatalf("unexpected error on loop check: %v", err)
	}
	if deployedAgain {
		t.Errorf("expected failed commit badcommit222 to be skipped to prevent deploy loop")
	}

	// Step 4: Developer fixes issue and pushes fixcommit333
	runner.headCommit = "fixcommit333"

	deployedFix, err := eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err != nil || !deployedFix {
		t.Fatalf("expected fixcommit333 to deploy successfully: %v", err)
	}
	appState = eng.getAppState("rollback-demo")
	if appState.LastGitCommit != "fixcommit333" {
		t.Errorf("expected LastGitCommit to be fixcommit333, got %s", appState.LastGitCommit)
	}
	if appState.LastFailedCommit != "" {
		t.Errorf("expected LastFailedCommit to be cleared after successful deployment, got %s", appState.LastFailedCommit)
	}
}

func TestAppWithEffectiveWorkDir(t *testing.T) {
	appRoot := &config.AppConfig{
		Name:    "root-app",
		WorkDir: "/var/lib/docker-works/apps/root-app",
		Git: &config.GitConfig{
			Path: ".",
		},
	}
	if got := appWithEffectiveWorkDir(appRoot).WorkDir; got != appRoot.WorkDir {
		t.Errorf("expected %s, got %s", appRoot.WorkDir, got)
	}

	appSub := &config.AppConfig{
		Name:    "sub-app",
		WorkDir: "/var/lib/docker-works/apps/sub-app",
		Git: &config.GitConfig{
			Path: "deploy/quadlets",
		},
	}
	want := "/var/lib/docker-works/apps/sub-app/deploy/quadlets"
	if got := appWithEffectiveWorkDir(appSub).WorkDir; got != want {
		t.Errorf("expected %s, got %s", want, got)
	}
	if appSub.WorkDir != "/var/lib/docker-works/apps/sub-app" {
		t.Errorf("original app.WorkDir was mutated: %s", appSub.WorkDir)
	}
}

type mockOCIArtifactPuller struct {
	digest     string
	pulledRefs []string
}

func (m *mockOCIArtifactPuller) GetRemoteDigest(ctx context.Context, imageRef string, authMap map[string]config.RegistryAuth) (string, error) {
	return m.digest, nil
}

func (m *mockOCIArtifactPuller) PullArtifact(ctx context.Context, artifactRef string, authMap map[string]config.RegistryAuth, destDir string) (string, error) {
	m.pulledRefs = append(m.pulledRefs, artifactRef)
	return m.digest, nil
}

func TestEngineCheckAndDeployOCI(t *testing.T) {
	runner := &mockRunner{}
	composeSvc := compose.NewService(runner, nil)
	gitSyncer := gitops.NewSyncer(runner, nil)
	ociPuller := &mockOCIArtifactPuller{
		digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}

	tempDir := t.TempDir()
	cfg := &config.Config{
		Defaults: config.DefaultsConfig{
			StateDir:       tempDir,
			ComposeCommand: "docker compose",
		},
		Apps: []config.AppConfig{
			{
				Name:    "gitless-app",
				WorkDir: tempDir + "/gitless-app",
				OCI: &config.OCIConfig{
					Artifact:     "ghcr.io/myorg/gitless-config:latest",
					PollInterval: time.Minute,
				},
			},
		},
	}

	eng := NewEngine(cfg, composeSvc, gitSyncer, ociPuller, nil)

	deployed, err := eng.CheckAndDeployOCI(context.Background(), &cfg.Apps[0])
	if err != nil || !deployed {
		t.Fatalf("expected initial OCI deploy to succeed, deployed=%v, err=%v", deployed, err)
	}
	if len(ociPuller.pulledRefs) != 1 || ociPuller.pulledRefs[0] != "ghcr.io/myorg/gitless-config:latest" {
		t.Errorf("unexpected pulled refs: %v", ociPuller.pulledRefs)
	}

	// Second poll with same digest should be a no-op
	deployedAgain, err := eng.CheckAndDeployOCI(context.Background(), &cfg.Apps[0])
	if err != nil || deployedAgain {
		t.Errorf("expected no-op on unchanged digest, deployed=%v, err=%v", deployedAgain, err)
	}
}

func TestEngineDryRunDoesNotMutateContainersOrState(t *testing.T) {
	runner := &mockRunner{}
	composeSvc := compose.NewService(runner, nil)
	gitSyncer := gitops.NewSyncer(runner, nil)
	regChecker := &mockRegistryChecker{digest: "sha256:111"}

	tempDir := t.TempDir()
	cfg := &config.Config{
		Defaults: config.DefaultsConfig{
			StateDir:       tempDir,
			ComposeCommand: "docker compose",
			DryRun:         true,
		},
		Apps: []config.AppConfig{
			{
				Name:    "dryrun-app",
				WorkDir: tempDir + "/app",
				Git: &config.GitConfig{
					Repo:         "https://github.com/test/repo.git",
					Branch:       "main",
					PollInterval: time.Minute,
				},
			},
		},
	}

	eng := NewEngine(cfg, composeSvc, gitSyncer, regChecker, nil)
	deployed, err := eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err != nil || deployed {
		t.Fatalf("expected dry-run to return deployed=false, err=nil; got deployed=%v, err=%v", deployed, err)
	}

	// Ensure no compose up/pull/down/prune commands were executed
	for _, cmd := range runner.commands {
		if strings.Contains(cmd, "compose") || strings.Contains(cmd, "systemctl") || strings.Contains(cmd, "prune") {
			t.Errorf("dry-run should not execute mutating command: %s", cmd)
		}
	}

	// Ensure state.json was not updated with LastGitCommit
	if st := eng.getAppState("dryrun-app"); st.LastGitCommit != "" {
		t.Errorf("expected empty LastGitCommit in dry-run, got %q", st.LastGitCommit)
	}
}

type monorepoRunner struct {
	remoteCommit string
	treeHash     string
	commands     []string
	deployCount  int
}

func (m *monorepoRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	m.commands = append(m.commands, cmd)
	if len(args) > 0 && args[0] == "ls-remote" {
		return m.remoteCommit + "\trefs/heads/main\n", nil
	}
	if len(args) >= 2 && args[0] == "rev-parse" && strings.HasPrefix(args[1], "HEAD:") {
		return m.treeHash + "\n", nil
	}
	if len(args) > 0 && args[0] == "rev-parse" {
		return m.remoteCommit + "\n", nil
	}
	if strings.Contains(cmd, " up ") {
		m.deployCount++
	}
	if strings.Contains(cmd, "ps --format json") {
		return `{"Name":"nginx-1","State":"running","Health":"healthy"}`, nil
	}
	return "ok", nil
}

func TestEngineSkipsDeployWhenGitPathTreeUnchanged(t *testing.T) {
	runner := &monorepoRunner{
		remoteCommit: "commit-1",
		treeHash:     "tree-nginx-v1",
	}
	composeSvc := compose.NewService(runner, nil)
	gitSyncer := gitops.NewSyncer(runner, nil)
	regChecker := &mockRegistryChecker{}

	tempDir := t.TempDir()
	cfg := &config.Config{
		Defaults: config.DefaultsConfig{
			StateDir:           tempDir,
			ComposeCommand:     "docker compose",
			HealthCheckTimeout: 2 * time.Second,
		},
		Apps: []config.AppConfig{
			{
				Name:               "nginx",
				Mode:               config.ModeCompose,
				WorkDir:            tempDir + "/apps/nginx",
				HealthCheckTimeout: 2 * time.Second,
				Git: &config.GitConfig{
					Repo:   "https://github.com/test/monorepo.git",
					Branch: "main",
					Path:   "nginx",
				},
			},
		},
	}

	eng := NewEngine(cfg, composeSvc, gitSyncer, regChecker, nil)

	// 1. Initial commit deploys and records LastGitTree
	deployed, err := eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err != nil || !deployed {
		t.Fatalf("expected initial deploy=true, err=nil; got deployed=%v, err=%v", deployed, err)
	}
	if runner.deployCount != 1 {
		t.Fatalf("expected deployCount=1, got %d", runner.deployCount)
	}

	// 2. New repo commit touches a different app; nginx treeHash stays "tree-nginx-v1" -> skip deploy
	runner.remoteCommit = "commit-2"
	deployed, err = eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err != nil || deployed {
		t.Fatalf("expected skipped deploy=false, err=nil; got deployed=%v, err=%v", deployed, err)
	}
	if runner.deployCount != 1 {
		t.Fatalf("expected deployCount to stay 1 when subtree unchanged, got %d", runner.deployCount)
	}
	if st := eng.getAppState("nginx"); st.LastGitCommit != "commit-2" || st.LastGitTree != "tree-nginx-v1" {
		t.Errorf("unexpected state after skip: %+v", st)
	}

	// 3. New repo commit changes nginx subtree -> deploys again
	runner.remoteCommit = "commit-3"
	runner.treeHash = "tree-nginx-v2"
	deployed, err = eng.CheckAndDeployGit(context.Background(), &cfg.Apps[0])
	if err != nil || !deployed {
		t.Fatalf("expected redeploy=true when subtree changes, err=nil; got deployed=%v, err=%v", deployed, err)
	}
	if runner.deployCount != 2 {
		t.Fatalf("expected deployCount=2, got %d", runner.deployCount)
	}
	if st := eng.getAppState("nginx"); st.LastGitCommit != "commit-3" || st.LastGitTree != "tree-nginx-v2" {
		t.Errorf("unexpected state after redeploy: %+v", st)
	}
}

func TestEngineSyncAppRemovesWhenStateAbsent(t *testing.T) {
	runner := &mockRunner{}
	composeSvc := compose.NewService(runner, nil)
	gitSyncer := gitops.NewSyncer(runner, nil)
	regChecker := &mockRegistryChecker{}

	tempDir := t.TempDir()
	workDir := tempDir + "/apps/old-app"
	if err := os.MkdirAll(workDir, 0755); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Defaults: config.DefaultsConfig{
			StateDir:       tempDir,
			ComposeCommand: "docker compose",
		},
		Apps: []config.AppConfig{
			{
				Name:    "old-app",
				State:   config.StateAbsent,
				Mode:    config.ModeCompose,
				WorkDir: workDir,
			},
		},
	}

	eng := NewEngine(cfg, composeSvc, gitSyncer, regChecker, nil)
	eng.getAppState("old-app").LastGitCommit = "abc123"
	eng.saveState()

	if err := eng.SyncApp(context.Background(), "old-app"); err != nil {
		t.Fatalf("SyncApp for state=absent failed: %v", err)
	}

	foundDown := false
	for _, cmd := range runner.commands {
		if cmd == "docker compose down --remove-orphans" {
			foundDown = true
		}
	}
	if !foundDown {
		t.Errorf("expected compose down command, got %v", runner.commands)
	}
	if _, err := os.Stat(workDir); !os.IsNotExist(err) {
		t.Errorf("expected work_dir %s to be deleted", workDir)
	}
	eng.stateMu.Lock()
	_, stillInState := eng.state.Apps["old-app"]
	eng.stateMu.Unlock()
	if stillInState {
		t.Errorf("expected old-app to be removed from state")
	}
}

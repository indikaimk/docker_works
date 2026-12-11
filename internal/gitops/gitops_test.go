package gitops

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/indikaimk/docker_works/internal/config"
)

type mockGitRunner struct {
	lsRemoteOutput string
	revParseOutput string
	executed       []string
}

func (m *mockGitRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	cmdStr := name + " " + strings.Join(args, " ")
	m.executed = append(m.executed, cmdStr)

	if len(args) > 0 && args[0] == "ls-remote" {
		return m.lsRemoteOutput, nil
	}
	if len(args) > 0 && args[0] == "rev-parse" {
		return m.revParseOutput, nil
	}
	return "", nil
}

func TestGetRemoteHeadCommit(t *testing.T) {
	runner := &mockGitRunner{
		lsRemoteOutput: "9a016629ec23fbfda93245050f24e93f3c1f0a7c\trefs/heads/main\n",
	}
	syncer := NewSyncer(runner, nil)

	gitCfg := &config.GitConfig{
		Repo:   "https://github.com/example/repo.git",
		Branch: "main",
	}

	commit, err := syncer.GetRemoteHeadCommit(context.Background(), gitCfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := "9a016629ec23fbfda93245050f24e93f3c1f0a7c"
	if commit != expected {
		t.Errorf("expected %s, got %s", expected, commit)
	}
}

func TestBuildGitEnvHTTPSAndSSH(t *testing.T) {
	auth := &config.GitAuthConfig{
		Token:      "my-secret-token",
		SSHKeyPath: "/home/user/my key/id_ed25519",
	}
	raw := "https://github.com/example/repo.git"
	env, err := buildGitEnv(raw, auth)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "GIT_TERMINAL_PROMPT=0") {
		t.Errorf("expected GIT_TERMINAL_PROMPT=0 in env")
	}
	if !strings.Contains(joined, "GIT_CONFIG_KEY_0=http.https://github.com.extraHeader") {
		t.Errorf("expected scoped extraHeader config key, got %v", env)
	}
	if !strings.Contains(joined, "GIT_CONFIG_VALUE_0=Authorization: Basic ") {
		t.Errorf("expected Basic auth header in env, got %v", env)
	}
	if !strings.Contains(joined, `ssh -i '/home/user/my key/id_ed25519'`) {
		t.Errorf("expected shell-quoted ssh_key_path, got %v", env)
	}
}

func TestBuildGitEnvTokenFile(t *testing.T) {
	tokenPath := t.TempDir() + "/git_token"
	if err := os.WriteFile(tokenPath, []byte("file-secret-token\n"), 0600); err != nil {
		t.Fatal(err)
	}

	env, err := buildGitEnv("https://github.com/example/repo.git", &config.GitAuthConfig{
		TokenFile: tokenPath,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "GIT_CONFIG_VALUE_0=Authorization: Basic ") {
		t.Errorf("expected Basic auth header from token_file, got %v", env)
	}

	if _, err := buildGitEnv("https://github.com/example/repo.git", &config.GitAuthConfig{
		TokenFile: tokenPath + ".missing",
	}); err == nil {
		t.Fatalf("expected error for missing token_file, got nil")
	}
}

func TestSyncUsesSparseCheckoutForSubdirPath(t *testing.T) {
	runner := &mockGitRunner{revParseOutput: "abc123\n"}
	syncer := NewSyncer(runner, nil)

	targetDir := t.TempDir() + "/repo"
	gitCfg := &config.GitConfig{
		Repo:   "https://github.com/example/monorepo.git",
		Branch: "main",
		Path:   "docker-works/apps/nfv-a2-prometheus",
	}

	if _, err := syncer.Sync(context.Background(), targetDir, gitCfg); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}

	wantClone := "git clone --branch main --depth 1 --filter=blob:none --sparse -- https://github.com/example/monorepo.git " + targetDir
	wantSparse := "git sparse-checkout set --cone -- docker-works/apps/nfv-a2-prometheus"
	if len(runner.executed) < 2 || runner.executed[0] != wantClone || runner.executed[1] != wantSparse {
		t.Errorf("unexpected git commands:\ngot:  %v\nwant: [%s, %s, ...]", runner.executed, wantClone, wantSparse)
	}
}

type remoteURLSyncRunner struct {
	originURL string
	executed  []string
}

func (m *remoteURLSyncRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	m.executed = append(m.executed, name+" "+strings.Join(args, " "))
	if len(args) >= 3 && args[0] == "remote" && args[1] == "get-url" {
		return m.originURL + "\n", nil
	}
	if len(args) > 0 && args[0] == "rev-parse" {
		return "abc123\n", nil
	}
	return "ok", nil
}

func TestSyncUpdatesOriginURLWhenChanged(t *testing.T) {
	targetDir := t.TempDir()
	if err := os.MkdirAll(targetDir+"/.git", 0755); err != nil {
		t.Fatal(err)
	}

	runner := &remoteURLSyncRunner{
		originURL: "https://gitlab.example.com/old/repo.git",
	}
	syncer := NewSyncer(runner, nil)

	gitCfg := &config.GitConfig{
		Repo:   "https://gitlab.example.com/new/repo.git",
		Branch: "main",
		Path:   ".",
	}

	if _, err := syncer.Sync(context.Background(), targetDir, gitCfg); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}

	wantSetURL := "git remote set-url origin -- https://gitlab.example.com/new/repo.git"
	if len(runner.executed) < 2 || runner.executed[1] != wantSetURL {
		t.Errorf("expected %q as second command, got %v", wantSetURL, runner.executed)
	}
}

func TestSyncerRollback(t *testing.T) {
	runner := &mockGitRunner{}
	syncer := NewSyncer(runner, nil)

	gitCfg := &config.GitConfig{
		Repo:   "https://github.com/example/repo.git",
		Branch: "main",
	}

	err := syncer.Rollback(context.Background(), "/tmp/app", gitCfg, "targetcommit123")
	if err != nil {
		t.Fatalf("rollback failed: %v", err)
	}

	expectedReset := "git reset --hard targetcommit123"
	if len(runner.executed) < 2 || runner.executed[0] != expectedReset {
		t.Errorf("expected '%s', got %v", expectedReset, runner.executed)
	}
}

func TestGetPathTree(t *testing.T) {
	runner := &mockGitRunner{
		revParseOutput: "def456\n",
	}
	syncer := NewSyncer(runner, nil)

	// "." or empty should return "" without invoking git
	for _, p := range []string{"", "."} {
		tree, err := syncer.GetPathTree(context.Background(), "/tmp/repo", p)
		if err != nil {
			t.Fatalf("unexpected error for %q: %v", p, err)
		}
		if tree != "" {
			t.Errorf("expected empty tree for %q, got %q", p, tree)
		}
	}
	if len(runner.executed) != 0 {
		t.Fatalf("expected no git commands for root paths, got %v", runner.executed)
	}

	tree, err := syncer.GetPathTree(context.Background(), "/tmp/repo", "apps/nginx/")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tree != "def456" {
		t.Errorf("expected def456, got %q", tree)
	}
	wantCmd := "git rev-parse HEAD:apps/nginx"
	if len(runner.executed) != 1 || runner.executed[0] != wantCmd {
		t.Errorf("expected %q, got %v", wantCmd, runner.executed)
	}
}

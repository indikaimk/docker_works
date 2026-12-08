package compose

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/indikaimk/docker_works/internal/config"
)

func TestDeployBlueGreenCutoverAndTeardown(t *testing.T) {
	workDir := t.TempDir()
	traefikDir := t.TempDir()
	traefikFile := filepath.Join(traefikDir, "web.yml")

	runner := &mockRunner{}
	service := NewService(runner, nil)

	app := &config.AppConfig{
		Name:               "web",
		Strategy:           config.StrategyBlueGreen,
		WorkDir:            workDir,
		ComposeFiles:       []string{"docker-compose.yml"},
		HealthCheckTimeout: 2 * time.Second,
		AutoPrune:          true,
		BlueGreen: &config.BlueGreenConfig{
			TraefikFile:  traefikFile,
			RouterRule:   "Host(`web.example.com`)",
			EntryPoints:  []string{"websecure"},
			CertResolver: "letsencrypt",
			ServiceName:  "web",
			Port:         8080,
			DrainTimeout: 10 * time.Millisecond,
		},
	}

	// Currently blue is active -> should deploy green, switch Traefik to green, and tear down blue
	nextColor, err := service.DeployBlueGreen(context.Background(), app, "docker compose", "blue")
	if err != nil {
		t.Fatalf("DeployBlueGreen failed: %v", err)
	}
	if nextColor != "green" {
		t.Errorf("expected nextColor 'green', got %q", nextColor)
	}

	expectedSeq := []string{
		"docker compose -p web-green -f docker-compose.yml pull",
		"docker compose -p web-green -f docker-compose.yml up -d --remove-orphans",
		"docker compose -p web-green -f docker-compose.yml ps --format json",
		"docker compose -p web-blue -f docker-compose.yml down",
		"docker image prune -f",
	}
	if len(runner.commands) != len(expectedSeq) {
		t.Fatalf("expected %d commands, got %d:\n%v", len(expectedSeq), len(runner.commands), runner.commands)
	}
	for i, exp := range expectedSeq {
		if runner.commands[i] != exp {
			t.Errorf("step %d: expected %q, got %q", i, exp, runner.commands[i])
		}
	}

	traefikData, err := os.ReadFile(traefikFile)
	if err != nil {
		t.Fatalf("expected traefik file at %s: %v", traefikFile, err)
	}
	if !strings.Contains(string(traefikData), "http://web-green-web-1:8080") {
		t.Errorf("expected traefik config to point to green container, got:\n%s", string(traefikData))
	}
}

func TestDeployBlueGreenHealthFailurePreservesActiveColor(t *testing.T) {
	workDir := t.TempDir()
	traefikDir := t.TempDir()
	traefikFile := filepath.Join(traefikDir, "web.yml")

	runner := &mockRunner{
		psOutput: `[{"Name":"web-green-web-1","Service":"web","State":"running","Health":"unhealthy"}]`,
	}
	service := NewService(runner, nil)

	app := &config.AppConfig{
		Name:               "web",
		Strategy:           config.StrategyBlueGreen,
		WorkDir:            workDir,
		ComposeFiles:       []string{"docker-compose.yml"},
		HealthCheckTimeout: 2 * time.Second,
		BlueGreen: &config.BlueGreenConfig{
			TraefikFile: traefikFile,
			RouterRule:  "Host(`web.example.com`)",
			Port:        8080,
		},
	}

	nextColor, err := service.DeployBlueGreen(context.Background(), app, "docker compose", "blue")
	if err == nil {
		t.Fatalf("expected error on unhealthy green stack, got nil")
	}
	if nextColor != "blue" {
		t.Errorf("expected active color to remain 'blue', got %q", nextColor)
	}
	if _, statErr := os.Stat(traefikFile); !os.IsNotExist(statErr) {
		t.Errorf("expected traefik file NOT to be written on failed healthcheck")
	}
}

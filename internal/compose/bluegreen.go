package compose

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/indikaimk/docker_works/internal/config"
	"gopkg.in/yaml.v3"
)

func nextBlueGreenColor(activeColor string) string {
	if strings.EqualFold(activeColor, "blue") {
		return "green"
	}
	return "blue"
}

func blueGreenTargetURL(app *config.AppConfig, color string) string {
	if color == "blue" && app.BlueGreen.BlueURL != "" {
		return app.BlueGreen.BlueURL
	}
	if color == "green" && app.BlueGreen.GreenURL != "" {
		return app.BlueGreen.GreenURL
	}
	svc := app.BlueGreen.ServiceName
	if svc == "" {
		svc = app.Name
	}
	return fmt.Sprintf("http://%s-%s-%s-1:%d", app.Name, color, svc, app.BlueGreen.Port)
}

func writeTraefikDynamicConfig(app *config.AppConfig, color string) error {
	targetURL := blueGreenTargetURL(app, color)

	router := map[string]any{
		"rule":    app.BlueGreen.RouterRule,
		"service": app.Name,
	}
	if len(app.BlueGreen.EntryPoints) > 0 {
		router["entryPoints"] = app.BlueGreen.EntryPoints
	}
	if app.BlueGreen.CertResolver != "" {
		router["tls"] = map[string]any{
			"certResolver": app.BlueGreen.CertResolver,
		}
	}

	doc := map[string]any{
		"http": map[string]any{
			"routers": map[string]any{
				app.Name: router,
			},
			"services": map[string]any{
				app.Name: map[string]any{
					"loadBalancer": map[string]any{
						"servers": []map[string]string{
							{"url": targetURL},
						},
					},
				},
			},
		},
	}

	data, err := yaml.Marshal(doc)
	if err != nil {
		return fmt.Errorf("failed to marshal traefik config: %w", err)
	}

	dir := filepath.Dir(app.BlueGreen.TraefikFile)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create traefik dynamic dir %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".traefik-tmp-*")
	if err != nil {
		return fmt.Errorf("failed to create temp traefik config: %w", err)
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, app.BlueGreen.TraefikFile); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to atomically update traefik config %s: %w", app.BlueGreen.TraefikFile, err)
	}
	return nil
}

func (s *Service) executeComposeProject(ctx context.Context, app *config.AppConfig, composeCmd, projectName, color, subCmd string, extraArgs ...string) (string, error) {
	bin, baseArgs := s.getBinaryAndBaseArgs(composeCmd)
	var args []string
	args = append(args, baseArgs...)
	if projectName != "" {
		args = append(args, "-p", projectName)
	}
	args = append(args, buildComposeArgs(app.ComposeFiles, app.EnvFiles, subCmd, extraArgs...)...)

	env := []string{
		fmt.Sprintf("DOCKER_WORKS_APP=%s", app.Name),
		fmt.Sprintf("DOCKER_WORKS_COLOR=%s", color),
	}
	s.logger.Info("Executing compose command", "app", app.Name, "project", projectName, "command", bin+" "+strings.Join(args, " "), "dir", app.WorkDir)
	return s.runner.Run(ctx, app.WorkDir, env, bin, args...)
}

func (s *Service) waitForProjectHealth(ctx context.Context, app *config.AppConfig, composeCmd, projectName, color string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	pollInterval := 2 * time.Second
	if timeout < 5*time.Second {
		pollInterval = 50 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("blue-green health check timed out after %v", timeout)
		}

		out, err := s.executeComposeProject(ctx, app, composeCmd, projectName, color, "ps", "--format", "json")
		if err == nil {
			statuses, parseErr := ParseContainerStatuses(out)
			if parseErr == nil {
				eval := EvaluateStatuses(statuses)
				if eval.Failed {
					return fmt.Errorf("health check failed: %s", eval.FailureReason)
				}
				if eval.AllHealthy {
					return nil
				}
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func (s *Service) runHookWithColor(ctx context.Context, hookCmd, dir, appName, color string) error {
	if strings.TrimSpace(hookCmd) == "" {
		return nil
	}
	s.logger.Info("Running hook", "app", appName, "color", color, "hook", hookCmd)
	env := []string{
		fmt.Sprintf("DOCKER_WORKS_APP=%s", appName),
		fmt.Sprintf("DOCKER_WORKS_COLOR=%s", color),
	}
	output, err := s.runner.Run(ctx, dir, env, "/bin/sh", "-c", hookCmd)
	if err != nil {
		return fmt.Errorf("hook failed: %w: %s", err, strings.TrimSpace(output))
	}
	return nil
}

// DeployBlueGreen brings up the idle color stack, verifies health + pre_cutover hook,
// atomically switches Traefik's dynamic config file, drains, and tears down the old color.
func (s *Service) DeployBlueGreen(ctx context.Context, app *config.AppConfig, composeCmd, activeColor string) (string, error) {
	if app.BlueGreen == nil {
		return activeColor, fmt.Errorf("blue_green config is required")
	}

	nextColor := nextBlueGreenColor(activeColor)
	nextProject := fmt.Sprintf("%s-%s", app.Name, nextColor)

	s.logger.Info("Starting blue-green deployment", "app", app.Name, "active_color", activeColor, "next_color", nextColor, "project", nextProject)

	if err := os.MkdirAll(app.WorkDir, 0755); err != nil {
		return activeColor, fmt.Errorf("failed to create app workdir %s: %w", app.WorkDir, err)
	}
	if err := s.decryptSopsFiles(ctx, app); err != nil {
		return activeColor, err
	}
	if err := s.renderTemplates(app); err != nil {
		return activeColor, err
	}
	if app.Hooks.PreDeploy != "" {
		if err := s.runHookWithColor(ctx, app.Hooks.PreDeploy, app.WorkDir, app.Name, nextColor); err != nil {
			return activeColor, fmt.Errorf("pre-deploy hook failed: %w", err)
		}
	}

	if out, err := s.executeComposeProject(ctx, app, composeCmd, nextProject, nextColor, "pull"); err != nil {
		s.logger.Warn("compose pull returned error (might be using local build images)", "app", app.Name, "output", out, "err", err)
	}
	if out, err := s.executeComposeProject(ctx, app, composeCmd, nextProject, nextColor, "up", "-d", "--remove-orphans"); err != nil {
		return activeColor, fmt.Errorf("failed to start %s stack: %w, output: %s", nextColor, err, out)
	}

	if err := s.waitForProjectHealth(ctx, app, composeCmd, nextProject, nextColor, app.HealthCheckTimeout); err != nil {
		s.logger.Warn("Blue-green health check failed; tearing down idle stack while active stack stays live", "app", app.Name, "failed_color", nextColor, "error", err)
		_, _ = s.executeComposeProject(ctx, app, composeCmd, nextProject, nextColor, "down")
		return activeColor, fmt.Errorf("blue-green health check failed (%s): %w", nextColor, err)
	}

	if app.BlueGreen.PreCutover != "" {
		if err := s.runHookWithColor(ctx, app.BlueGreen.PreCutover, app.WorkDir, app.Name, nextColor); err != nil {
			s.logger.Warn("pre_cutover smoke test failed; tearing down idle stack", "app", app.Name, "failed_color", nextColor, "error", err)
			_, _ = s.executeComposeProject(ctx, app, composeCmd, nextProject, nextColor, "down")
			return activeColor, fmt.Errorf("pre_cutover hook failed (%s): %w", nextColor, err)
		}
	}

	// Atomic Traefik File Provider cutover
	if err := writeTraefikDynamicConfig(app, nextColor); err != nil {
		_, _ = s.executeComposeProject(ctx, app, composeCmd, nextProject, nextColor, "down")
		return activeColor, err
	}
	s.logger.Info("Traefik traffic switched", "app", app.Name, "active_color", nextColor, "traefik_file", app.BlueGreen.TraefikFile)

	// Drain and optionally tear down old active color
	if activeColor != "" && activeColor != nextColor && !app.BlueGreen.KeepStandby {
		if app.BlueGreen.DrainTimeout > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(app.BlueGreen.DrainTimeout):
			}
		}
		oldProject := fmt.Sprintf("%s-%s", app.Name, activeColor)
		s.logger.Info("Drained and stopping previous color stack", "app", app.Name, "old_color", activeColor, "project", oldProject)
		if _, err := s.executeComposeProject(ctx, app, composeCmd, oldProject, activeColor, "down"); err != nil {
			s.logger.Warn("Failed to stop previous color stack", "project", oldProject, "error", err)
		}
	}

	if app.Hooks.PostDeploy != "" {
		if err := s.runHookWithColor(ctx, app.Hooks.PostDeploy, app.WorkDir, app.Name, nextColor); err != nil {
			if activeColor != "" {
				_ = writeTraefikDynamicConfig(app, activeColor)
				return activeColor, fmt.Errorf("post-deploy hook failed (reverted Traefik to %s): %w", activeColor, err)
			}
			return nextColor, fmt.Errorf("post-deploy hook failed: %w", err)
		}
	}

	if app.AutoPrune {
		if _, err := s.Prune(ctx, composeCmd); err != nil {
			s.logger.Warn("Failed to prune container images", "error", err)
		}
	}

	s.logger.Info("Blue-green deployment finished", "app", app.Name, "active_color", nextColor)
	return nextColor, nil
}

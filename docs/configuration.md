# Configuration

DockerWorks is configured via a YAML file (default search order: `config.yaml`, `config.yml`, `/etc/docker-works/config.yaml`, `/etc/docker-works/config.yml`). Environment variables such as `${GITHUB_TOKEN}` or `$VAR` are expanded when loading the file, and leading `~/` paths (e.g. `state_dir`, `work_dir`, `quadlet.dir`, `token_file`, `ssh_key_path`) expand to `$HOME`.

## Full Example

```yaml
server:
  enabled: true
  listen: "127.0.0.1:8080"
  webhook_secret: "secret-token"

defaults:
  runtime: "docker"                 # "docker" (default) or "podman"
  git_poll_interval: "2m"
  registry_poll_interval: "5m"
  compose_command: "docker compose" # Defaults to "podman compose" when runtime is "podman"
  state_dir: "/var/lib/docker-works"
  health_check_timeout: "60s"
  auto_rollback: true

apps:
  - name: "my-web-service"
    enabled: true
    work_dir: "/var/lib/docker-works/apps/my-web-service"
    compose_files:
      - "docker-compose.yml"
    env_files:
      - "/etc/docker-works/secrets/my-web-service.env"
    git:
      repo: "https://github.com/myorg/infra.git"
      branch: "main"
      path: "services/web"
      poll_interval: "1m"
      auth:
        token: "${GITHUB_TOKEN}"
    hooks:
      pre_deploy: "echo 'Starting deployment...'"
      post_deploy: "docker compose exec -T web ./db-migrate.sh"
      on_rollback: "echo 'Rolled back after healthcheck failure'"
    auto_rollback: true
    auto_prune: true
```

## Reference

### `server`

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `enabled` | `bool` | `false` | Enables the HTTP server for `/healthz` and `/webhooks/{app}`. |
| `listen` | `string` | `"127.0.0.1:8080"` | Address and port to bind. |
| `webhook_secret` | `string` | `""` | Default webhook secret used when an app does not define `webhook.secret`. |
| `metrics_enabled` | `bool` | `false` | Exposes Prometheus metrics at `GET /metrics` on `server.listen`. |

### `defaults`

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `runtime` | `string` | `"docker"` | Container runtime: `"docker"` or `"podman"`. |
| `git_poll_interval` | `duration` | `"2m"` | Default polling interval for Git watchers. |
| `registry_poll_interval` | `duration` | `"5m"` | Default polling interval for registry watchers. |
| `compose_command` | `string` | `"docker compose"` / `"podman compose"` | Compose CLI invocation. Automatically defaults to `"podman compose"` when `runtime: "podman"`. |
| `state_dir` | `string` | `"/var/lib/docker-works"` | Directory for `state.json` and default app `work_dir` paths. |
| `health_check_timeout` | `duration` | `"60s"` | Maximum time to wait for containers to report healthy after `up`. |
| `auto_rollback` | `bool` | `true` | Automatically roll back on failed health checks. |
| `dry_run` | `bool` | `false` | Default shadow/dry-run mode across apps (see [Dry-Run & Migration](dry-run.md)). |
| `git` | `object` | `nil` | Default `repo`, `branch`, `path`, `poll_interval`, and `auth` inherited by `apps[].git` (ideal for monorepos). |

### `config_git` *(Self-Config GitOps & Hot Reload)*

Allows `docker-works` to pull its own `config.yaml` (and `apps_dir`) from a Git repository and hot-reload watchers automatically when valid commits are pushed (also pulled on `docker-works sync`). Invalid commits are rejected and skipped while keeping the active configuration running.

```yaml
# Minimal bootstrap /etc/docker-works/config.yaml on the host
defaults:
  runtime: "podman"
  state_dir: "/var/lib/docker-works"

config_git:
  repo: "https://github.com/myorg/docker-works-configs.git"
  branch: "main"
  path: "hosts/prod-01"          # Subdirectory inside repo (default: ".")
  config_file: "config.yaml"     # Config filename inside path (default: "config.yaml")
  poll_interval: "2m"            # Defaults to defaults.git_poll_interval
  auth:
    token: "${GITHUB_TOKEN}"     # Or token_file / ssh_key_path / username+password / password_file
```

### `apps_dir` *(Multi-File App Configs)*

Optional directory path (relative to the config file, or absolute) containing `*.yaml` / `*.yml` app definitions. Each file can define either a single app object or an `apps:` list:

```yaml
apps_dir: "apps.d" # Loads apps.d/*.yaml in alphabetical order
```

### `apps[]`

Each app must specify at least one watcher (`git` or `registry`) and a unique `name`.

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `name` | `string` | *(required)* | Unique application identifier (also used in `/webhooks/{name}`). |
| `enabled` | `bool` | `true` | Set to `false` to disable watching/syncing this app. |
| `state` | `string` | `"present"` | Set to `"absent"` to tear down the app (`compose down` or `systemctl stop` + delete synced Quadlets), remove its `work_dir`, and clear its state before deleting it from `config.yaml` (or use `docker-works remove <app>`). |
| `mode` | `string` | `"compose"` | Deployment mode: `"compose"` or `"quadlet"` (auto-defaults to `"quadlet"` if `quadlet:` is set; requires `defaults.runtime: "podman"`). |
| `strategy` | `string` | `"recreate"` | Deployment strategy: `"recreate"` or `"blue_green"` (auto-defaults to `"blue_green"` if `blue_green:` is set; see [Blue-Green (Traefik)](blue-green.md)). |
| `work_dir` | `string` | `<state_dir>/apps/<name>` | Working directory for the project (relative paths resolve from config file directory). |
| `compose_files` | `[]string` | `["docker-compose.yml"]` | Compose files passed with `-f` (used in `compose` mode). |
| `env_files` | `[]string` | `[]` | Env files passed with `--env-file` (used in `compose` mode). |
| `quadlet` | `object` | `{}` | Optional Quadlet settings (`dir`, `files`, `services`, `user_mode`) used in `quadlet` mode. See [Podman Guide](podman.md#podman-quadlets-mode-quadlet). |
| `auto_prune` | `bool` | `false` | Runs `<runtime> image prune -f` after a healthy deployment. |
| `health_check_timeout` | `duration` | `defaults.health_check_timeout` | Per-app override for health check timeout. |
| `auto_rollback` | `bool` | `defaults.auto_rollback` | Per-app override for automatic rollback. |
| `dry_run` | `bool` | `defaults.dry_run` | Per-app override for dry-run / shadow mode (see [Dry-Run & Migration](dry-run.md)). |

#### `apps[].git`

Apps inherit any unset `repo`, `branch`, `path`, `poll_interval`, and `auth` fields from `defaults.git` (useful when deploying multiple apps from a single monorepo — see [Monorepo Best Practices](monorepos.md)). If an app omits `git`, `registry`, and `oci` completely while `defaults.git` is set, it automatically uses `defaults.git` as-is:

```yaml
defaults:
  git:
    repo: "https://gitlab.example.com/group/monorepo.git"
    branch: "main"
    auth:
      token: "${GITLAB_TOKEN}"

apps:
  - name: "prom-nfv-a1"
    git:
      path: "docker-works-apps/prom-nfv-a1"
  - name: "prom-nfv-a2"
    git:
      path: "docker-works-apps/prom-nfv-a2"
  - name: "other-repo-app"
    git:
      repo: "https://github.com/myorg/other-app.git"
      auth:
        token: "${OTHER_APP_TOKEN}" # Overrides defaults.git.auth.token for this repo
```

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `repo` | `string` | *(required)* | Git repository URL (HTTPS or SSH). |
| `branch` | `string` | `"main"` | Branch to track. |
| `path` | `string` | `"."` | Subdirectory inside the repository containing Compose or Quadlet files (checked out via Git sparse checkout when non-`.`). |
| `poll_interval` | `duration` | `defaults.git_poll_interval` | How often to run `git ls-remote`. |
| `auth.ssh_key_path` | `string` | `""` | Path to SSH private key for private repos. |
| `auth.token` | `string` | `""` | HTTPS personal access token. |
| `auth.token_file` | `string` | `""` | Path to a file containing the HTTPS token (trimmed; relative paths resolve from config dir). |
| `auth.username` / `password` | `string` | `""` | HTTPS basic credentials. |
| `auth.password_file` | `string` | `""` | Path to a file containing the HTTPS password (trimmed; relative paths resolve from config dir). |

#### `apps[].registry`

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `watch_images` | `[]string` | *(required)* | Image references to monitor (e.g. `ghcr.io/myorg/api:latest`). |
| `poll_interval` | `duration` | `defaults.registry_poll_interval` | How often to inspect remote manifest digests. |
| `auth.<domain>` | `object` | `{}` | Optional per-registry credentials (`token` or `username`/`password`). Falls back to `~/.docker/config.json` and Podman `auth.json`. |

#### `apps[].oci` *(Gitless Config Bundles)*

Pulls Compose, Quadlet, and config files directly from an OCI registry (pushed via `oras push` or as an OCI config image) into `work_dir`, enabling a completely gitless workflow with digest-pinned rollbacks. See [Gitless Mode (OCI)](gitless.md) for a full walkthrough.

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `artifact` | `string` | *(required)* | OCI artifact reference (e.g. `ghcr.io/myorg/my-app-config:latest`). |
| `poll_interval` | `duration` | `defaults.registry_poll_interval` | How often to inspect the remote artifact manifest digest. |
| `auth.<domain>` | `object` | `{}` | Optional per-registry credentials (`token` or `username`/`password`). Falls back to `~/.docker/config.json` and Podman `auth.json`. |

#### `apps[].hooks`

Shell commands executed via `/bin/sh -c` in `work_dir` with `DOCKER_WORKS_APP=<name>`:

- `pre_deploy`: Runs before `pull` and `up`.
- `post_deploy`: Runs only after containers pass the health check.
- `on_rollback`: Runs when a deployment fails health checks and triggers a rollback.

#### `apps[].sops` *(Encrypted Secrets in Git / OCI)*

Decrypts [SOPS](https://github.com/getsops/sops)-encrypted files into `work_dir` with `0600` permissions before `pre_deploy` and container startup (and re-decrypts on rollback). Requires the `sops` CLI on `PATH`. See [Secrets Management](secrets.md) for full `age` and AWS KMS workflows.

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `age_key` | `string` | `""` | Inline/env-expanded `age` private key (`SOPS_AGE_KEY`), e.g. `"${SOPS_AGE_KEY}"`. |
| `age_key_file` | `string` | `""` | Path to an `age` key file (`SOPS_AGE_KEY_FILE`). |
| `files[].source` | `string` | *(required)* | Encrypted file path relative to `work_dir` (e.g. `secrets.enc.env`). |
| `files[].target` | `string` | *(auto-derived)* | Decrypted output path relative to `work_dir` (strips `.enc.` / `.enc`, or defaults to `.env`). |
| `files[].output_type` | `string` | `""` | Optional SOPS `--output-type`: `dotenv`, `yaml`, `json`, or `binary`. |

#### `apps[].templates` *(Go `text/template` Rendering)*

Renders Go `text/template` files (`.tmpl`, `.tpl`, `.gotmpl`) into `work_dir` before `pre_deploy` and container startup (and re-renders on rollback). Uses `missingkey=error` so missing variables fail fast. See [Templates](templating.md) for a Jinja2 conversion guide and built-in functions.

```yaml
apps:
  - name: "prometheus"
    templates:
      vars_files:
        - "vars.yaml"                  # Relative to work_dir (or absolute host path)
      vars:
        env_name: "prod"               # Inline vars override vars_files
      files:
        - source: "prometheus.yml.tmpl"
          target: "prometheus.yml"     # Optional (auto-strips .tmpl/.tpl/.gotmpl)
```

Example `prometheus.yml.tmpl`:

```yaml
scrape_configs:
  - job_name: "Datacenter Switches"
    static_configs:
      - targets:
        {{- range .datacenter_switches }}
        - {{ .hostname }}
        {{- end }}
```

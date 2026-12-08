# Blue-Green Deployments with Traefik

DockerWorks supports zero-downtime **Blue-Green deployments** (`strategy: "blue_green"`) on a single host using **Traefik's File Provider** for atomic traffic cutovers.

## How It Works

1. DockerWorks tracks `active_color` (`blue` or `green`) in `state.json`.
2. On update, it starts the idle color stack (`<app>-blue` or `<app>-green` via `compose -p`) while the active color continues serving production traffic.
3. It runs SOPS decryption, Go templates, `pre_deploy`, container health checks (`ps --format json`), and an optional `pre_cutover` smoke-test hook.
   - If any step fails, the idle color is torn down and production traffic is **never** touched.
4. Once healthy, DockerWorks atomically writes Traefik's dynamic config file (`traefik_file`) pointing the router/service to the new color.
5. After `drain_timeout`, DockerWorks tears down the previous color (unless `keep_standby: true`).

---

## Traefik Setup

Enable the File Provider in your `traefik.yml` (mounted to `/etc/traefik/dynamic` on the host):

```yaml
providers:
  file:
    directory: "/etc/traefik/dynamic"
    watch: true
```

Make sure Traefik and your Blue/Green Compose stacks share an external Docker/Podman network (e.g. `traefik-net`).

---

## DockerWorks Configuration Example

```yaml
apps:
  - name: "web-app"
    strategy: "blue_green" # Auto-set if blue_green: is present
    blue_green:
      traefik_file: "/etc/traefik/dynamic/web-app.yml"
      router_rule: "Host(`app.example.com`)"
      entrypoints: ["websecure"]
      cert_resolver: "letsencrypt"
      service_name: "web"       # Service name inside docker-compose.yml
      port: 8080                # Container port
      drain_timeout: "10s"      # Wait before stopping old color
      # pre_cutover: "curl -sf http://web-app-${DOCKER_WORKS_COLOR}-web-1:8080/healthz"
      # blue_url / green_url can override default container DNS URLs
    git:
      repo: "https://github.com/myorg/web-app.git"
    auto_prune: true
```

*(Note: DockerWorks sets `DOCKER_WORKS_APP` and `DOCKER_WORKS_COLOR=blue|green` for `compose` and hooks. Avoid hardcoding a static `container_name:` in `docker-compose.yml` so both `blue` and `green` can run side-by-side during cutover.)*

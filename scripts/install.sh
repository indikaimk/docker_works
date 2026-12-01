#!/usr/bin/env bash
set -euo pipefail

# DockerWorks Installer Script
# Supports direct execution via curl:
#   curl -fsSL https://raw.githubusercontent.com/indikaimk/docker_works/main/scripts/install.sh | sudo bash
#   curl -fsSL https://raw.githubusercontent.com/indikaimk/docker_works/main/scripts/install.sh | sudo bash -s -- --version 0.1.0

VERSION="${VERSION:-}"
SKIP_DOCKER="${SKIP_DOCKER:-0}"
BUILD_FROM_SOURCE="${BUILD_FROM_SOURCE:-0}"
RUNTIME="${RUNTIME:-}"
ROOTLESS="${ROOTLESS:-0}"

# Parse optional arguments first so --help works without sudo
while [ $# -gt 0 ]; do
  case "$1" in
    -v|--version)
      VERSION="$2"
      shift 2
      ;;
    -r|--runtime)
      RUNTIME="$2"
      shift 2
      ;;
    --rootless|--user)
      ROOTLESS=1
      shift
      ;;
    --skip-docker)
      SKIP_DOCKER=1
      shift
      ;;
    --build)
      BUILD_FROM_SOURCE=1
      shift
      ;;
    -h|--help)
      echo "DockerWorks Automated Installer"
      echo ""
      echo "Usage:"
      echo "  Rootless:    curl -fsSL https://raw.githubusercontent.com/indikaimk/docker_works/main/scripts/install.sh | bash"
      echo "  System-wide: curl -fsSL https://raw.githubusercontent.com/indikaimk/docker_works/main/scripts/install.sh | sudo bash"
      echo ""
      echo "Options:"
      echo "  -v, --version <ver>       Install a specific release version (default: latest)"
      echo "  -r, --runtime <runtime>   Container runtime: docker or podman (auto-detected if omitted)"
      echo "      --rootless, --user    Install as current non-root user (auto-enabled when not root)"
      echo "      --skip-docker         Skip automatic container runtime & Compose installation check"
      echo "      --build               Force building from local source (requires Go)"
      echo "  -h, --help                Show this help message"
      exit 0
      ;;
    *)
      echo "Warning: Unknown option '$1' ignored"
      shift
      ;;
  esac
done

echo "=== Installing DockerWorks ==="

if [ "$ROOTLESS" = "1" ] && [ "$EUID" -eq 0 ]; then
  echo "Error: --rootless mode must be run as a non-root user (do not use sudo)."
  exit 1
fi

if [ "$ROOTLESS" != "1" ] && [ "$EUID" -ne 0 ]; then
  echo "Non-root user detected; using rootless user installation."
  ROOTLESS=1
fi

if [ "$ROOTLESS" = "1" ]; then
  BIN_DIR="${HOME}/.local/bin"
  CONFIG_DIR="${XDG_CONFIG_HOME:-${HOME}/.config}/docker-works"
  STATE_DIR="${XDG_DATA_HOME:-${HOME}/.local/share}/docker-works"
  SYSTEMD_DIR="${XDG_CONFIG_HOME:-${HOME}/.config}/systemd/user"
else
  BIN_DIR="/usr/local/bin"
  CONFIG_DIR="/etc/docker-works"
  STATE_DIR="/var/lib/docker-works"
  SYSTEMD_DIR="/etc/systemd/system"
fi
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd || pwd)"

# Detect OS and Architecture
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$ARCH" in
  x86_64|amd64) TARGET_ARCH="amd64" ;;
  aarch64|arm64) TARGET_ARCH="arm64" ;;
  *)
    echo "Error: Unsupported architecture: $ARCH (DockerWorks provides binaries for Intel/AMD amd64 and ARM arm64)."
    exit 1
    ;;
esac

echo "Detected platform: ${OS}/${TARGET_ARCH}"
GITHUB_REPO="indikaimk/docker_works"

# Discover latest version if not explicitly supplied
get_latest_version() {
  local tag=""
  if command -v curl >/dev/null 2>&1; then
    tag=$(curl -sSL -o /dev/null -w "%{url_effective}" "https://github.com/${GITHUB_REPO}/releases/latest" 2>/dev/null | awk -F'/' '{print $NF}' || true)
  fi
  if [ -n "$tag" ] && [ "$tag" != "latest" ] && [ "$tag" != "releases" ]; then
    echo "${tag#v}"
    return 0
  fi
  echo "0.1.0"
}

if [ -z "$VERSION" ]; then
  VERSION="$(get_latest_version)"
fi
VERSION="${VERSION#v}"

# Auto-detect runtime if not specified
if [ -z "$RUNTIME" ]; then
  if ! command -v docker >/dev/null 2>&1 && command -v podman >/dev/null 2>&1; then
    RUNTIME="podman"
  else
    RUNTIME="docker"
  fi
fi

if [ "$RUNTIME" != "docker" ] && [ "$RUNTIME" != "podman" ]; then
  echo "Error: Unsupported runtime '$RUNTIME'. Expected 'docker' or 'podman'."
  exit 1
fi

echo "Container runtime: ${RUNTIME}"

# 1. Check Container Runtime & Compose prerequisites
if [ "${SKIP_DOCKER}" != "1" ]; then
  if [ "$RUNTIME" = "podman" ]; then
    echo "1. Checking Podman & Compose prerequisites..."
    if ! command -v podman >/dev/null 2>&1 || ! podman compose version >/dev/null 2>&1; then
      echo "   Error: Podman and 'podman compose' are required for runtime=podman."
      echo "   Please install Podman 4.1+ and a compose provider (e.g. docker-compose), or pass --skip-docker."
      exit 1
    else
      echo "   Podman and Podman Compose are already present:"
      echo "   - $(podman --version)"
      echo "   - $(podman compose version)"
    fi
  else
    echo "1. Checking Docker & Compose prerequisites..."
    if [ "$ROOTLESS" = "1" ]; then
      ROOTLESS_SOCK="unix://${XDG_RUNTIME_DIR:-/run/user/$(id -u)}/docker.sock"
      if ! command -v docker >/dev/null 2>&1 || ! docker compose version >/dev/null 2>&1 || ! DOCKER_HOST="$ROOTLESS_SOCK" docker info >/dev/null 2>&1; then
        echo "   Rootless Docker or Docker Compose plugin not ready for user '${USER}'."
        if [ -f "${SCRIPT_DIR}/setup-docker.sh" ]; then
          echo "   Running automated Rootless Docker setup..."
          bash "${SCRIPT_DIR}/setup-docker.sh" --rootless
        elif command -v curl >/dev/null 2>&1; then
          echo "   Fetching and running Rootless Docker setup script..."
          curl -fsSL "https://raw.githubusercontent.com/${GITHUB_REPO}/main/scripts/setup-docker.sh" | bash -s -- --rootless
        else
          echo "   Error: Rootless Docker is required. Please run setup-docker.sh --rootless or pass --skip-docker."
          exit 1
        fi
      else
        echo "   Rootless Docker and Docker Compose are already active:"
        echo "   - $(docker --version)"
        echo "   - $(docker compose version)"
      fi
    elif ! command -v docker >/dev/null 2>&1 || ! docker compose version >/dev/null 2>&1; then
      echo "   Docker or Docker Compose plugin not found on this host."
      if [ -f "${SCRIPT_DIR}/setup-docker.sh" ]; then
        echo "   Running automated Docker setup for host..."
        bash "${SCRIPT_DIR}/setup-docker.sh"
      elif command -v curl >/dev/null 2>&1; then
        echo "   Fetching and running host Docker setup script..."
        curl -fsSL "https://raw.githubusercontent.com/${GITHUB_REPO}/main/scripts/setup-docker.sh" | bash
      else
        echo "   Error: Docker is required. Please install Docker and docker compose plugin."
        exit 1
      fi
    else
      echo "   Docker and Docker Compose are already present:"
      echo "   - $(docker --version)"
      echo "   - $(docker compose version)"
    fi
  fi
else
  echo "1. Skipping runtime check (--skip-docker specified)."
fi

# 2. Installing binary
echo "2. Installing DockerWorks binary..."
mkdir -p "${BIN_DIR}"
TMP_DIR=""
cleanup() {
  if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
}
trap cleanup EXIT

PREBUILT_BIN=""
if [ -f "./docker-works" ]; then
  PREBUILT_BIN="./docker-works"
elif [ -f "${SCRIPT_DIR}/../docker-works" ]; then
  PREBUILT_BIN="${SCRIPT_DIR}/../docker-works"
elif [ -f "${SCRIPT_DIR}/docker-works" ]; then
  PREBUILT_BIN="${SCRIPT_DIR}/docker-works"
elif [ -f "./bin/docker-works" ]; then
  PREBUILT_BIN="./bin/docker-works"
fi

if [ "$BUILD_FROM_SOURCE" = "1" ] && command -v go >/dev/null 2>&1 && [ -f "./cmd/docker-works/main.go" ]; then
  echo "   Building binary from local source with Go..."
  go build -ldflags="-s -w" -o /tmp/docker-works ./cmd/docker-works
  mv /tmp/docker-works "${BIN_DIR}/docker-works"
elif [ -n "$PREBUILT_BIN" ]; then
  echo "   Using local pre-compiled binary: ${PREBUILT_BIN}"
  cp "${PREBUILT_BIN}" "${BIN_DIR}/docker-works"
else
  echo "   Downloading pre-compiled binary for ${OS}/${TARGET_ARCH} (v${VERSION})..."
  TMP_DIR="$(mktemp -d)"
  TAR_FILE="docker-works_${VERSION}_${OS}_${TARGET_ARCH}.tar.gz"
  TAR_URL="https://github.com/${GITHUB_REPO}/releases/download/v${VERSION}/${TAR_FILE}"
  CHECKSUMS_URL="https://github.com/${GITHUB_REPO}/releases/download/v${VERSION}/checksums.txt"

  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$TAR_URL" -o "${TMP_DIR}/${TAR_FILE}"
    if curl -fsSL "$CHECKSUMS_URL" -o "${TMP_DIR}/checksums.txt" 2>/dev/null && command -v sha256sum >/dev/null 2>&1; then
      echo "   Verifying SHA256 checksum..."
      (cd "$TMP_DIR" && grep " ${TAR_FILE}$" checksums.txt | sha256sum -c -)
    else
      echo "   Warning: Skipping SHA256 checksum verification (checksums.txt or sha256sum unavailable)."
    fi
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "${TMP_DIR}/${TAR_FILE}" "$TAR_URL"
    if wget -qO "${TMP_DIR}/checksums.txt" "$CHECKSUMS_URL" 2>/dev/null && command -v sha256sum >/dev/null 2>&1; then
      echo "   Verifying SHA256 checksum..."
      (cd "$TMP_DIR" && grep " ${TAR_FILE}$" checksums.txt | sha256sum -c -)
    else
      echo "   Warning: Skipping SHA256 checksum verification (checksums.txt or sha256sum unavailable)."
    fi
  else
    echo "   Error: curl or wget is required to download binary."
    exit 1
  fi

  tar -xzf "${TMP_DIR}/${TAR_FILE}" -C "$TMP_DIR"
  cp "${TMP_DIR}/docker-works" "${BIN_DIR}/docker-works"
fi

chmod +x "${BIN_DIR}/docker-works"
echo "   Installed ${BIN_DIR}/docker-works"

# 3. Setting up directories & configuration
echo "3. Setting up directories..."
mkdir -p "${CONFIG_DIR}"
mkdir -p "${STATE_DIR}/apps"

if [ ! -f "${CONFIG_DIR}/config.yaml" ]; then
  CONFIG_SRC=""
  for p in "./examples/config.example.yaml" "${SCRIPT_DIR}/../examples/config.example.yaml" "${SCRIPT_DIR}/config.example.yaml" "${TMP_DIR:-}/examples/config.example.yaml"; do
    if [ -f "$p" ]; then
      CONFIG_SRC="$p"
      break
    fi
  done

  if [ -n "$CONFIG_SRC" ]; then
    echo "   Copying example configuration to ${CONFIG_DIR}/config.yaml"
    cp "$CONFIG_SRC" "${CONFIG_DIR}/config.yaml"
  elif command -v curl >/dev/null 2>&1; then
    echo "   Fetching example configuration from repository..."
    curl -fsSL "https://raw.githubusercontent.com/${GITHUB_REPO}/main/examples/config.example.yaml" -o "${CONFIG_DIR}/config.yaml"
  fi
  if [ "$ROOTLESS" = "1" ] && [ -f "${CONFIG_DIR}/config.yaml" ]; then
    CFG_TMP="$(mktemp)"
    sed -e "s|/var/lib/docker-works|${STATE_DIR}|g" \
        -e "s|/etc/docker-works|${CONFIG_DIR}|g" \
        "${CONFIG_DIR}/config.yaml" > "$CFG_TMP" && mv "$CFG_TMP" "${CONFIG_DIR}/config.yaml"
    if [ "$RUNTIME" = "podman" ]; then
      CFG_TMP="$(mktemp)"
      sed -e 's|runtime: "docker"|runtime: "podman"|g' \
          -e 's|compose_command: "docker compose"|compose_command: "podman compose"|g' \
          "${CONFIG_DIR}/config.yaml" > "$CFG_TMP" && mv "$CFG_TMP" "${CONFIG_DIR}/config.yaml"
    fi
  fi
  chmod 0600 "${CONFIG_DIR}/config.yaml" 2>/dev/null || true
fi

# 4. Installing systemd unit
echo "4. Installing systemd unit..."
if [ "$ROOTLESS" = "1" ]; then
  if [ "$RUNTIME" = "podman" ]; then
    UNIT_FILE="docker-works-podman-user.service"
  else
    UNIT_FILE="docker-works-user.service"
  fi
else
  if [ "$RUNTIME" = "podman" ]; then
    UNIT_FILE="docker-works-podman.service"
  else
    UNIT_FILE="docker-works.service"
  fi
fi

SERVICE_SRC=""
for p in "./packaging/systemd/${UNIT_FILE}" "${SCRIPT_DIR}/../packaging/systemd/${UNIT_FILE}" "${SCRIPT_DIR}/${UNIT_FILE}" "${TMP_DIR:-}/packaging/systemd/${UNIT_FILE}"; do
  if [ -f "$p" ]; then
    SERVICE_SRC="$p"
    break
  fi
done

if command -v systemctl >/dev/null 2>&1; then
  mkdir -p "${SYSTEMD_DIR}"
  if [ -n "$SERVICE_SRC" ]; then
    cp "$SERVICE_SRC" "${SYSTEMD_DIR}/docker-works.service"
  elif command -v curl >/dev/null 2>&1; then
    echo "   Fetching systemd service definition..."
    curl -fsSL "https://raw.githubusercontent.com/${GITHUB_REPO}/main/packaging/systemd/${UNIT_FILE}" -o "${SYSTEMD_DIR}/docker-works.service"
  fi
  if [ "$ROOTLESS" = "1" ] && [ -f "${SYSTEMD_DIR}/docker-works.service" ]; then
    UNIT_TMP="$(mktemp)"
    sed -e "s|ExecStart=.*docker-works |ExecStart=${BIN_DIR}/docker-works |g" \
        "${SYSTEMD_DIR}/docker-works.service" > "$UNIT_TMP" && mv "$UNIT_TMP" "${SYSTEMD_DIR}/docker-works.service"
    systemctl --user daemon-reload
  else
    systemctl daemon-reload
  fi
  echo "   Installed ${SYSTEMD_DIR}/docker-works.service (from ${UNIT_FILE})"
else
  echo "   Notice: systemctl not found; skipping systemd unit installation."
fi

echo "=== Installation Complete! ==="
echo "Version:             $("${BIN_DIR}/docker-works" version 2>/dev/null || echo "v${VERSION}")"
echo "Binary:              ${BIN_DIR}/docker-works"
echo "Configuration:       ${CONFIG_DIR}/config.yaml"
if [ "$ROOTLESS" = "1" ]; then
  echo "Enable & start:      systemctl --user enable --now docker-works"
  echo "Persist on logout:   sudo loginctl enable-linger ${USER}"
  echo "Check status & logs: systemctl --user status docker-works"
  echo "                     journalctl --user -u docker-works -f"
  if [[ ":${PATH}:" != *":${BIN_DIR}:"* ]]; then
    echo "Note: Add ${BIN_DIR} to your PATH (e.g. export PATH=\"${BIN_DIR}:\$PATH\")"
  fi
else
  echo "Enable & start:      systemctl enable --now docker-works"
  echo "Check status & logs: systemctl status docker-works"
  echo "                     journalctl -u docker-works -f"
fi


#!/usr/bin/env bash
set -euo pipefail

# HostLens Hub updater:
# Downloads amd64 + arm64 binaries & signed metadata from GitHub Releases,
# verifies SHA256, updates dist-bins/ and bin/hostlens atomically,
# and restarts the hostlens systemd service.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

REPO="${HOSTLENS_REPO:-alexmaze/hostlens}"
VERSION_TAG=""
PROXY_URL="${HOSTLENS_PROXY_URL:-}"
GITHUB_TOKEN="${HOSTLENS_GITHUB_TOKEN:-${GITHUB_TOKEN:-}}"
BIN_PATH="${REPO_ROOT}/bin/hostlens"
DIST_DIR="${REPO_ROOT}/dist-bins"
SERVICE_NAME="hostlens"
NO_RESTART=0

usage() {
  cat <<'EOF'
Usage: ./scripts/update-hub.sh [options]

Options:
  --version vX.Y.Z   Install a specific release tag (default: latest)
  --repo owner/name  GitHub repository (default: alexmaze/hostlens)
  --proxy URL        Optional download proxy prefix for GitHub release assets
  --bin-path PATH    Target Hub binary path (default: <repo>/bin/hostlens)
  --dist-dir DIR     Target cross-arch binaries dir (default: <repo>/dist-bins)
  --service NAME     systemd service name to restart (default: hostlens)
  --no-restart       Do not restart systemd service after updating binary
  -h, --help         Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) VERSION_TAG="$2"; shift 2 ;;
    --repo) REPO="$2"; shift 2 ;;
    --proxy) PROXY_URL="$2"; shift 2 ;;
    --bin-path) BIN_PATH="$2"; shift 2 ;;
    --dist-dir) DIST_DIR="$2"; shift 2 ;;
    --service) SERVICE_NAME="$2"; shift 2 ;;
    --no-restart) NO_RESTART=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage; exit 1 ;;
  esac
done

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) GOARCH="amd64" ;;
  aarch64|arm64) GOARCH="arm64" ;;
  *) echo "Error: unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

SELF_ASSET="hostlens-linux-${GOARCH}"

CURL_AUTH_ARGS=()
if [[ -n "$GITHUB_TOKEN" ]]; then
  CURL_AUTH_ARGS=(-H "Authorization: Bearer ${GITHUB_TOKEN}")
fi

if [[ -z "$VERSION_TAG" ]]; then
  echo "==> Checking latest release for ${REPO}..."
  API_URL="https://api.github.com/repos/${REPO}/releases/latest"
  RELEASE_JSON="$(curl --proto "=https" --proto-redir "=https" -fsSL -H "Accept: application/vnd.github+json" -H "User-Agent: HostLens-Updater" "${CURL_AUTH_ARGS[@]}" "$API_URL")"
  VERSION_TAG="$(printf '%s' "$RELEASE_JSON" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  if [[ -z "$VERSION_TAG" ]]; then
    echo "Error: failed to determine latest tag_name from GitHub API." >&2
    exit 1
  fi
fi

[[ "$VERSION_TAG" == v* ]] || VERSION_TAG="v${VERSION_TAG}"
echo "==> Target release: ${VERSION_TAG} (host arch: linux/${GOARCH})"

if [[ -x "$BIN_PATH" ]]; then
  echo "    Current binary: $("$BIN_PATH" -version 2>/dev/null || echo unknown)"
fi

BASE_DL="https://github.com/${REPO}/releases/download/${VERSION_TAG}"
if [[ -n "$PROXY_URL" ]]; then
  BASE_DL="${PROXY_URL%/}/${BASE_DL}"
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/hostlens-update.XXXXXX")"
cleanup() { rm -rf "$TMP_DIR"; }
trap cleanup EXIT

download_asset() {
  local name="$1"
  local url="${BASE_DL}/${name}"
  echo "==> Downloading ${name}..."
  if [[ -n "$PROXY_URL" ]]; then
    curl --proto "=https" --proto-redir "=https" -fL --progress-bar -o "${TMP_DIR}/${name}" "$url"
  else
    curl --proto "=https" --proto-redir "=https" -fL --progress-bar "${CURL_AUTH_ARGS[@]}" -o "${TMP_DIR}/${name}" "$url"
  fi
}

download_asset "manifest.json"
download_asset "manifest.sig"
download_asset "hostlens-linux-amd64"
download_asset "hostlens-linux-arm64"

echo "==> Verifying signed release and rollback floor..."
current=$("$BIN_PATH" -version | awk '{print $2}')
[[ $current == v* ]] || exit 1
/usr/local/sbin/hostlens-verify "$TMP_DIR" "$VERSION_TAG" "$current"

chmod 0755 "${TMP_DIR}/hostlens-linux-amd64" "${TMP_DIR}/hostlens-linux-arm64"

echo "==> Running smoke test on ${SELF_ASSET}..."
NEW_VER_OUT="$("${TMP_DIR}/${SELF_ASSET}" -version)"
echo "    Smoke test OK: ${NEW_VER_OUT}"

mkdir -p "$DIST_DIR" "$(dirname "$BIN_PATH")"

echo "==> Updating ${DIST_DIR}/..."
install -m 0755 "${TMP_DIR}/hostlens-linux-amd64" "${DIST_DIR}/hostlens-linux-amd64.new"
mv -f "${DIST_DIR}/hostlens-linux-amd64.new" "${DIST_DIR}/hostlens-linux-amd64"
install -m 0755 "${TMP_DIR}/hostlens-linux-arm64" "${DIST_DIR}/hostlens-linux-arm64.new"
mv -f "${DIST_DIR}/hostlens-linux-arm64.new" "${DIST_DIR}/hostlens-linux-arm64"
for metadata in manifest.json manifest.sig; do
  install -m 0644 "$TMP_DIR/$metadata" "$DIST_DIR/$metadata.new"
  mv -f "$DIST_DIR/$metadata.new" "$DIST_DIR/$metadata"
done

echo "==> Atomically replacing ${BIN_PATH}..."
if [[ -f "$BIN_PATH" ]]; then
  cp -f "$BIN_PATH" "${BIN_PATH}.bak"
fi
install -m 0755 "${TMP_DIR}/${SELF_ASSET}" "${BIN_PATH}.new"
mv -f "${BIN_PATH}.new" "$BIN_PATH"

if [[ "$NO_RESTART" -eq 0 ]] && command -v systemctl >/dev/null 2>&1; then
  if systemctl list-unit-files "${SERVICE_NAME}.service" >/dev/null 2>&1; then
    echo "==> Restarting systemd service ${SERVICE_NAME}.service..."
    if systemctl restart "${SERVICE_NAME}.service" && sleep 4 && systemctl is-active --quiet "${SERVICE_NAME}.service"; then
      echo "==> ${SERVICE_NAME}.service is active."
    else
      echo "Error: ${SERVICE_NAME}.service failed to start!" >&2
      install -m 0755 "$BIN_PATH.bak" "$BIN_PATH.restore"
      mv -f "$BIN_PATH.restore" "$BIN_PATH"
      systemctl restart "${SERVICE_NAME}.service"
      exit 1
    fi
  fi
fi

echo "==> HostLens Hub updated successfully: $("${BIN_PATH}" -version)"

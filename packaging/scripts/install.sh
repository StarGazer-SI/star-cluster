#!/usr/bin/env sh
# Project Rem — Star Cluster Installer (Linux & macOS)
# Usage: curl -fsSL https://get.projectrem.dev/install.sh | sh
set -eu

REPO="${REM_RELEASE_REPO:-StarGazer-SI/star-cluster}"
VERSION="${REM_VERSION:-latest}"
INSTALL_DIR="${REM_BIN_DIR:-/usr/local/bin}"

say() { printf '[rem-install] %s\n' "$*"; }
err() { printf '[rem-install] ERROR: %s\n' "$*" >&2; exit 1; }

need_cmd() {
    command -v "$1" >/dev/null 2>&1 || err "Required command '$1' is not installed."
}

detect_os() {
    case "$(uname -s)" in
        Linux)  echo "linux" ;;
        Darwin) echo "darwin" ;;
        *)      err "Unsupported OS: $(uname -s)" ;;
    esac
}

detect_arch() {
    case "$(uname -m)" in
        x86_64|amd64)   echo "amd64" ;;
        arm64|aarch64)  echo "arm64" ;;
        *)              err "Unsupported CPU architecture: $(uname -m)" ;;
    esac
}

verify_checksum() {
    archive="$1"
    checksums="$2"
    base="$(basename "$archive")"
    expected="$(grep "  ${base}\$" "$checksums" | awk '{print $1}')"
    [ -n "$expected" ] || err "Checksum entry not found for ${base}"
    if command -v sha256sum >/dev/null 2>&1; then
        actual="$(sha256sum "$archive" | awk '{print $1}')"
    elif command -v shasum >/dev/null 2>&1; then
        actual="$(shasum -a 256 "$archive" | awk '{print $1}')"
    else
        err "Neither sha256sum nor shasum found to verify download integrity."
    fi
    [ "$expected" = "$actual" ] || err "Checksum mismatch for ${base} (expected ${expected}, got ${actual})"
}

check_docker() {
    if ! command -v docker >/dev/null 2>&1; then
        say "Docker is not installed yet."
        say "Install Docker Engine (https://docs.docker.com/engine/install/) or Docker Desktop, then re-run 'remctl init'."
        return 1
    fi
    if ! docker compose version >/dev/null 2>&1; then
        say "Docker Compose v2 plugin is missing. Please install docker-compose-plugin."
        return 1
    fi
    return 0
}

main() {
    need_cmd curl
    need_cmd tar

    OS="$(detect_os)"
    ARCH="$(detect_arch)"
    say "Detected platform: ${OS}/${ARCH}"

    if [ "$VERSION" = "latest" ]; then
        BASE_URL="https://github.com/${REPO}/releases/latest/download"
    else
        BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
    fi

    TMPDIR="$(mktemp -d)"
    trap 'rm -rf "$TMPDIR"' EXIT

    ARCHIVE="remctl_${OS}_${ARCH}.tar.gz"
    say "Downloading ${ARCHIVE} and SHA256SUMS..."
    curl -fsSL "${BASE_URL}/${ARCHIVE}" -o "${TMPDIR}/${ARCHIVE}"
    curl -fsSL "${BASE_URL}/checksums.txt" -o "${TMPDIR}/checksums.txt"

    say "Verifying SHA-256 checksum..."
    verify_checksum "${TMPDIR}/${ARCHIVE}" "${TMPDIR}/checksums.txt"

    tar -xzf "${TMPDIR}/${ARCHIVE}" -C "${TMPDIR}"

    if [ -w "$INSTALL_DIR" ]; then
        mv "${TMPDIR}/remctl" "${INSTALL_DIR}/remctl"
        chmod +x "${INSTALL_DIR}/remctl"
    else
        say "Installing remctl to ${INSTALL_DIR} (requires sudo)..."
        sudo mv "${TMPDIR}/remctl" "${INSTALL_DIR}/remctl"
        sudo chmod +x "${INSTALL_DIR}/remctl"
    fi

    say "Installed: $(${INSTALL_DIR}/remctl version 2>/dev/null || echo 'remctl')"

    if check_docker; then
        if [ -n "${DISPLAY:-}" ] || [ "$OS" = "darwin" ]; then
            say "Launching Project Rem local Setup Wizard..."
            exec "${INSTALL_DIR}/remctl" init --web
        else
            say "Headless server detected. Run 'remctl init' for TUI setup or 'remctl init --web' via SSH tunnel."
        fi
    fi
}

main "$@"

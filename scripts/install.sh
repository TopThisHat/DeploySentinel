#!/usr/bin/env sh
# DeploySentinel installer
# Downloads the latest release binary for the current platform from GitHub.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/deploysentinel/deploysentinel/main/scripts/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/deploysentinel/deploysentinel/main/scripts/install.sh | VERSION=v0.2.0 sh
#   curl -fsSL https://raw.githubusercontent.com/deploysentinel/deploysentinel/main/scripts/install.sh | INSTALL_DIR=$HOME/.local/bin sh

set -eu

OWNER="${OWNER:-deploysentinel}"
REPO="${REPO:-deploysentinel}"
BINARY="deploysentinel"
VERSION="${VERSION:-latest}"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"

info()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn()  { printf '\033[1;33mwarn:\033[0m %s\n' "$*" >&2; }
fatal() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || fatal "required command not found: $1"
}

need_cmd uname
need_cmd tar
need_cmd mkdir

DOWNLOADER=""
if command -v curl >/dev/null 2>&1; then
  DOWNLOADER="curl"
elif command -v wget >/dev/null 2>&1; then
  DOWNLOADER="wget"
else
  fatal "curl or wget is required"
fi

download() {
  _url="$1"
  _out="$2"
  case "$DOWNLOADER" in
    curl) curl -fsSL --retry 3 -o "$_out" "$_url" ;;
    wget) wget -q --tries=3 -O "$_out" "$_url" ;;
  esac
}

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH_RAW="$(uname -m)"
case "$OS" in
  linux|darwin) ;;
  *) fatal "unsupported OS: $OS" ;;
esac

case "$ARCH_RAW" in
  x86_64|amd64) ARCH="x86_64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) fatal "unsupported arch: $ARCH_RAW" ;;
esac

if [ "$VERSION" = "latest" ]; then
  info "Resolving latest release..."
  case "$DOWNLOADER" in
    curl) VERSION="$(curl -fsSL "https://api.github.com/repos/${OWNER}/${REPO}/releases/latest" | grep -o '"tag_name":[[:space:]]*"[^"]*"' | head -n1 | sed 's/.*"\([^"]*\)"$/\1/')" ;;
    wget) VERSION="$(wget -qO- "https://api.github.com/repos/${OWNER}/${REPO}/releases/latest" | grep -o '"tag_name":[[:space:]]*"[^"]*"' | head -n1 | sed 's/.*"\([^"]*\)"$/\1/')" ;;
  esac
fi
[ -n "$VERSION" ] || fatal "could not determine release version"
VERSION_NUM="${VERSION#v}"

ARCHIVE="${BINARY}_${VERSION_NUM}_${OS}_${ARCH}.tar.gz"
URL="https://github.com/${OWNER}/${REPO}/releases/download/${VERSION}/${ARCHIVE}"
CHECKSUMS_URL="https://github.com/${OWNER}/${REPO}/releases/download/${VERSION}/checksums.txt"

TMPDIR="$(mktemp -d 2>/dev/null || mktemp -d -t deploysentinel-install)"
trap 'rm -rf "$TMPDIR"' EXIT

info "Downloading ${ARCHIVE} (${VERSION})..."
download "$URL" "${TMPDIR}/${ARCHIVE}"

info "Downloading checksums..."
if download "$CHECKSUMS_URL" "${TMPDIR}/checksums.txt"; then
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$TMPDIR" && grep " ${ARCHIVE}$" checksums.txt | sha256sum -c -) \
      || fatal "checksum verification failed"
  elif command -v shasum >/dev/null 2>&1; then
    (cd "$TMPDIR" && grep " ${ARCHIVE}$" checksums.txt | shasum -a 256 -c -) \
      || fatal "checksum verification failed"
  else
    warn "no sha256sum/shasum available, skipping checksum verification"
  fi
else
  warn "checksums unavailable, skipping verification"
fi

info "Extracting..."
tar -xzf "${TMPDIR}/${ARCHIVE}" -C "$TMPDIR"

if [ ! -w "$INSTALL_DIR" ]; then
  if command -v sudo >/dev/null 2>&1; then
    info "Installing to ${INSTALL_DIR} (sudo)..."
    sudo mkdir -p "$INSTALL_DIR"
    sudo install -m 0755 "${TMPDIR}/${BINARY}" "${INSTALL_DIR}/${BINARY}"
  else
    fatal "${INSTALL_DIR} is not writable and sudo is unavailable; set INSTALL_DIR"
  fi
else
  mkdir -p "$INSTALL_DIR"
  install -m 0755 "${TMPDIR}/${BINARY}" "${INSTALL_DIR}/${BINARY}"
fi

info "Installed ${BINARY} ${VERSION} to ${INSTALL_DIR}/${BINARY}"
"${INSTALL_DIR}/${BINARY}" version || true

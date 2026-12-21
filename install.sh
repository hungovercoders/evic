#!/bin/sh
# Install the latest evic release binary from GitHub.
#   curl -fsSL https://raw.githubusercontent.com/hungovercoders/evic/main/install.sh | sh
# Options: EVIC_VERSION=v1.2.3 to pin, EVIC_INSTALL_DIR to choose the directory
# (default /usr/local/bin when writable, else ~/.local/bin), EVIC_DOWNLOAD_BASE
# for a mirror of the releases laid out as <base>/<tag>/<file>.
set -eu

REPO="hungovercoders/evic"
VERSION="${EVIC_VERSION:-}"
INSTALL_DIR="${EVIC_INSTALL_DIR:-}"
BASE="${EVIC_DOWNLOAD_BASE:-https://github.com/$REPO/releases/download}"
BASE="${BASE%/}"
# From GitHub, nothing is fetched over anything but HTTPS, redirects
# included. A mirror is whatever its owner made it.
secure="--proto =https --tlsv1.2"
[ -z "${EVIC_DOWNLOAD_BASE:-}" ] || secure=""

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) echo "unsupported architecture: $arch" >&2; exit 1 ;;
esac
case "$os" in
  linux|darwin) ;;
  *) echo "unsupported OS: $os (on Windows, run install.ps1 in PowerShell: irm https://raw.githubusercontent.com/hungovercoders/evic/main/install.ps1 | iex)" >&2; exit 1 ;;
esac

if [ -z "$VERSION" ]; then
  # shellcheck disable=SC2086 # $secure is flags, to be split
  VERSION=$(curl -fsSL $secure "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p')
  [ -n "$VERSION" ] || { echo "could not determine latest version" >&2; exit 1; }
fi
# EVIC_VERSION may be given with or without the v the tags carry.
number=${VERSION#v}
VERSION="v$number"

if [ -z "$INSTALL_DIR" ]; then
  if [ -w /usr/local/bin ]; then INSTALL_DIR=/usr/local/bin; else INSTALL_DIR="$HOME/.local/bin"; fi
fi
mkdir -p "$INSTALL_DIR"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
url="$BASE/$VERSION/evic_${number}_${os}_${arch}.tar.gz"
archive="$tmp/evic_${number}_${os}_${arch}.tar.gz"
checksums="$tmp/checksums.txt"
archive_name=$(basename "$archive")
echo "downloading $url"
# shellcheck disable=SC2086
curl -fsSL $secure "$url" -o "$archive"
# shellcheck disable=SC2086
curl -fsSL $secure "$BASE/$VERSION/checksums.txt" -o "$checksums"
# The checksums say the archive is the one that was published; the
# signature says who published it. With cosign to hand, check that the
# release workflow signed them (the site's verifying page has the same
# command). A mirror's files are not GitHub's, so there it is left out.
if [ -z "${EVIC_DOWNLOAD_BASE:-}" ] && command -v cosign >/dev/null 2>&1; then
  # shellcheck disable=SC2086
  curl -fsSL $secure "$BASE/$VERSION/checksums.txt.sigstore.json" -o "$checksums.sigstore.json"
  cosign verify-blob "$checksums" --bundle "$checksums.sigstore.json" \
    --certificate-identity-regexp "^https://github\.com/$REPO/\.github/workflows/release\.yml@refs/tags/" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null 2>&1 ||
    { echo "cosign could not verify the signature of checksums.txt; not installing" >&2; exit 1; }
  echo "verified the signature of checksums.txt"
fi
expected=$(awk -v file="$archive_name" '$2 == file { print $1 }' "$checksums")
[ -n "$expected" ] || { echo "checksum not found for $archive_name" >&2; exit 1; }
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$archive" | awk '{print $1}')
else
  actual=$(shasum -a 256 "$archive" | awk '{print $1}')
fi
[ "$actual" = "$expected" ] || { echo "checksum mismatch for $archive_name" >&2; exit 1; }
tar -xzf "$archive" -C "$tmp"
install -m 0755 "$tmp/evic" "$INSTALL_DIR/evic"
echo "installed evic $VERSION to $INSTALL_DIR/evic"
case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *) echo "add $INSTALL_DIR to your PATH" ;;
esac

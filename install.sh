#!/usr/bin/env bash
set -euo pipefail

VERSION_URL="https://raw.githubusercontent.com/al2m/v2-cli/main/version.json"
INSTALL_DIR="${HOME}/.local/bin"
TARGET="${INSTALL_DIR}/v2c"

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) KEY="linux_amd64" ;;
  *)
    echo "Unsupported architecture: $ARCH (only x86_64/amd64 prebuilt binary is available)" >&2
    exit 1
    ;;
esac

echo "Fetching latest release info..."
META="$(curl -fsSL "$VERSION_URL")"

read -r VERSION URL SHA256 < <(python3 -c '
import json, sys
d = json.loads(sys.stdin.read())
asset = d.get(sys.argv[1]) or {}
print(d.get("version", ""), asset.get("url", ""), asset.get("sha256", ""))
' "$KEY" <<< "$META")

if [[ -z "$URL" || -z "$SHA256" ]]; then
  echo "Failed to resolve download URL or sha256 for ${KEY}" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR"
TMP="$(mktemp "${INSTALL_DIR}/.v2c.XXXXXX")"
trap 'rm -f "$TMP"' EXIT

echo "Downloading v2c v${VERSION} (${KEY})..."
curl -fsSL "$URL" -o "$TMP"

ACTUAL_SHA="$(sha256sum "$TMP" | awk '{print $1}')"
if [[ "${ACTUAL_SHA,,}" != "${SHA256,,}" ]]; then
  echo "SHA-256 mismatch! Expected: $SHA256, got: $ACTUAL_SHA" >&2
  exit 1
fi

chmod 755 "$TMP"
mv -f "$TMP" "$TARGET"

echo "Installed v2c v${VERSION} -> ${TARGET}"
case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *) echo "Note: add '${INSTALL_DIR}' to your PATH to run 'v2c' directly." ;;
esac

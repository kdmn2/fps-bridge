#!/usr/bin/env bash
# Builds fps-bridge for SteamOS/Linux x86-64 inside an recent Debian (trixie) container, so the
# binary runs on the Deck regardless of how new this machine's libc is.
# The window supports both X11 (the Deck's Game Mode) and native Wayland (Wayland desktops): an
# X11-only build crashes in eglInitialize under XWayland on some systems (seen on CachyOS, Intel).
# Usage: [VERSION=v1.2.3] scripts/build-linux.sh [package]   (default ./cmd/fps-bridge) -> dist/<name>
# VERSION is stamped into the binary for the self-updater; unset builds are "dev" and never check for updates.
# scripts/check.sh runs first (formatting, vet, tests, device scenarios); SKIP_CHECKS=1 skips it.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ "${SKIP_CHECKS:-}" != 1 ]]; then
  scripts/check.sh
fi
pkg="${1:-./cmd/fps-bridge}"
version="${VERSION:-dev}"
out="dist/$(basename "$pkg")"
mkdir -p dist
docker run --rm -v "$PWD":/src -w /src \
  -v fps-bridge-gocache:/root/.cache/go-build -v fps-bridge-gomod:/go/pkg/mod \
  -e CGO_ENABLED=1 -e SKIP_CHECKS golang:1.26-trixie bash -euc '
    if ! dpkg -s libx11-dev libwayland-dev >/dev/null 2>&1; then
      apt-get update -qq
      apt-get install -y -qq --no-install-recommends pkg-config libx11-dev libxcursor-dev libxkbcommon-dev \
        libxkbcommon-x11-dev libegl1-mesa-dev libgles2-mesa-dev libvulkan-dev libx11-xcb-dev libxfixes-dev libxrandr-dev libxi-dev \
        libwayland-dev wayland-protocols >/dev/null
    fi
    # The window compiles only here, so its tests run here: random presses on every page among them.
    if [ "${SKIP_CHECKS:-}" != 1 ]; then
      go test -buildvcs=false -count=1 ./internal/gui ./internal/gamepad ./cmd/fps-bridge
    fi
    go build -buildvcs=false -trimpath -ldflags="-s -w -X fps-bridge/internal/update.Version='"$version"'" -o '"$out"' '"$pkg"'
    chown '"$(id -u):$(id -g)"' '"$out"'
  '
echo "built $out"; ldd "$out" 2>/dev/null | awk '{print "  needs", $1}' | sort -u || true

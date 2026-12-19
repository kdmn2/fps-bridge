#!/usr/bin/env bash
# Checks run before every build (scripts/build-linux.sh runs this first; SKIP_CHECKS=1 skips it).
#   1. gofmt: no unformatted files
#   2. go vet on everything this machine can compile, and the window (internal/gui, cmd/...)
#      cross-checked for Windows, which needs no X11/Wayland libraries
#   3. every test, then the packages with goroutines again under the race detector
#   4. the device scenarios (internal/scenario): whole setups against a fake server -- a fresh
#      device getting free base games, a device with its own installs, a found Steam install, an
#      old server -- each synced like the window does, read back from disk and checked playable
# Usage: scripts/check.sh
set -euo pipefail
cd "$(dirname "$0")/.."

step() { printf '\n== %s\n' "$*"; }
# The window needs X11/Wayland development libraries this machine may not have; it is compiled in
# Docker by build-linux.sh and vetted here for Windows instead.
pkgs=$(go list ./... | grep -vE '/internal/gui$|/cmd/')

step "gofmt"
bad=$(gofmt -l cmd internal)
if [[ -n "$bad" ]]; then
  echo "not formatted (run gofmt -w):"; echo "$bad"; exit 1
fi

step "go vet"
go vet $pkgs
GOOS=windows CGO_ENABLED=0 go vet ./internal/gui ./cmd/...

step "tests"
go test -count=1 $pkgs

step "race detector"
go test -race -count=1 ./internal/syncer ./internal/ctl ./internal/savesync ./internal/bmm ./internal/scenario

step "device scenarios"
go test -count=1 -v ./internal/scenario | grep -E '^(=== RUN|--- |ok|FAIL|PASS)' | grep -v '^=== RUN'

printf '\nall checks passed\n'

#!/usr/bin/env bash
# Builds and publishes a GitHub release that installed copies offer to update to: the plain binary
# (fps-bridge-linux-amd64) and the same build as an AppImage (fps-bridge-x86_64.AppImage).
# Usage: scripts/release.sh v1.2.3
set -euo pipefail
cd "$(dirname "$0")/.."
tag="${1:?usage: scripts/release.sh vX.Y.Z}"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "version must look like v1.2.3" >&2; exit 2; }
[[ -z "$(git status --porcelain)" ]] || { echo "commit your changes first" >&2; exit 1; }
VERSION="$tag" scripts/build-linux.sh ./cmd/fps-bridge   # runs scripts/check.sh first
cp dist/fps-bridge dist/fps-bridge-linux-amd64
scripts/build-appimage.sh   # dist/fps-bridge-x86_64.AppImage, the same build wrapped for double-click use
git tag "$tag"
git push origin "$tag"
# Copies under the names used before the rename (doom-bridge), so copies installed before it can
# still find their update. Drop them once every device runs fps-bridge.
cp dist/fps-bridge-linux-amd64 dist/doom-bridge-linux-amd64
cp dist/fps-bridge-x86_64.AppImage dist/doom-bridge-x86_64.AppImage
# latest.json tells installed copies what is newest, without GitHub's API and its hourly limit.
python3 - "$tag" fps-bridge-linux-amd64 fps-bridge-x86_64.AppImage > dist/latest.json <<'PY'
import hashlib, json, os, sys
tag = sys.argv[1]
assets = []
for name in sys.argv[2:]:
    path = "dist/" + name
    with open(path, "rb") as f:
        digest = hashlib.sha256(f.read()).hexdigest()
    assets.append({"name": name, "size": os.path.getsize(path), "digest": "sha256:" + digest,
                   "browser_download_url": f"https://github.com/kdmn2/fps-bridge/releases/download/{tag}/{name}"})
print(json.dumps({"tag_name": tag, "assets": assets}, indent=1))
PY
gh release create "$tag" dist/latest.json dist/fps-bridge-linux-amd64 dist/fps-bridge-x86_64.AppImage \
  dist/doom-bridge-linux-amd64 dist/doom-bridge-x86_64.AppImage --title "$tag" --generate-notes

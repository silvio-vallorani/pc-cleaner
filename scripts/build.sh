#!/usr/bin/env bash
# Builds the single Windows .exe, from WSL or any Linux.
#   scripts/build.sh            build/bin/pc-cleaner-dev.exe, development data folder
#   scripts/build.sh --release  build/bin/pc-cleaner.exe, real data folder
set -euo pipefail
cd "$(dirname "$0")/.."

name=pc-cleaner-dev
case "${1:-}" in
  '') ;;
  --release) name=pc-cleaner ;;
  *) echo "Uso: scripts/build.sh [--release]" >&2; exit 2 ;;
esac

# The CLI has the same version as the library and is not installed.
version=$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2)

# -s, -skipbindings: no npm, and generating bindings would need GTK on Linux.
# wv2runtime.error: without WebView2 show an error, never download an installer.
go run "github.com/wailsapp/wails/v2/cmd/wails@$version" build \
  -platform windows/amd64 -s -skipbindings -m -nosyncgomod -trimpath \
  -tags wv2runtime.error \
  -ldflags "-X pc-cleaner/internal/datadir.name=$name" \
  -o "$name.exe"

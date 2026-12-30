#!/usr/bin/env bash
# Builds both programs for this machine into dist/bin/<os>-<arch>/. The window is cgo, so each system
# builds its own; packaging/package.sh then makes the packages (macOS: gui/macos/build.sh does both).
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
version=$("$root/packaging/version.sh")
os=$(go env GOOS) arch=$(go env GOARCH) ext="" flags="-s -w"
out="$root/dist/bin/$os-$arch"
mkdir -p "$out"
cd "$root/gui"
if [ "$os" = windows ]; then
	ext=.exe flags="$flags -H=windowsgui"
	# The icon and the version Windows shows for the file.
	go run github.com/tc-hib/go-winres@v0.3.3 simply --arch "$arch" --out rsrc --manifest gui \
		--icon icon.png --product-name "Encedo Bridge" --file-description "Encedo Bridge" \
		--product-version "$version" --file-version "$version" --copyright "Copyright (c) 2026 Krzysztof Rutecki" \
		--original-filename encedo-bridge-gui.exe
fi
go build -trimpath -ldflags "$flags" -o "$out/encedo-bridge-gui$ext" .
cd "$root"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$out/encedo-bridge$ext" .
"$out/encedo-bridge$ext" version

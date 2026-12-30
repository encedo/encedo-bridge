#!/usr/bin/env bash
# Writes THIRD_PARTY_LICENSES.txt: the licence of everything the two programs are linked from, on all
# the systems they are built for. Run it after a change of dependencies; every package carries the file.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
goroot=$(go env GOROOT)
golicence=$goroot/LICENSE
[ -f "$golicence" ] || golicence=$goroot/../LICENSE # Homebrew
modules() { # path, version and directory of each module linked into the program in the current directory
	for os in linux darwin windows; do
		for arch in amd64 arm64; do
			GOOS=$os GOARCH=$arch CGO_ENABLED=1 go list -deps -f '{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}' .
		done
	done
}
{
	echo "Encedo Bridge is made with the software below. Each part is under its own licence, given here in full."
	echo
	echo "================================================================================"
	echo "The Go standard library and runtime"
	echo "https://go.dev"
	echo
	cat "$golicence"
	{ (cd "$root" && modules); (cd "$root/gui" && modules); } | sort -u | while IFS='|' read -r path version dir; do
		case "$path" in "" | github.com/encedo/encedo-bridge*) continue ;; esac
		files=$(find "$dir" -type f \( -iname 'licen[sc]e*' -o -iname 'copying*' \) -not -path '*/testdata/*' -not -name '*.go' | LC_ALL=C sort)
		[ -n "$files" ] || { echo "$path has no licence file" >&2; exit 1; }
		while read -r f; do
			echo
			echo "================================================================================"
			echo "$path $version${f#"$dir"}" | sed 's|/\([^/ ]*\)$| (\1)|'
			echo
			# Its licence file does not name the holder; the source files do.
			if [ "$path" = golang.zx2c4.com/wireguard ]; then
				echo "Copyright (C) 2017-2025 WireGuard LLC. All Rights Reserved."
				echo
			fi
			tr -d '\r' < "$f"
		done <<< "$files"
	done
} > "$root/THIRD_PARTY_LICENSES.txt"
grep -A1 '^=====' "$root/THIRD_PARTY_LICENSES.txt" | grep -v '^[=-]'

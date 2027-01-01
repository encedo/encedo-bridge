#!/usr/bin/env bash
# Makes the packages from dist/bin/<os>-<arch>/ (packaging/build.sh) into dist/packages/:
#   linux      encedo-bridge-<version>-linux-<arch>.deb, .rpm
#   windows    encedo-bridge-<version>-windows-<arch>-setup.exe (needs makensis; MAKENSIS names one)
#   every one  encedo-bridge-cli-<version>-<os>-<arch>.tar.gz / .zip, the command line alone
# Runs on Linux or macOS for all of them, on Windows (Git Bash) for windows: ./packaging/package.sh linux-amd64 windows-arm64 ...
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
VERSION=$(packaging/version.sh)
export VERSION
out="$root/dist/packages"
mkdir -p "$out"
for target in "$@"; do
	os=${target%-*} ARCH=${target#*-} BIN="dist/bin/$target"
	export ARCH BIN
	name="encedo-bridge-$VERSION-$target"
	case "$os" in
	linux)
		chmod 755 "$BIN/encedo-bridge" "$BIN/encedo-bridge-gui"
		for kind in deb rpm; do
			go run github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.48.0 package -f packaging/linux/nfpm.yaml -p "$kind" -t "$out/$name.$kind"
		done ;;
	windows)
		bin="$root/$BIN" setup="$out/$name-setup.exe"
		if command -v cygpath >/dev/null; then bin=$(cygpath -w "$bin") setup=$(cygpath -w "$setup"); fi
		(cd packaging/windows && "${MAKENSIS:-makensis}" -V2 "-DVERSION=$VERSION" "-DARCH=$ARCH" "-DBIN=$bin" "-DOUT=$setup" installer.nsi) ;;
	darwin) ;; # the .dmg is gui/macos/build.sh's
	*) echo "unknown target $target" >&2; exit 1 ;;
	esac

	cli="encedo-bridge-cli-$VERSION-${target/darwin/macos}"
	work=$(mktemp -d)
	mkdir "$work/$cli"
	cp README.md LICENSE THIRD_PARTY_LICENSES.txt "$work/$cli/"
	if [ "$os" = windows ]; then
		cp "$BIN/encedo-bridge.exe" "$work/$cli/"
		rm -f "$out/$cli.zip"
		if command -v zip >/dev/null; then
			(cd "$work" && zip -qr "$out/$cli.zip" "$cli")
		else # Windows
			(cd "$work" && 7z a -tzip -bso0 "$out/$cli.zip" "$cli")
		fi
	else
		cp "$BIN/encedo-bridge" "$work/$cli/"
		chmod 755 "$work/$cli/encedo-bridge"
		case "$os" in # the service, turned on by hand
		linux) cp packaging/linux/encedo-bridge.service "$work/$cli/" ;;
		darwin) cp packaging/macos/com.encedo.bridge.cli.plist "$work/$cli/" ;;
		esac
		COPYFILE_DISABLE=1 tar -C "$work" -czf "$out/$cli.tar.gz" "$cli"
	fi
	rm -r "${work:?}/${cli:?}"
	rmdir "$work"
done
ls -l "$out"

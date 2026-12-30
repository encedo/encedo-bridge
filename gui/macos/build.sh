#!/usr/bin/env bash
# Builds "dist/Encedo Bridge.app" for Apple silicon and packs it into
# dist/packages/encedo-bridge-<version>-macos-arm64.dmg (Xcode command line tools, go). The app is signed
# ad hoc: a copy that was downloaded needs `xattr -dr com.apple.quarantine`.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
version=$("$root/packaging/version.sh")
app="${root:?}/dist/Encedo Bridge.app"

# The oldest macOS this Go runs on; without it the program asks for the macOS it was built on.
export GOARCH=arm64 CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=12.0
export CGO_CFLAGS="-O2 -g -mmacosx-version-min=12.0" CGO_LDFLAGS="-mmacosx-version-min=12.0"
"$root/packaging/build.sh"

work=$(mktemp -d)
trap 'rm -r "${work:?}"' EXIT
new="$work/dmg/Encedo Bridge.app"
mkdir -p "$new/Contents/MacOS" "$new/Contents/Resources" "$work/icon.iconset" "$root/dist/packages"
cp "$root/LICENSE" "$root/THIRD_PARTY_LICENSES.txt" "$new/Contents/Resources/"
cp "$root/dist/bin/darwin-arm64/encedo-bridge-gui" "$new/Contents/MacOS/"
sed -e "s/@VERSION@/$version/" "$here/Info.plist.in" > "$new/Contents/Info.plist"

# icon.icns from the 1024 px icon.
for s in 16 32 128 256 512; do
	sips -z $s $s "$root/gui/icon.png" --out "$work/icon.iconset/icon_${s}x${s}.png" >/dev/null
	sips -z $((s * 2)) $((s * 2)) "$root/gui/icon.png" --out "$work/icon.iconset/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$work/icon.iconset" -o "$new/Contents/Resources/icon.icns"
codesign --force --sign - "$new"

rm -rf "${root:?}/dist/Encedo Bridge.app"
ditto "$new" "$app"
echo "==> dist/Encedo Bridge.app"

# The usual disk image: the app beside a link to Applications.
ln -s /Applications "$work/dmg/Applications"
dmg="$root/dist/packages/encedo-bridge-$version-macos-arm64.dmg"
hdiutil create -quiet -ov -volname "Encedo Bridge" -srcfolder "$work/dmg" -format UDZO "$dmg"
echo "==> ${dmg#"$root"/}"

#!/bin/sh
# The usual disk image, the app beside a link to Applications: dmg.sh "<Encedo Bridge.app>" <out.dmg>
# For build.sh, and for the workflow again around the signed app.
set -eu
work=$(mktemp -d)
trap 'rm -r "${work:?}"' EXIT
ditto "$1" "$work/Encedo Bridge.app"
ln -s /Applications "$work/Applications"
hdiutil create -quiet -ov -volname "Encedo Bridge" -srcfolder "$work" -format UDZO "$2"

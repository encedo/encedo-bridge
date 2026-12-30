#!/bin/sh
# Prints the version (version/version.go): the one place it is written.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
v=$(sed -n 's/^const Number = "\(.*\)"$/\1/p' "$root/version/version.go")
[ -n "$v" ] || { echo "no version in version/version.go" >&2; exit 1; }
echo "$v"

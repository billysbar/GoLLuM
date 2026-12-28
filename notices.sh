#!/usr/bin/env bash
# Writes the licences of everything built into the binary, on any system it is
# released for: they require their notices to travel with it.
set -euo pipefail
cd "$(dirname "$0")"
out=${1:?usage: notices.sh <file>}
mkdir -p "$(dirname "$out")"
: >"$out"

add_notices() { # name, directory
	local files file
	files=$(find "$2" -maxdepth 1 -type f \( -iname '*licen[cs]e*' -o -iname 'copying*' \
		-o -iname 'copyright*' -o -iname 'notice*' -o -iname 'patents*' \) ! -name '*.go' | sort)
	if [ -z "$files" ]; then
		echo "notices: no licence found for $1" >&2
		return 1
	fi
	while IFS= read -r file; do
		printf '==== %s: %s ====\n\n' "$1" "$(basename "$file")"
		cat "$file"
		printf '\n\n'
	done <<<"$files" >>"$out"
}

add_notices "Go standard library" "$(go env GOROOT)"
modules=$(for os in darwin linux; do
	for arch in amd64 arm64; do
		CGO_ENABLED=0 GOOS=$os GOARCH=$arch go list -deps \
			-f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{"\t"}}{{.Dir}}{{end}}{{end}}' .
	done
done | sort -u)
while IFS=$'\t' read -r module dir; do
	[ -z "$module" ] || add_notices "$module" "$dir"
done <<<"$modules"

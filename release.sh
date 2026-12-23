#!/usr/bin/env bash
# Builds dist/gollum-macos-arm64.zip: a binary to share, without the source.
set -euo pipefail
cd "$(dirname "$0")"

export CGO_ENABLED=0 GOOS=darwin GOARCH=arm64

go vet ./...
go test ./...

name=gollum-macos-arm64
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
stage=$tmp/$name
mkdir "$stage"

# Leave out local paths, the commit hash and the symbol tables.
go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$stage/gollum" .
if grep -qF "$HOME" "$stage/gollum"; then
	echo "release: the binary contains $HOME" >&2
	exit 1
fi

# Dependencies' licences require their notices to travel with the binary.
notices=$stage/THIRD_PARTY_LICENSES.txt
add_notices() { # name, directory
	local files file
	files=$(find "$2" -maxdepth 1 -type f \( -iname '*licen[cs]e*' -o -iname 'copying*' \
		-o -iname 'copyright*' -o -iname 'notice*' -o -iname 'patents*' \) ! -name '*.go' | sort)
	if [ -z "$files" ]; then
		echo "release: no licence found for $1" >&2
		return 1
	fi
	while IFS= read -r file; do
		printf '==== %s: %s ====\n\n' "$1" "$(basename "$file")"
		cat "$file"
		printf '\n\n'
	done <<<"$files" >>"$notices"
}
add_notices "Go standard library" "$(go env GOROOT)"
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{"\t"}}{{.Dir}}{{end}}{{end}}' . |
	sort -u >"$tmp/modules"
while IFS=$'\t' read -r module dir; do
	[ -z "$module" ] || add_notices "$module" "$dir"
done <"$tmp/modules"

cp LICENSE INSTALL.txt "$stage/"
mkdir -p dist
rm -f "dist/$name.zip"
(cd "$tmp" && zip -qrX "$name.zip" "$name")
mv "$tmp/$name.zip" dist/
shasum -a 256 "dist/$name.zip"

#!/usr/bin/env bash
# Write the third-party notices of every release archive (ginsys/bronzeward#262 P3) to $1: the
# licence and notice files of each Go module the two binaries link on Linux and macOS, of the Go
# distribution itself, and of each npm package the web bundle includes (web/'s production
# dependencies; run npm ci in web/ first). A component with no licence file fails the build
# rather than ship without its notice. Generated at packaging time, never committed.
#
# notices.sh --binary <file>... prints instead the notices of each Go module that binaries built
# elsewhere link: the Caddy of the web container image (ginsys/bronzeward#1609).
set -euo pipefail

notice() { # <component> <directory>
	local files
	files=$(find "$2" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' -o -iname 'PATENTS*' -o -iname 'THIRD-PARTY*' \) | LC_ALL=C sort)
	if [ -z "$files" ]; then
		echo "notices: $1 has no licence file in $2" >&2
		return 1
	fi
	while IFS= read -r f; do
		printf '================================================================================\n%s: %s\n\n' "$1" "${f##*/}"
		cat "$f"
		printf '\n'
	done <<<"$files"
}

if [ "$1" = --binary ]; then
	info=$(go version -m "${@:2}")
	# A dependency's effective module is its replacement, where the line after it is one.
	modules=$(awk -F'\t' '$2 == "dep" { if (m) print m; m = $3 "@" $4 } $2 == "=>" { m = $3 "@" $4 } END { if (m) print m }' <<<"$info" | LC_ALL=C sort -u)
	[ -n "$modules" ] || { echo "notices: ${*:2} names no Go module" >&2; exit 1; }
	while read -r mod; do
		# Outside this module, so go.mod and go.sum stay as they are.
		# A failed download answers with Error and no Dir, or with nothing.
		dir=$(cd / && go mod download -json "$mod" | python3 -I -c 'import json, sys
got = json.loads(sys.stdin.read() or "{}")
if "Dir" not in got:
    sys.exit("notices: " + sys.argv[1] + ": " + got.get("Error", "no directory"))
print(got["Dir"])' "$mod")
		notice "$mod" "$dir"
	done <<<"$modules"
	exit 0
fi

out=$1
cd "$(git rev-parse --show-toplevel)"

modules=$(for os in linux darwin; do
	CGO_ENABLED=0 GOOS=$os go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/bronzewardctl ./cmd/bronzeward || exit 1
done | LC_ALL=C sort -u)
packages=$(cd web && npm ls --omit=dev --all --parseable | tail -n +2 | LC_ALL=C sort -u)

{
	printf 'Third-party notices for Bronzeward. Bronzeward itself is under the Apache License 2.0: see LICENSE.\n'
	printf 'Source code of the listed components is available: Go modules, those under the Mozilla Public License 2.0 among them, for the version shown from https://proxy.golang.org; Go from https://go.dev/dl; npm packages from the source repository that each one names at https://registry.npmjs.org.\n\n'
	notice "Go $(go env GOVERSION) (standard library and runtime)" "$(go env GOROOT)"
	while read -r mod dir; do
		notice "$mod" "$dir"
	done <<<"$modules"
	# The bundlers are development dependencies but put code of their own into the bundle: vite its
	# module-preload helper, rolldown its runtime (the CommonJS interop helpers, derived from rollup,
	# whose licence is in rolldown's THIRD-PARTY-LICENSE).
	while IFS= read -r dir; do
		notice "npm:$(cd "$dir" && node -p 'const p = require("./package.json"); p.name + "@" + p.version')" "$dir"
	done <<<"$packages"$'\n'"$PWD/web/node_modules/vite"$'\n'"$PWD/web/node_modules/rolldown"
} >"$out"

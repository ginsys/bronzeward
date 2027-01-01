#!/usr/bin/env bash
# Runs the tests that only a build with the tag fixtureinterrupt holds: those in the root module's
# test files whose build line is that tag. `go list` gives the files that such a build compiles, and
# the names come from them, never from a list by hand.
#
# Usage: tagged-tests.sh [<package directory>...]   (no argument: the whole root module)
# A directory, or a module, without such a test fails, so that a moved file or a renamed tag cannot
# leave a run that tests nothing.
set -euo pipefail

tag='//go:build fixtureinterrupt'
patterns=(./...)
[ $# -eq 0 ] || patterns=("${@/#/./}")

names=()
packages=()
for pattern in "${patterns[@]}"; do
	files=$(go list -tags fixtureinterrupt -f '{{range .TestGoFiles}}{{$.ImportPath}} {{$.Dir}}/{{.}}{{"\n"}}{{end}}{{range .XTestGoFiles}}{{$.ImportPath}} {{$.Dir}}/{{.}}{{"\n"}}{{end}}' "$pattern")
	before=${#names[@]}
	while read -r package file; do
		if [ -z "$package" ] || ! grep -qx "$tag" "$file"; then
			continue
		fi
		mapfile -t here < <(sed -n 's/^func \(Test[A-Za-z0-9_]*\)([A-Za-z0-9_]* \*testing\.T).*/\1/p' "$file")
		[ ${#here[@]} -gt 0 ] || continue
		names+=("${here[@]}")
		packages+=("$package")
	done <<<"$files"
	[ ${#names[@]} -gt "$before" ] || { echo "tagged-tests: $pattern has no test in a file with the build line '$tag'" >&2; exit 1; }
done
mapfile -t packages < <(printf '%s\n' "${packages[@]}" | sort -u)

pattern=$(IFS='|'; echo "${names[*]}")
echo "tagged-tests: ${#names[@]} tests in ${packages[*]}: ${names[*]}"
exec go test -count=1 -timeout 25m -tags fixtureinterrupt -run "^($pattern)\$" "${packages[@]}"

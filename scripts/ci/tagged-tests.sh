#!/usr/bin/env bash
# Runs the tests that only a build with the tag fixtureinterrupt holds: those in the root module's
# test files whose build line is that tag. The names come from the files, never from a list.
#
# Usage: tagged-tests.sh [<package directory>...]   (no argument: every package that has such a file)
# A directory without such a test fails, so that a moved file or a renamed tag cannot leave a run
# that tests nothing.
set -euo pipefail

tag='//go:build fixtureinterrupt'
dirs=("$@")
if [ ${#dirs[@]} -eq 0 ]; then
	mapfile -t dirs < <(grep -rlx --include='*_test.go' "$tag" cmd internal fixtures | sed 's|/[^/]*$||' | sort -u)
fi
[ ${#dirs[@]} -gt 0 ] || { echo "tagged-tests: no test file has the build line '$tag'" >&2; exit 1; }

names=()
packages=()
for dir in "${dirs[@]}"; do
	found=()
	for file in "$dir"/*_test.go; do
		grep -qx "$tag" "$file" 2>/dev/null || continue
		mapfile -t -O ${#found[@]} found < <(sed -n 's/^func \(Test[A-Za-z0-9_]*\)(t \*testing\.T).*/\1/p' "$file")
	done
	[ ${#found[@]} -gt 0 ] || { echo "tagged-tests: $dir has no test in a file with the build line '$tag'" >&2; exit 1; }
	names+=("${found[@]}")
	packages+=("./$dir")
done

pattern=$(IFS='|'; echo "${names[*]}")
echo "tagged-tests: ${#names[@]} tests in ${packages[*]}: ${names[*]}"
exec go test -count=1 -timeout 25m -tags fixtureinterrupt -run "^($pattern)\$" "${packages[@]}"

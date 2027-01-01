#!/usr/bin/env bash
# Fixture test of the skip that the go and go-seam jobs of ci.yml set (ginsys/bronzeward#1843): it
# leaves out the comparison's two tables and nothing else, both names are tests that a build without
# tags holds, and go-db, which runs them, gets no skip.
set -euo pipefail
cd "$(dirname "$0")/../.."
failed=0

bad() {
	echo "FAIL: $1" >&2
	failed=1
}

ci=.github/workflows/ci.yml
names=(TestComparisonNested TestComparisonNestedValue)
line="          GOFLAGS: -skip=^($(IFS='|'; echo "${names[*]}"))\$"

[ "$(grep -c 'GOFLAGS' "$ci")" = 2 ] || bad "$ci does not set GOFLAGS exactly twice"
for job in go go-seam; do
	[ "$(sed -n "/^  $job:\$/,/^  [a-z0-9-]*:\$/p" "$ci" | grep -cxF "$line")" = 1 ] ||
		bad "the $job job of $ci does not have the line: $line"
done
if grep -qE 'GOFLAGS| -skip[ =]' mise.toml; then
	bad "mise.toml narrows a test run with GOFLAGS or -skip: go-db and mise run verify must run the skipped tests"
fi

for name in "${names[@]}"; do
	file=$(grep -l "^func $name(t \*testing\.T)" internal/api/*_test.go || true)
	[ -n "$file" ] || { bad "the skip names $name, and internal/api has no test of that name"; continue; }
	if grep -q '^//go:build' "$file"; then
		bad "the skip names $name, which go-db's run without tags does not hold"
	fi
done

[ "$failed" = 0 ] || exit 1
echo "go-ci-tests-test: ok"

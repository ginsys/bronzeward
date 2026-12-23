#!/usr/bin/env bash
# Makes <next tree>, a copy of HEAD, the release that follows <previous tree> (persistence-api.md
# §11 evidence 1), and says which it is: the tree as it is where it has a migration the previous
# release lacks, and otherwise the tree with next-release-test-only.sql on top.
# Usage: next-release.sh <previous tree> <next tree>
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)

versions() { # <tree>: its schema version
	local files=("$1"/internal/migrate/migrations/*.sql)
	echo "${#files[@]}"
}
previous_n=$(versions "$1")
n=$(versions "$2")
if [ "$n" -gt "$previous_n" ]; then
	echo "next release: this tree with its own migrations, schema version $n"
elif [ "$n" -eq "$previous_n" ]; then
	cp "$here/next-release-test-only.sql" \
		"$2/internal/migrate/migrations/$(printf '%04d' $((n + 1)))_next_release_test_only.sql"
	echo "$n" >"$2/internal/migrate/previous"
	echo "next release: this tree with the test-only migration on top, schema version $((n + 1))"
else
	echo "::error::this tree has schema version $n, below the previous release's $previous_n" >&2
	exit 1
fi

#!/usr/bin/env bash
# Evidence 1 of persistence-api.md §11 (ginsys/bronzeward#1598): the previous release's database
# tests pass on the next release's schema. The previous release is the highest release tag, and HEAD
# until there is one. The next release is HEAD; while HEAD has no migration the previous release
# lacks, next-release-test-only.sql on top of it stands for one. The next release's migrate builds a
# database, and dbtest copies it for every test (BW_TEST_PG_TEMPLATE). internal/migrate's tests are
# left out: they assert the schema they ship.
# Needs psql and BW_TEST_PG_DSN (a URL, with CREATE DATABASE), and BW_TEST_BAO_* as `mise run go-db`
# does. Arguments go to `go test`.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
: "${BW_TEST_PG_DSN:?name a disposable PostgreSQL server}"

tag=$(scripts/release/previous-tag.sh)
work=$(mktemp -d)
template=bw_next_release_$$
cleanup() {
	psql "$BW_TEST_PG_DSN" -qc "DROP DATABASE IF EXISTS $template WITH (FORCE)" || true
	rm -rf "$work"
}
trap cleanup EXIT

mkdir "$work/previous" "$work/next"
git archive "${tag:-HEAD}" | tar -x -C "$work/previous"
git archive HEAD | tar -x -C "$work/next"
# A release without the variable would test its own schema and pass.
grep -q BW_TEST_PG_TEMPLATE "$work/previous/internal/dbtest/dbtest.go" || {
	echo "::error::${tag:-HEAD} has a dbtest that ignores BW_TEST_PG_TEMPLATE" >&2
	exit 1
}

versions() { # <tree>: its schema version
	local files=("$1"/internal/migrate/migrations/*.sql)
	echo "${#files[@]}"
}
previous_n=$(versions "$work/previous")
n=$(versions "$work/next")
if [ "$n" -eq "$previous_n" ]; then
	cp scripts/ci/next-release-test-only.sql \
		"$work/next/internal/migrate/migrations/$(printf '%04d' $((n + 1)))_next_release_test_only.sql"
	echo "$n" >"$work/next/internal/migrate/previous"
	n=$((n + 1))
fi
echo "previous release ${tag:-HEAD}: schema version $previous_n; next release: schema version $n"

base=${BW_TEST_PG_DSN%%\?*}
dsn=${base%/*}/$template${BW_TEST_PG_DSN#"$base"}
psql "$BW_TEST_PG_DSN" -qc "CREATE DATABASE $template"
sed "s|^  dsn: .*|  dsn: $dsn|" "$work/next/examples/bronzeward.yaml" >"$work/migrate.yaml"
(cd "$work/next" && go run ./cmd/bronzeward migrate -config "$work/migrate.yaml")

cd "$work/previous"
packages=$(grep -rlE 'dbtest\.|BW_TEST_PG_DSN' --include='*_test.go' . | xargs -n1 dirname | sort -u | grep -vx './internal/migrate')
# shellcheck disable=SC2086 # one word per package
BW_TEST_PG_TEMPLATE=$template BW_REQUIRE_PG=1 go test -count=1 -timeout 25m "$@" $packages

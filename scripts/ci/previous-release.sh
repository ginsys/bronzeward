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

echo "previous release: ${tag:-HEAD, as there is no release tag yet}"
scripts/ci/next-release.sh "$work/previous" "$work/next"

base=${BW_TEST_PG_DSN%%\?*}
dsn=${base%/*}/$template${BW_TEST_PG_DSN#"$base"}
psql "$BW_TEST_PG_DSN" -qc "CREATE DATABASE $template"
sed "s|^  dsn: .*|  dsn: $dsn|" "$work/next/examples/bronzeward.yaml" >"$work/migrate.yaml"
(cd "$work/next" && go run ./cmd/bronzeward migrate -config "$work/migrate.yaml")
# The tests' copies are as new as this database, so a migrate that reached another one must not pass.
migrations=("$work"/next/internal/migrate/migrations/*.sql)
version=$(psql "$dsn" -tAc "SELECT max(version) FROM schema_migrations")
[ "$version" = "${#migrations[@]}" ] || {
	echo "::error::$template is at schema version '$version', not the next release's ${#migrations[@]}" >&2
	exit 1
}

cd "$work/previous"
packages=$(grep -rlE 'dbtest\.|BW_TEST_PG_DSN' --include='*_test.go' . | xargs -n1 dirname | sort -u | grep -vx './internal/migrate')
# shellcheck disable=SC2086 # one word per package
BW_TEST_PG_TEMPLATE=$template BW_REQUIRE_PG=1 go test -count=1 -timeout 25m "$@" $packages

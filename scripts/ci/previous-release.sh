#!/usr/bin/env bash
# Evidence 1 of persistence-api.md §11 (ginsys/bronzeward#1598): the previous release's database
# tests pass on the next release's schema. And evidence 2 for the command line: the previous
# release's command line tests pass against the next release's server, and TestTwoReleases runs the
# command line of each release against a server of each (two-releases.sh; the web console is
# previous-release-web.sh). The previous release is the highest release tag, and HEAD until there is
# one. The next release is HEAD; while HEAD has no migration the previous release lacks,
# next-release-test-only.sql on top of it stands for one. The next release's migrate builds a
# database, and dbtest copies it for every test (BW_TEST_PG_TEMPLATE). internal/migrate's tests are
# left out: they assert the schema they ship.
# Needs psql and BW_TEST_PG_DSN (a URL, with CREATE DATABASE), and BW_TEST_BAO_* as `mise run go-db`
# does. Arguments go to the database tests' `go test`.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
: "${BW_TEST_PG_DSN:?name a disposable PostgreSQL server}"

# shellcheck source=scripts/ci/two-releases.sh
. scripts/ci/two-releases.sh
work=$(mktemp -d)
template=bw_next_release_$$
cleanup() {
	psql "$BW_TEST_PG_DSN" -qc "DROP DATABASE IF EXISTS $template WITH (FORCE)" || true
	rm -rf "$work"
}
trap cleanup EXIT

releases "$work"
# A release without the variable would test its own schema and pass.
needs "$work" BW_TEST_PG_TEMPLATE internal/dbtest/dbtest.go
needs "$work" BW_INTERRUPT_BIN_DIR internal/clitest/cli_test.go
needs "$work" TestBuiltVersions internal/clitest/mixed_test.go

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
# From the release after v0.1.0-alpha.1 a recovery entry ends no standing rule (persistence-api.md
# §10.6): a restored rule approves in the current epoch, and migration 0002 drops the constraint that
# held an approval to its rule's epoch. v0.1.0-alpha.1's schema test asserts that constraint, so that
# one case is dropped. Remove this once the previous release is newer.
if [ "$previous_ref" = v0.1.0-alpha.1 ]; then
	file=internal/api/rule_end_test.go
	literal='"another epoch":'
	found=$({ grep -oF -- "$literal" "$file" || true; } | wc -l)
	[ "$found" = 1 ] || {
		echo "::error::$previous_ref's rule_end_test.go holds $literal $found times, not once" >&2
		exit 1
	}
	sed -i "/$literal/d" "$file"
fi
packages=$(grep -rlE 'dbtest\.|BW_TEST_PG_DSN' --include='*_test.go' . | xargs -n1 dirname | sort -u | grep -vx './internal/migrate')
# shellcheck disable=SC2086 # one word per package
BW_TEST_PG_TEMPLATE=$template BW_REQUIRE_PG=1 go test -count=1 -timeout 25m "$@" $packages

build "$work/previous" "$previous_version" "$work/bin/previous"
build "$work/next" "$next_version" "$work/bin/next"
# v0.1.0-alpha.1's TestContextsTokensAndOutput expects its own server's API revision, and runs here
# against the next release's. Remove this once the previous release is newer (ginsys/bronzeward#1652).
if [ "$previous_ref" = v0.1.0-alpha.1 ]; then
	literal='"API revision 50, start mode normal"'
	file=$work/previous/internal/clitest/core_test.go
	revision=$(sed -nE 's/^const apiRevision = ([0-9]+)$/\1/p' "$work/next/internal/api/server.go")
	found=$({ grep -oF -- "$literal" "$file" || true; } | wc -l)
	[ "$found" = 1 ] || {
		echo "::error::$previous_ref's core_test.go holds $literal $found times, not once" >&2
		exit 1
	}
	[ -n "$revision" ] || {
		echo "::error::the next release's apiRevision was not read from internal/api/server.go" >&2
		exit 1
	}
	sed -i "s/$literal/\"API revision $revision, start mode normal\"/" "$file"
	# Its kept journeys name its own machinery, not the next server's; remove once the previous release is newer.
	journeys=$work/previous/internal/clitest/testdata/journeys
	machinery=$(cd "$work/next" && go list -m -f '{{.Version}}' github.com/siderolabs/talos/pkg/machinery)
	found=$({ grep -rohF -- 'machinery v1.14.<patch>,' "$journeys" || true; } | wc -l)
	[ "$found" = 11 ] || {
		echo "::error::$previous_ref's journeys name machinery v1.14 $found times, not 11" >&2
		exit 1
	}
	[ -n "$machinery" ] || {
		echo "::error::the next release's machinery version was not read from go.mod" >&2
		exit 1
	}
	sed -i "s/machinery v1\.14\.<patch>,/machinery $machinery,/" "$journeys"/*.txt
	# The next release's server keeps a rule across a recovery entry, where its own ended it.
	literal='"Earlier epoch", "written before the recovery; write a new rule")'
	file=$work/previous/internal/clitest/rules_test.go
	found=$({ grep -oF -- "$literal" "$file" || true; } | wc -l)
	[ "$found" = 1 ] || {
		echo "::error::$previous_ref's rules_test.go holds the rule show texts $found times, not once" >&2
		exit 1
	}
	sed -i "s/$literal/\"Active\")/" "$file"
fi
# The previous release's command line against the next release's server, its fault cases' too.
mkdir "$work/bin/cross"
ln -s ../next/bronzeward "$work/bin/cross/bronzeward"
ln -s ../previous/bronzewardctl "$work/bin/cross/bronzewardctl"
BW_TEST_PG_TEMPLATE=$template BW_REQUIRE_PG=1 BW_BIN_DIR=$work/bin/cross BW_INTERRUPT_BIN_DIR=$work/bin/next/interrupt \
	BW_EXPECT_CLI_VERSION=$previous_version BW_EXPECT_SERVER_VERSION=$next_version \
	go test -v -count=1 -timeout 25m -skip '^TestTwoReleases$' ./internal/clitest 2>&1 | tee "$work/cross.log"
check_tests "$work/cross.log" TestBuiltVersions

# Both releases' servers on one database, and the command line of each against each.
cd "$work/next"
BW_REQUIRE_PG=1 BW_REQUIRE_MIXED=1 BW_PREVIOUS_BIN_DIR=$work/bin/previous BW_NEXT_BIN_DIR=$work/bin/next \
	BW_EXPECT_PREVIOUS_VERSION=$previous_version BW_EXPECT_NEXT_VERSION=$next_version \
	go test -v -count=1 -timeout 10m -run '^TestTwoReleases$' ./internal/clitest 2>&1 | tee "$work/two.log"
check_tests "$work/two.log" TestTwoReleases

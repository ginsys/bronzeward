#!/usr/bin/env bash
# Fixture tests for scripts/ci/two-releases.sh (ginsys/bronzeward#1598): a run of two releases must
# fail on a previous release without a hook it needs, on a named test that did not pass and on a skip
# outside the list.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=scripts/ci/two-releases.sh
. "$here/../ci/two-releases.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
pass=0
fail=0

expect() { # <name> <0 or 1> <text in its output> <command...>
  local name=$1 want=$2 text=$3 rc=0 out
  shift 3
  out=$("$@" 2>&1) || rc=1
  if [ "$rc" -eq "$want" ] && [[ $out == *"$text"* ]]; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    echo "FAIL $name: status $rc, want $want with '$text': $out" >&2
  fi
}

log() { # <line>...: a go test -v log with these result lines
  printf '%s\n' "$@" >"$work/log"
}

log '--- PASS: TestBuiltVersions (1.00s)' '--- SKIP: TestPackagedVersion (0.00s)' '    --- SKIP: TestLoginIdentityProvider/AUTH-01 (0.00s)' '--- PASS: TestOther (0.10s)'
expect "the listed skips pass" 0 "passed: 2; skipped, as listed: TestPackagedVersion TestLoginIdentityProvider/AUTH-01" check_tests "$work/log" TestBuiltVersions
expect "a named test that did not run" 1 "TestTwoReleases did not pass" check_tests "$work/log" TestTwoReleases
log '--- SKIP: TestBuiltVersions (0.00s)'
expect "a named test that skipped" 1 "TestBuiltVersions did not pass" check_tests "$work/log" TestBuiltVersions
log '--- PASS: TestBuiltVersions (1.00s)' '    --- SKIP: TestLogin/keyring (0.00s)'
expect "a skip outside the list" 1 "skipped and not in the list: TestLogin/keyring" check_tests "$work/log" TestBuiltVersions
log '--- PASS: TestBuiltVersions (1.00s)' '--- SKIP: TestLoginIdentityProviderToo (0.00s)'
expect "a name that only starts like a listed one" 1 "TestLoginIdentityProviderToo" check_tests "$work/log" TestBuiltVersions
log '--- PASS: TestBuiltVersions (1.00s)' '--- SKIP: TestPackagedOther (0.00s)'
expect "a packaged test the packaging job does not run" 1 "skipped and not in the list: TestPackagedOther" check_tests "$work/log" TestBuiltVersions

log '--- PASS: TestBuiltVersions (1.00s)' 'some output--- SKIP: TestOther (0.00s)'
expect "a skip behind other output on its line" 1 "skipped and not in the list: TestOther" check_tests "$work/log" TestBuiltVersions

log '--- PASS: TestBuiltVersions (1.00s)' '    --- SKIP: TestLogin/no_secret_service (0.00s)' '    --- SKIP: TestLogin/system_credential_store (0.00s)'
expect "keyring cases on a host without the keyring" 0 "TestLogin/no_secret_service" env -u BW_REQUIRE_KEYRING bash -c '. "$1"; check_tests "$2" TestBuiltVersions' _ "$here/../ci/two-releases.sh" "$work/log"
expect "keyring cases where the keyring is required" 1 "skipped and not in the list: TestLogin/no_secret_service" env BW_REQUIRE_KEYRING=1 bash -c '. "$1"; check_tests "$2" TestBuiltVersions' _ "$here/../ci/two-releases.sh" "$work/log"

log '--- PASS: TestBuiltVersions (1.00s)' '--- SKIP: TestOther (0.00s)'
expect "a list pattern that does not compile allows nothing" 1 "skipped and not in the list: TestOther" env BW_REQUIRE_KEYRING=1 bash -c '. "$1"; allowed_skips="("; check_tests "$2" TestBuiltVersions' _ "$here/../ci/two-releases.sh" "$work/log"

mkdir -p "$work/previous/internal"
echo 'BW_TEST_PG_TEMPLATE' >"$work/previous/internal/x.go"
export previous_ref=v0.1.0
expect "a previous release with the hook" 0 "" needs "$work" BW_TEST_PG_TEMPLATE internal/x.go
expect "a previous release without it" 1 "v0.1.0 has no BW_SERVE_DIR in internal/x.go" needs "$work" BW_SERVE_DIR internal/x.go
expect "a previous release without the file" 1 "has no BW_SERVE_DIR in web/none.ts" needs "$work" BW_SERVE_DIR web/none.ts

# previous-release.sh runs the one part it is given, so that a leg naming none cannot pass, and
# ci.yml gives it both parts, in a job that `checks` needs (ginsys/bronzeward#1843).
script=$here/../ci/previous-release.sh
expect "no part" 1 "usage: " "$script"
expect "an unknown part" 1 "usage: " "$script" databases
for part in database command-line; do
	expect "the part $part is known" 1 "name a disposable PostgreSQL server" env -u BW_TEST_PG_DSN "$script" "$part"
done
workflow=$here/../../.github/workflows/ci.yml
job=$(sed -n '/^  previous-release:$/,/^  previous-release-web:$/p' "$workflow")
expect "ci.yml's legs are the two parts" 0 "" grep -qx ' *part: \[database, command-line\]' <<<"$job"
# shellcheck disable=SC2016 # the workflow's own expression, not the shell's
expect "each leg runs its part" 0 "" grep -qF 'previous-release.sh ${{ matrix.part }}' <<<"$job"
expect "checks needs the job" 0 "" grep -qE '^    needs: \[.*[ []previous-release[],].*browser-auth' "$workflow"

echo "two-releases-test: $pass passed, $fail failed"
[ "$fail" -eq 0 ]

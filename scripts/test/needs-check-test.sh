#!/usr/bin/env bash
# Fixture tests for scripts/ci/needs-check.sh: ci.yml's `checks` job passes only when every needed
# job succeeded, commit-lint was skipped outside a pull request, or the jobs that scope gates were
# skipped on a release-only diff. The last case reads ci.yml itself: SCOPED names exactly those jobs.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
check="$here/../ci/needs-check.sh"
pass=0
fail=0

# expect RC EVENT COMMIT_LINT RESULTS [RELEASE_ONLY [SCOPED]]: RESULTS is join(needs.*.result, ' '),
# SCOPED the results of the gated jobs.
expect() {
  local want=$1 event=$2 lint=$3 results=$4 release_only=${5-false} scoped=${6-success} rc=0
  RESULTS=$results COMMIT_LINT=$lint EVENT=$event RELEASE_ONLY=$release_only SCOPED=$scoped \
    "$check" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq "$want" ]; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    echo "FAIL: expected rc=$want got rc=$rc for $event, commit-lint $lint," \
      "release-only '$release_only', gated '$scoped': $results" >&2
  fi
}

expect 0 pull_request success 'success success success'
expect 0 merge_group  skipped 'success success skipped'
expect 0 push         skipped 'skipped success success'
expect 1 pull_request success 'success failure success'
expect 1 pull_request success 'success cancelled success'
expect 1 pull_request success 'success abandoned success'   # a hosted-runner outage
expect 1 merge_group  skipped 'success timed_out skipped'   # a result GitHub adds later
expect 1 pull_request skipped 'success success skipped'     # commit-lint runs on every pull request
expect 1 merge_group  success 'success skipped success'     # only commit-lint may be skipped
expect 1 merge_group  skipped 'skipped skipped success'     # and only once
expect 1 pull_request success 'success garbage success'
expect 1 pull_request success ''                            # no results: nothing ran
expect 1 pull_request success '   '
expect 1 pull_request success $'success\nfailure'           # a second line is never ignored
expect 1 pull_request success 'success  success'            # an empty result between two
expect 1 pull_request success ' success'
expect 1 pull_request success 'success '

# A release-only diff: the gated jobs, and only they, may be skipped.
expect 0 pull_request success 'success skipped skipped success' true 'skipped skipped'
expect 0 merge_group  skipped 'success skipped skipped skipped' true 'skipped skipped'
expect 0 pull_request success 'success success skipped success' true 'success skipped'
expect 1 pull_request success 'skipped skipped skipped success' true 'skipped skipped'   # one more than gated
expect 1 merge_group  skipped 'skipped skipped skipped skipped' true 'skipped skipped'
expect 1 pull_request success 'success failure skipped success' true 'failure skipped'
expect 1 pull_request success 'success cancelled skipped success' true 'cancelled skipped'
expect 1 pull_request success 'failure skipped skipped success' true 'skipped skipped'
# Without the reason a skipped gated job stays a failure: a scope that answered false, nothing (the
# scope job died) or anything but `true`.
expect 1 pull_request success 'success skipped skipped success' false 'skipped skipped'
expect 1 pull_request success 'success skipped skipped success' ''    'skipped skipped'
expect 1 pull_request success 'success skipped skipped success' TRUE  'skipped skipped'
expect 1 pull_request success 'success success success' true ''                          # no gated results
expect 1 pull_request success 'success success success' true $'success\nskipped'

# An unset variable never passes.
for unset_one in EVENT COMMIT_LINT RELEASE_ONLY SCOPED; do
  rc=0
  env EVENT=pull_request COMMIT_LINT=success RELEASE_ONLY=false SCOPED=success RESULTS=success \
    env -u "$unset_one" "$check" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -ne 0 ]; then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: unset $unset_one passed" >&2; fi
done

# ci.yml: the names in SCOPED are the jobs carrying the scope `if`, and the jobs skipped with them
# through `needs`, as far as `checks` needs them. A gated job left out of SCOPED would fail every
# release pull request; an ungated one in it would let its skip pass.
if python3 - "$here/../../.github/workflows/ci.yml" <<'PY'
import re
import sys

text = open(sys.argv[1], encoding="utf-8").read().split("\njobs:\n", 1)[1]
parts = re.split(r"(?m)^  ([a-z0-9-]+):\n", text)
jobs = dict(zip(parts[1::2], parts[2::2]))


def needs(body):
    m = re.search(r"(?m)^    needs: (.*)$", body)
    return set(re.findall(r"[a-z0-9-]+", m.group(1))) if m else set()


def gated_if(body):
    m = re.search(r"(?m)^    if: (.*)$", body)
    return bool(m) and "needs.scope.outputs.release_only != 'true'" in m.group(1)


gated = {name for name, body in jobs.items() if gated_if(body)}
for name in gated:
    assert "scope" in needs(jobs[name]), f"{name} reads scope's output but does not need scope"
while True:
    more = {name for name, body in jobs.items() if needs(body) & gated} - gated - {"checks"}
    if not more:
        break
    gated |= more

checks = jobs["checks"]
assert "scope" in needs(checks), "checks does not need scope"
assert "RELEASE_ONLY: ${{ needs.scope.outputs.release_only }}" in checks, "checks does not pass the scope"
block = re.search(r"(?m)^          SCOPED: >-\n((?:            .*\n)+)", checks)
assert block, "checks has no SCOPED"
names = re.findall(r"\$\{\{ needs\.([a-z0-9-]+)\.result \}\}", block.group(1))
left = re.sub(r"\$\{\{ needs\.[a-z0-9-]+\.result \}\}", "", block.group(1)).split()
assert not left, f"SCOPED holds more than job results: {left}"
assert gated, "no job is gated"
assert sorted(names) == sorted(gated & needs(checks)), (
    f"SCOPED names {sorted(names)}, the gated jobs checks needs are {sorted(gated & needs(checks))}"
)
PY
then pass=$((pass + 1)); else fail=$((fail + 1)); echo "FAIL: ci.yml's SCOPED and gated jobs differ" >&2; fi

echo "needs-check-test: $pass passed, $fail failed"
[ "$fail" -eq 0 ]

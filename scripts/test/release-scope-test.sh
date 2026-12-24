#!/usr/bin/env bash
# Fixture tests for scripts/ci/release-scope.sh: ci.yml skips the jobs that read no release file only
# when the whole diff is VERSION, CHANGELOG.md and changelog.d/<name>.md. Every other diff, and one
# that cannot be read, runs everything.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
scope="$here/../ci/release-scope.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
pass=0
fail=0

# A fixture repository of its own: no hook, signing or identity of the host's.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.invalid GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.invalid
repo=$work/repo
git init --quiet --initial-branch=main "$repo"
cd "$repo"
mkdir changelog.d docs
printf 'v0.1.0-alpha.1\n' >VERSION
printf '## [Unreleased]\n' >CHANGELOG.md
printf 'Fixed\n- a\n' >changelog.d/1-a.md
printf 'format\n' >changelog.d/README.md
printf 'code\n' >other.txt
git add .
git commit --quiet -m base
base=$(git rev-parse HEAD)

# commit <from>: commits the tree as changed since <from>, prints it, and returns to <from>.
commit() {
  git add --all
  git commit --quiet -m change
  git rev-parse HEAD
  git reset --quiet --hard "$1"
}

# expect NAME WANT BASE HEAD: the script exits 0 and prints release_only=WANT.
expect() {
  local name=$1 want=$2 out rc=0
  out=$("$scope" "$3" "$4" 2>/dev/null) || rc=$?
  if [ "$rc" -eq 0 ] && [ "$out" = "release_only=$want" ]; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    echo "FAIL: $name: rc=$rc, '$out', expected release_only=$want" >&2
  fi
}

printf 'v0.1.0-alpha.2\n' >VERSION
printf '## [0.1.0-alpha.1]\n' >>CHANGELOG.md
rm changelog.d/1-a.md
release=$(commit "$base")
expect "a release pull request" true "$base" "$release"

printf 'Added\n- b\n' >changelog.d/2-b.md
head=$(commit "$base")
expect "one new fragment" true "$base" "$head"

printf 'Added\n- c\n' >changelog.d/5-café.md
head=$(commit "$base")
expect "a fragment whose name git would quote" true "$base" "$head"

printf 'v0.1.0-alpha.2\n' >VERSION
printf 'more\n' >>other.txt
head=$(commit "$base")
expect "one more changed file" false "$base" "$head"

git mv other.txt changelog.d/3-moved.md
head=$(commit "$base")
expect "a file renamed into changelog.d/" false "$base" "$head"

mkdir changelog.d/sub
printf 'x\n' >changelog.d/sub/4-c.md
head=$(commit "$base")
expect "a file below a subdirectory of changelog.d/" false "$base" "$head"

printf 'x\n' >changelog.d/run.sh
head=$(commit "$base")
expect "a file in changelog.d/ that is no fragment" false "$base" "$head"

printf 'x\n' >docs/CHANGELOG.md
head=$(commit "$base")
expect "a CHANGELOG.md elsewhere" false "$base" "$head"

printf 'x\n' >VERSION.go
head=$(commit "$base")
expect "a name that only starts like VERSION" false "$base" "$head"

expect "an empty diff" false "$base" "$base"
expect "an unknown head" false "$base" 0000000000000000000000000000000000000000
expect "an unknown base" false 0000000000000000000000000000000000000000 "$release"
expect "no base, as on a push" false "" ""
expect "no head" false "$base" ""

# The base moved on after the branch left it: only the branch's own changes count.
printf 'more\n' >>other.txt
git add --all
git commit --quiet -m "main moves"
moved=$(git rev-parse HEAD)
git reset --quiet --hard "$base"
expect "a base that moved on" true "$moved" "$release"

cd "$work"
expect "outside a repository" false "$base" "$release"

echo "release-scope-test: $pass passed, $fail failed"
[ "$fail" -eq 0 ]

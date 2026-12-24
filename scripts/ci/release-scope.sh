#!/usr/bin/env bash
# ci.yml's `scope` job: prints release_only=true when the whole diff is files a release pull request
# changes (VERSION, CHANGELOG.md, changelog.d/<name>.md), so that the jobs that read none of them are
# skipped (ginsys/bronzeward#1611: a release waits 50 minutes for its own pull request). Any other
# diff, and one that cannot be read, prints false: then the scope skips nothing. A job that comes to
# read one of these files leaves the skip in ci.yml: its `if:` and its name in `checks`' SCOPED. A
# job behind `package` leaves only with `package` and every other job behind it.
# Usage: release-scope.sh <base commit> <head commit>
set -euo pipefail

answer() {
  echo "release-scope: $2" >&2
  echo "release_only=$1"
  exit 0
}

base=${1:-} head=${2:-}
[[ -n $base && -n $head ]] || answer false "no base and head commit: not a pull request or a merge group"
# --no-renames: a file renamed into changelog.d/ must show the path it left. core.quotePath=false:
# a non-ASCII fragment name must not come back quoted.
paths=$(git -c core.quotePath=false diff --no-renames --name-only "$base...$head" --) ||
  answer false "cannot read the diff $base...$head"
[ -n "$paths" ] || answer false "the diff is empty"
release_file='^(VERSION|CHANGELOG\.md|changelog\.d/[^/]+\.md)$'
while IFS= read -r path; do
  [[ $path =~ $release_file ]] || answer false "the diff also changes $path"
done <<<"$paths"
answer true "the diff holds release files only"

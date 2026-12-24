#!/usr/bin/env bash
# ci.yml's `checks` job: passes only when every needed job succeeded. RESULTS is
# join(needs.*.result, ' '), one word per needed job as GitHub reports it, so no job output can
# pose as a result; COMMIT_LINT is needs.commit-lint.result and EVENT the triggering event.
# commit-lint runs only on pull requests (its own `if:`), so one `skipped`, its own, is accepted
# elsewhere. On a release-only diff (RELEASE_ONLY, the `scope` job's answer, exactly `true`) the
# jobs that scope gates are skipped: SCOPED holds their results, and as many `skipped` as it holds
# are accepted. Any other result fails, including one GitHub adds later (a hosted-runner outage
# reports `abandoned`), and so do empty results.
set -euo pipefail
: "${EVENT:?EVENT is not set}" "${COMMIT_LINT:?COMMIT_LINT is not set}"
# Set, but empty when the scope job gave no answer.
: "${RELEASE_ONLY?RELEASE_ONLY is not set}"
# Exactly the shape join() gives: one or more words, single spaces, one line. Anything else (empty,
# an empty field, a second line) fails before a word is read.
shape='^[a-z_]+( [a-z_]+)*$'
[[ ${RESULTS:-} =~ $shape ]] || { echo "checks: malformed job results" >&2; exit 1; }
[[ ${SCOPED:-} =~ $shape ]] || { echo "checks: malformed gated job results" >&2; exit 1; }
read -r -a results <<<"$RESULTS"
read -r -a scoped <<<"$SCOPED"
skips_allowed=0
if [ "$COMMIT_LINT" = skipped ] && [ "$EVENT" != pull_request ]; then
  skips_allowed=1
fi
if [ "$RELEASE_ONLY" = true ]; then
  for result in "${scoped[@]}"; do
    if [ "$result" = skipped ]; then
      skips_allowed=$((skips_allowed + 1))
    fi
  done
fi
bad=0
for result in "${results[@]}"; do
  case $result in
    success) ;;
    skipped)
      if [ "$skips_allowed" -gt 0 ]; then
        skips_allowed=$((skips_allowed - 1))
      else
        echo "checks: a job was skipped" >&2
        bad=1
      fi
      ;;
    *)
      echo "checks: a job ended $result" >&2
      bad=1
      ;;
  esac
done
exit "$bad"

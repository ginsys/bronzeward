#!/usr/bin/env bash
# Fixture test of the two ways CI narrows a Go test run (ginsys/bronzeward#1843): the names that the
# `go` and `go-db` jobs of ci.yml skip, and the tagged tests that scripts/ci/tagged-tests.sh selects.
# The skip leaves out the comparison's two tables and nothing else, both are tests that a build without
# tags holds, and go-tables-sample, which `checks` needs, runs exactly those two.
set -euo pipefail
cd "$(dirname "$0")/../.."
failed=0

bad() {
	echo "FAIL: $1" >&2
	failed=1
}

ci=.github/workflows/ci.yml
names=(TestComparisonNested TestComparisonNestedValue)
pattern="^($(IFS='|'; echo "${names[*]}"))\$"
line="          GOFLAGS: -skip=$pattern"

[ "$(grep -c 'GOFLAGS' "$ci")" = 2 ] || bad "$ci sets GOFLAGS more or less than twice"
job() { awk -v head="  $1:" '/^  [a-z]/ { on = ($0 == head) } on' "$ci"; }
# The step that runs a job's tests: from its run line to the next step.
for pair in go:go:root go-db:go-db; do
	name=${pair%%:*}
	task=${pair#*:}
	step=$(job "$name" | awk -v run="      - run: mise run $task" '/^      - / { on = ($0 == run) } on')
	[ "$(printf '%s\n' "$step" | grep -cxF "$line")" = 1 ] ||
		bad "the $name job of $ci does not have this line under 'mise run $task': $line"
done
runs="      - run: mise exec -- go test -count=1 -timeout 20m -run '$pattern' -v ./internal/api"
[ "$(job go-tables-sample | grep -cxF -- "$runs")" = 1 ] || bad "go-tables-sample of $ci does not have this step: $runs"
grep -qE '^    needs: \[.*[[ ]go-tables-sample[],].*\]$' < <(job checks) || bad "checks of $ci does not need go-tables-sample"
if grep -qE 'GOFLAGS| --?(test\.)?skip[ =]' mise.toml; then
	bad "mise.toml narrows a test run with GOFLAGS or -skip: a local go-db and mise run verify must run every test"
fi

# Both tables stand in one file, with no build line and no platform suffix in its name, which would be a
# build constraint too.
tables=internal/api/comparison_nested_test.go
if grep -q '^//go:build' "$tables"; then
	bad "$tables has a build line, so go-tables-sample, without tags, may not hold the skipped tests"
fi
for name in "${names[@]}"; do
	grep -q "^func $name(t \*testing\.T)" "$tables" || bad "the skip names $name, and $tables has no test of that name"
done
# The skip goes by name in every package, and go-tables-sample runs internal/api only.
declared=$(git grep --untracked -lE "^func ($(IFS='|'; echo "${names[*]}"))\(" -- '*_test.go')
[ "$declared" = "$tables" ] || bad "a skipped name is declared outside $tables, where no CI job runs it: $declared"

# The tagged tests. A build line that names the tag in another way would be missed by the selection.
while IFS= read -r build; do
	case $build in
	*:'//go:build fixtureinterrupt' | *:'//go:build !fixtureinterrupt') ;;
	*) bad "tagged-tests.sh does not read this build line: $build" ;;
	esac
done < <(git grep '^//go:build .*fixtureinterrupt' -- '*_test.go' ':!experiments')

script=$PWD/scripts/ci/tagged-tests.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/internal/a" "$tmp/internal/b" "$tmp/pkg/c"
# A stand-in go, since the CI job of this test installs none: `list` prints every test file under the
# pattern as go does, with its package; anything else prints its arguments.
cat >"$tmp/bin/go" <<'STUB'
#!/usr/bin/env bash
if [ "$1" = list ]; then
	dir=${!#}
	dir=${dir%/...}
	[ -d "$dir" ] || exit 1
	find "$dir" -name '*_test.go' | sort | while read -r file; do
		package=${file%/*}
		echo "m/${package#./} $PWD/${file#./}"
	done
	exit 0
fi
echo "go $*"
STUB
chmod +x "$tmp/bin/go"
printf '//go:build fixtureinterrupt\n\nfunc TestOn(t *testing.T) {}\nfunc TestMain(m *testing.M) {}\nfunc TestToo(tb *testing.T) {}\nfunc TestBare(*testing.T) {}\n' >"$tmp/internal/a/on_test.go"
printf '//go:build !fixtureinterrupt\n\nfunc TestOff(t *testing.T) {}\n' >"$tmp/internal/b/off_test.go"
printf '//go:build fixtureinterrupt\n\nfunc TestElsewhere(t *testing.T) {}\n' >"$tmp/pkg/c/on_test.go"

run() { (cd "$tmp" && PATH="$tmp/bin:$PATH" bash "$script" "$@" 2>&1); }

# The whole module, with the directories outside cmd, internal and fixtures.
out=$(run) || bad "the selection failed on a tree with tagged tests: $out"
case $out in
*'-tags fixtureinterrupt -run ^(TestOn|TestToo|TestBare|TestElsewhere)$ m/internal/a m/pkg/c') ;;
*) bad "the selection is not the four tagged tests of internal/a and pkg/c: $out" ;;
esac
out=$(run internal/a) || bad "the selection of one directory failed: $out"
case $out in
*'-run ^(TestOn|TestToo|TestBare)$ m/internal/a') ;;
*) bad "the selection of internal/a is not its three tagged tests: $out" ;;
esac
if out=$(run internal/a internal/b); then
	bad "a directory without a tagged test passed: $out"
fi
rm "$tmp/internal/a/on_test.go" "$tmp/pkg/c/on_test.go"
if out=$(run); then
	bad "a tree without a tagged test passed: $out"
fi

[ "$failed" = 0 ] || exit 1
echo "go-ci-tests-test: ok"

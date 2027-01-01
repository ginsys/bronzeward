#!/usr/bin/env bash
# Fixture test of the two ways CI narrows a Go test run (ginsys/bronzeward#1843): the names that the
# `go` job of ci.yml skips, and the tagged tests that scripts/ci/tagged-tests.sh selects. The skip
# leaves out the comparison's two tables and nothing else, both are tests that a build without tags
# holds, and go-db, which runs them, gets no skip.
set -euo pipefail
cd "$(dirname "$0")/../.."
failed=0

bad() {
	echo "FAIL: $1" >&2
	failed=1
}

ci=.github/workflows/ci.yml
names=(TestComparisonNested TestComparisonNestedValue)
line="          GOFLAGS: -skip=^($(IFS='|'; echo "${names[*]}"))\$"

[ "$(grep -c 'GOFLAGS' "$ci")" = 1 ] || bad "$ci sets GOFLAGS more or less than once"
# The step that runs the root module's tests: from its run line to the next step or job.
step=$(sed -n '/^  go:$/,/^  go-seam:$/p' "$ci" | awk '/^      - |^  [a-z]/ { on = ($0 == "      - run: mise run go:root") } on')
[ "$(printf '%s\n' "$step" | grep -cxF "$line")" = 1 ] ||
	bad "the go job of $ci does not have this line under 'mise run go:root': $line"
if grep -qE 'GOFLAGS| -skip[ =]' mise.toml; then
	bad "mise.toml narrows a test run with GOFLAGS or -skip: go-db and mise run verify must run the skipped tests"
fi

# A file name that ends in an operating system or an architecture is a build constraint too.
platform='_(aix|android|darwin|dragonfly|freebsd|illumos|ios|js|linux|netbsd|openbsd|plan9|solaris|wasip1|windows|386|amd64|arm|arm64|loong64|mips|mipsle|mips64|mips64le|ppc64|ppc64le|riscv64|s390x|wasm)_test\.go$'
for name in "${names[@]}"; do
	file=$(grep -l "^func $name(t \*testing\.T)" internal/api/*_test.go || true)
	[ -n "$file" ] || { bad "the skip names $name, and internal/api has no test of that name"; continue; }
	if grep -q '^//go:build' "$file" || [[ $file =~ $platform ]]; then
		bad "the skip names $name, which go-db's run without tags may not hold: $file"
	fi
done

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
printf '//go:build fixtureinterrupt\n\nfunc TestOn(t *testing.T) {}\nfunc TestMain(m *testing.M) {}\nfunc TestToo(tb *testing.T) {}\n' >"$tmp/internal/a/on_test.go"
printf '//go:build !fixtureinterrupt\n\nfunc TestOff(t *testing.T) {}\n' >"$tmp/internal/b/off_test.go"
printf '//go:build fixtureinterrupt\n\nfunc TestElsewhere(t *testing.T) {}\n' >"$tmp/pkg/c/on_test.go"

run() { (cd "$tmp" && PATH="$tmp/bin:$PATH" bash "$script" "$@" 2>&1); }

# The whole module, with the directories outside cmd, internal and fixtures.
out=$(run) || bad "the selection failed on a tree with tagged tests: $out"
case $out in
*'-tags fixtureinterrupt -run ^(TestOn|TestToo|TestElsewhere)$ m/internal/a m/pkg/c') ;;
*) bad "the selection is not the three tagged tests of internal/a and pkg/c: $out" ;;
esac
out=$(run internal/a) || bad "the selection of one directory failed: $out"
case $out in
*'-run ^(TestOn|TestToo)$ m/internal/a') ;;
*) bad "the selection of internal/a is not its two tagged tests: $out" ;;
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

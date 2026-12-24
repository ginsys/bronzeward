# shellcheck shell=bash
# Sourced by previous-release.sh and previous-release-web.sh, from the repository's root: the two
# releases they run against each other (persistence-api.md §11 evidence 1 and 2,
# ginsys/bronzeward#1598). The callers set -euo pipefail.

# releases <work>: extracts the previous release into <work>/previous and HEAD, as the release after
# it, into <work>/next, and sets previous_ref, previous_version and next_version. The previous
# release is the highest release tag, and HEAD until there is one.
# shellcheck disable=SC2034 # the callers read both versions
releases() {
	local tag
	tag=$(scripts/release/previous-tag.sh)
	previous_ref=${tag:-HEAD}
	previous_version=${tag:-v0.0.0-previous.standin}
	next_version=v0.0.0-next.standin
	mkdir "$1/previous" "$1/next"
	git archive "$previous_ref" | tar -x -C "$1/previous"
	git archive HEAD | tar -x -C "$1/next"
	echo "previous release: ${tag:-HEAD, as there is no release tag yet}"
	scripts/ci/next-release.sh "$1/previous" "$1/next"
}

# needs <work> <text> <file>: the previous release has the hook a run needs. One without it would
# test something else and pass.
needs() {
	grep -qF -- "$2" "$1/previous/$3" 2>/dev/null || {
		echo "::error::$previous_ref has no $2 in $3" >&2
		return 1
	}
}

# build <tree> <version> <out>: the server, its interrupt build (also as <out>/interrupt/bronzeward)
# and the command line of <tree>, all answering <version>.
build() {
	local api=github.com/ginsys/bronzeward/internal/api
	mkdir -p "$3/interrupt"
	(
		cd "$1" || exit
		go build -ldflags "-X $api.version=$2" -o "$3/bronzeward" ./cmd/bronzeward
		go build -tags fixtureinterrupt -ldflags "-X $api.version=$2" -o "$3/bronzeward-interrupt" ./cmd/bronzeward
		go build -ldflags "-X main.version=$2" -o "$3/bronzewardctl" ./cmd/bronzewardctl
	)
	ln -s ../bronzeward-interrupt "$3/interrupt/bronzeward"
}

# The command line tests a run of two releases may skip: TestPackagedVersion needs release archives
# (the packaged-cli job runs it), TestLoginIdentityProvider a real identity provider (the idp job).
allowed_skips='^(TestPackagedVersion|TestLoginIdentityProvider)(/|$)'
# On a host without gnome-keyring these skip too. The CI job requires the keyring
# (BW_REQUIRE_KEYRING=1), and there they are not allowed to.
keyring_skips='^TestLogin/(no_secret_service|activatable_secret_service|system_credential_store)(/|$)'

# check_tests <go test -v log> <test>...: each named test passed, and nothing was skipped outside
# the lists above.
check_tests() {
	local log=$1 name skipped unlisted allowed=$allowed_skips
	[ "${BW_REQUIRE_KEYRING:-}" = 1 ] || allowed="$allowed|$keyring_skips"
	shift
	for name in "$@"; do
		grep -qE -- "^--- PASS: $name " "$log" || {
			echo "::error::$name did not pass" >&2
			return 1
		}
	done
	# Anywhere on the line: output without a final newline puts a skip behind its own text.
	skipped=$(sed -nE 's/.*--- SKIP: ([^ ]+) .*/\1/p' "$log")
	unlisted=
	# A pattern that does not compile matches nothing, so every skip stays unlisted.
	while IFS= read -r name; do
		[ -z "$name" ] || [[ $name =~ $allowed ]] || unlisted="$unlisted $name"
	done <<<"$skipped"
	if [ -n "$unlisted" ]; then
		echo "::error::skipped and not in the list:$unlisted" >&2
		return 1
	fi
	echo "passed: $(grep -cE -- '^ *--- PASS: ' "$log"); skipped, as listed: ${skipped//$'\n'/ }"
}

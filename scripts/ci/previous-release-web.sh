#!/usr/bin/env bash
# Evidence 2 of persistence-api.md §11 for the web console (ginsys/bronzeward#1598): the previous
# release's console against the next release's server, then the next release's console (HEAD's)
# against the previous release's server, each on databases the next release migrated
# (web/e2e/auth/two-releases.e2e.ts). Run under mise, after mise run dev-db, dev-bao and dev-idp, as
# mise run browser-auth is; BW_BROWSERS as there.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
repo=$PWD
# shellcheck source=scripts/ci/two-releases.sh
. scripts/ci/two-releases.sh
# shellcheck source=scripts/dev/instance.sh
. scripts/dev/instance.sh
[ -f "$BW_DEV_IDP_DIR/idp.env" ] || {
	echo "previous-release-web: no $BW_DEV_IDP_DIR/idp.env; run ${BW_DEV_PFX}mise run dev-idp first" >&2
	exit 1
}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

releases "$work"
needs "$work" BW_SERVE_DIR web/e2e/children.ts
needs "$work" BW_EXPECT_SCHEMA_VERSION web/e2e/auth.conf.ts
needs "$work" BW_EXPECT_CLIENT_VERSION web/e2e/two-releases.ts
build "$work/previous" "$previous_version" "$work/bin/previous"
build "$work/next" "$next_version" "$work/bin/next"
migrations=("$work"/next/internal/migrate/migrations/*.sql)
schema=${#migrations[@]}

# The previous release's tree runs its own browser cases, with this run's identity provider.
mkdir -p "$work/previous/$(dirname "$BW_DEV_IDP_DIR")"
cp -a "$BW_DEV_IDP_DIR" "$work/previous/$BW_DEV_IDP_DIR"
export MISE_TRUSTED_CONFIG_PATHS=${MISE_TRUSTED_CONFIG_PATHS:+$MISE_TRUSTED_CONFIG_PATHS:}$work

# console <tree> <server's directory> <console's version> <server's version>: the two-release cases
# with <tree>'s console and cases against that server.
console() {
	echo "two releases: console $3 against server $4, schema version $schema"
	(
		cd "$1"
		BW_VERSION=$3 BW_SERVE_DIR=$2 BW_MIGRATE_DIR=$work/bin/next BW_SPECS=two-releases \
			BW_EXPECT_CLIENT_VERSION=$3 BW_EXPECT_SERVER_VERSION=$4 BW_EXPECT_SCHEMA_VERSION=$schema \
			mise run browser-auth
	)
	node "$repo/web/e2e/two-releases.ts" "$1/web/e2e/out/console.log" "$3" "$4"
}

console "$work/previous" "$work/bin/next" "$previous_version" "$next_version"
console "$repo" "$work/bin/previous" "$next_version" "$previous_version"

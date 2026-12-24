#!/usr/bin/env bash
# The command line contexts: one per person, by the contexts page ("--from"), and one without
# the audience scope as the control. The sign-ins themselves are device flows, approved in the browser.
set -euo pipefail
. "$(dirname "$0")/env.sh"
. "$W/idp.env"
: "${project:?}" "${cli_client:?}"

add() { # <person> <context arguments>...
	local person=$1
	shift
	bash "$L/ctl.sh" "$person" context add lab "$@" --certificate-authority /ctl/ca.crt \
		--oidc-certificate-authority /ctl/ca.crt --oidc-token-file "/ctl/$person/token.json"
}
add h-none --from "https://$app_host"
add h-recovery --from "https://$app_host"
add h-viewer --from "https://$app_host"
# The same person's context with the audience but without the scope that puts it into the token.
add no-scope --server "https://$app_host" --issuer "$issuer" --client-id "$cli_client" --audience "$project"
for p in h-none h-recovery no-scope; do
	echo "== $p"
	cat "$W/ctl/$p/config/bronzeward/config.yaml"
done | tee "$ev/contexts.txt"

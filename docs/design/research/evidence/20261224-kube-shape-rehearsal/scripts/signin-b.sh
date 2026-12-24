#!/usr/bin/env bash
# No groups action, first half: no groups action at all. A person signs in and has no role, then gets
# admin by grant-admin. The grant to another person in the console follows by hand.
set -euo pipefail
. "$(dirname "$0")/env.sh"
. "$L/idp-api.sh"
ctl() { bash "$L/ctl.sh" "$@"; }
uid_of() { awk -v p="$1" '$1 == p {print $2}' "$W/idp/users"; }

say "(b) the groups action removed"
api PUT /v2/actions/executions '{"condition":{"function":{"name":"preaccesstoken"}},"targets":[]}' >/dev/null
docker stop "$name-idpgroups" >/dev/null
api POST /v2/actions/executions/search '{}' | jq -c 'del(.pagination)' | tee "$ev/b-executions.json"

say "(b) two people sign in"
bash "$L/device.sh" h-viewer
bash "$L/device.sh" h-none
for p in h-viewer h-none; do
	if ctl "$p" whoami >"$ev/b-norole-$p.txt" 2>&1; then die "$p has a role without a groups action"; fi
	cat "$ev/b-norole-$p.txt"
done

say "(b) console, no role"
node "$L/cdp.mjs" forget
bash "$L/signin.sh" h-viewer "https://$app_host/" >/dev/null
sleep 5
node "$L/cdp.mjs" text | tee "$ev/b-console-norole.txt"
node "$L/cdp.mjs" shot "$ev/b-console-norole.png"

say "(b) grant-admin for h-viewer"
sub=$(uid_of h-viewer)
k -n "$ns" exec deploy/bronzeward -c server -- /bronzeward grant-admin -config /etc/bronzeward/bronzeward.yaml \
	-subject "$sub" -reason "rehearsal: first admin without a groups action" -operator "$sub" 2>&1 |
	tee "$ev/b-grant-admin.txt"
ctl h-viewer whoami | tee "$ev/b-whoami-admin.txt"
echo "h-none subject: $(uid_of h-none)"
ok "(b) first half"

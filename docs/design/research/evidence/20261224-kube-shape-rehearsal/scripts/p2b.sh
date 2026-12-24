#!/usr/bin/env bash
# The last control of the route. Cilium 1.20.5 did not reconcile the Gateway on the namespace's label alone
# (p2.sh: still 200 after two minutes), so the Gateway is annotated to make it look again.
set -euo pipefail
. "$(dirname "$0")/env.sh"
url=https://$app_host/
code() { curl_lab -o /dev/null -w '%{http_code}' --max-time 10 "$url" 2>/dev/null || true; }
wait_for() { # <200 or other>
	local c
	for _ in $(seq 40); do
		c=$(code)
		if [ "$1" = 200 ]; then [ "$c" = 200 ] && break; else [ "$c" != 200 ] && break; fi
		sleep 3
	done
	echo "$url -> $c"
	if [ "$1" = 200 ]; then [ "$c" = 200 ]; else [ "$c" != 200 ]; fi
}
touch_gateway() { k -n gateway annotate gateway public "rehearsal/touch=$(date +%s%N)" --overwrite; }

say "control: a namespace the gateway does not admit"
k label namespace "$ns" routes-
touch_gateway
wait_for other || die "still 200 from an unadmitted namespace"
k -n "$ns" get httproute bronzeward -o json | jq '.status.parents[].conditions[] | {type, status, reason}' |
	tee "$ev/route-unadmitted.json"
k label namespace "$ns" routes=public
touch_gateway
wait_for 200 || die "no 200 again once admitted"
ok "part 2"

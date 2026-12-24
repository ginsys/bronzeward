#!/usr/bin/env bash
# The audience control, from the server's side: the identity provider adds the project to every
# token of its own clients, so the server is told to expect another audience, the same signed-in
# person is refused, and the right value is put back. h-recovery must be signed in.
set -euo pipefail
. "$(dirname "$0")/env.sh"
. "$W/idp.env"
: "${project:?}"
ctl() { bash "$L/ctl.sh" h-recovery "$@"; }
audience() {
	k -n "$ns" patch resourcesetinputprovider bronzeward --type=merge \
		-p "{\"spec\":{\"defaultValues\":{\"oidc\":{\"audience\":\"$1\"}}}}"
}
serves() { # waits until the pod's configuration names the audience and the rollout is done
	for _ in $(seq 60); do
		k -n "$ns" exec deploy/bronzeward -c server -- /bronzeward version >/dev/null 2>&1 || true
		k -n "$ns" get configmap -o json | jq -e --arg a "$1" \
			'[.items[].data // {} | .[] | select(contains($a))] | length > 0' >/dev/null && break
		sleep 5
	done
	sleep 10
	k -n "$ns" rollout status deployment/bronzeward --timeout=300s
}

say "control: the server expects another audience"
ctl whoami >/dev/null || die "not accepted before the change"
audience 999999999999999999
serves 999999999999999999
if ctl whoami >"$ev/whoami-wrong-audience.txt" 2>&1; then die "accepted a token for another audience"; fi
cat "$ev/whoami-wrong-audience.txt"

say "the right audience again"
audience "$project"
for _ in $(seq 60); do
	ctl whoami >/dev/null 2>&1 && break
	sleep 5
done
ctl whoami | tee "$ev/whoami-right-audience.txt"
ok "a token for another audience is refused, the right one accepted"

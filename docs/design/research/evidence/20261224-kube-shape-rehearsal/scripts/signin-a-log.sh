#!/usr/bin/env bash
# The provider's default token lifetime: the server's own log line for the refusal, at 15m again; then 12h back.
set -euo pipefail
. "$(dirname "$0")/env.sh"
ctl() { bash "$L/ctl.sh" h-recovery "$@"; }
set_to() { # <lifetime>
	k -n "$ns" patch resourcesetinputprovider bronzeward --type=merge \
		-p "{\"spec\":{\"defaultValues\":{\"oidc\":{\"maxTokenLifetime\":\"$1\"}}}}"
}
running() { k -n "$ns" get pods -l app.kubernetes.io/name=bronzeward -o jsonpath='{.items[*].metadata.name}'; }
rolled() { # <pod names before>
	for _ in $(seq 60); do
		[ "$(running)" != "$1" ] && break
		sleep 2
	done
	k -n "$ns" rollout status deployment/bronzeward --timeout=300s
}
before=$(running)
set_to 15m
rolled "$before"
for _ in $(seq 20); do
	out=$(ctl whoami 2>&1) || true
	case $out in *401*) break ;; esac
	sleep 3
done
echo "$out"
k -n "$ns" logs -l app.kubernetes.io/name=bronzeward -c server --tail=40 | grep unauthenticated | tee "$ev/a-server-log.txt"
before=$(running)
set_to 12h
rolled "$before"
ok "(a) server's line read; 12h again"

#!/usr/bin/env bash
# The provider's default token lifetime: ZITADEL's default 12 h token lifetimes against Bronzeward's default
# maxTokenLifetime (15 m): what the person sees in the CLI and the console; then maxTokenLifetime 12h.
set -euo pipefail
. "$(dirname "$0")/env.sh"
. "$L/idp-api.sh"
ctl() { bash "$L/ctl.sh" h-recovery "$@"; }
console() { # <file name>
	node "$L/cdp.mjs" forget
	bash "$L/signin.sh" h-recovery "https://$app_host/" >"$ev/$1.txt"
	sleep 5
	node "$L/cdp.mjs" text >"$ev/$1.txt"
	node "$L/cdp.mjs" shot "$ev/$1.png"
	cat "$ev/$1.txt"
}

say "(a) the provider's default lifetimes"
api PUT /admin/v1/settings/oidc \
	'{"accessTokenLifetime":"43200s","idTokenLifetime":"43200s","refreshTokenIdleExpiration":"2592000s","refreshTokenExpiration":"7776000s"}' >/dev/null
api GET /admin/v1/settings/oidc | jq -c '.settings | del(.details)' | tee "$ev/a-provider-lifetimes.json"

say "(a) command line, default maxTokenLifetime"
bash "$L/device.sh" h-recovery
if ctl whoami >"$ev/a-cli-refused.txt" 2>&1; then die "a 12 h token was accepted at the default"; fi
cat "$ev/a-cli-refused.txt"

say "(a) console, default maxTokenLifetime"
console a-console-refused

say "(a) oidc.maxTokenLifetime: 12h"
k -n "$ns" patch resourcesetinputprovider bronzeward --type=merge \
	-p '{"spec":{"defaultValues":{"oidc":{"maxTokenLifetime":"12h"}}}}'
for _ in $(seq 60); do
	k -n "$ns" get configmap -o json | jq -e '[.items[].data // {} | .[] | select(contains("maxTokenLifetime"))] | length > 0' >/dev/null && break
	sleep 5
done
sleep 10
k -n "$ns" rollout status deployment/bronzeward --timeout=300s
for _ in $(seq 30); do
	ctl whoami >/dev/null 2>&1 && break
	sleep 3
done
ctl whoami | tee "$ev/a-cli-accepted.txt"
console a-console-accepted
ok "(a) read"

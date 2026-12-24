#!/usr/bin/env bash
# Roles: a person with no role is refused an admin call; grant-admin in the server's pod makes that
# person the first admin, and the same call then succeeds. h-none must be signed in.
set -euo pipefail
. "$(dirname "$0")/env.sh"
ctl() { bash "$L/ctl.sh" h-none "$@"; }
sub=$(awk '$1 == "h-none" {print $2}' "$W/idp/users")

say "control: no role, no admin call"
if ctl grant list >"$ev/grant-list-before.txt" 2>&1; then die "a person with no role listed the grants"; fi
cat "$ev/grant-list-before.txt"

say "grant-admin in the server's pod"
k -n "$ns" exec deploy/bronzeward -c server -- /bronzeward grant-admin -config /etc/bronzeward/bronzeward.yaml \
	-subject "$sub" -reason "rehearsal: first admin" -operator "$sub" 2>&1 | tee "$ev/grant-admin.txt"

say "the same call"
ctl grant list | tee "$ev/grant-list-after.txt"
ctl whoami | tee "$ev/whoami-h-none.txt"
ok "no role refused; admin after grant-admin"

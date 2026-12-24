#!/usr/bin/env bash
# One person's device sign-in from start to end: bronzewardctl waits, the headless browser signs the
# person in and presses Allow. device.sh <person>. Needs chrome.sh running and the person's context.
set -euo pipefail
. "$(dirname "$0")/env.sh"
person=$1
out=$ev/login-$person.txt
bash "$L/ctl.sh" "$person" login --device >"$out" 2>&1 &
login=$!
code=
for _ in $(seq 60); do
	code=$(sed -n 's/.*enter the code \([A-Z-]*\)\..*/\1/p' "$out")
	[ -n "$code" ] && break
	sleep 1
done
[ -n "$code" ] || die "no device code: $(cat "$out")"
node "$L/cdp.mjs" forget
bash "$L/signin.sh" "$person" "$issuer/device?user_code=$code" >/dev/null
node "$L/cdp.mjs" eval "Array.from(document.querySelectorAll('button')).find(e => e.textContent.trim() === 'Allow').click()" >/dev/null
rc=0
wait "$login" || rc=$?
cat "$out"
echo "login exit code $rc"

#!/usr/bin/env bash
# No groups action: the grant form filled for h-none (viewer, the whole installation) and sent.
set -euo pipefail
. "$(dirname "$0")/env.sh"
sub=$(awk '$1 == "h-none" {print $2}' "$W/idp/users")
node "$L/cdp.mjs" type 'input[name=subject]' "=$sub"
node "$L/cdp.mjs" eval "(() => { const s = document.querySelector('select[name=role]'); s.value = 'viewer'; s.dispatchEvent(new Event('input', {bubbles: true})); s.dispatchEvent(new Event('change', {bubbles: true})); const r = document.querySelector('input[name=scope][value=installation]'); if (!r.checked) r.click(); })()" >/dev/null
node "$L/cdp.mjs" type 'input[name=reason]' "=rehearsal: granted in the console"
sleep 2
node "$L/cdp.mjs" text
node "$L/cdp.mjs" click 'button[type=submit]'
node "$L/cdp.mjs" text

#!/usr/bin/env bash
# No groups action, second half: the first admin opens the console's Grants page.
set -euo pipefail
. "$(dirname "$0")/env.sh"
node "$L/cdp.mjs" forget
bash "$L/signin.sh" h-viewer "https://$app_host/" >/dev/null
sleep 5
node "$L/cdp.mjs" eval "[...document.querySelectorAll('a')].find(e => e.textContent.trim() === 'Grants').click()" >/dev/null
sleep 3
node "$L/cdp.mjs" eval "[...document.querySelectorAll('button')].find(e => e.textContent.trim() === 'Grant a role').click()" >/dev/null
sleep 3
node "$L/cdp.mjs" text
node "$L/cdp.mjs" eval "[...document.querySelectorAll('input, select, textarea, button')].filter(e => e.offsetParent).map(e => [e.tagName, e.type, e.name, e.id, e.textContent.trim().slice(0, 40)])"

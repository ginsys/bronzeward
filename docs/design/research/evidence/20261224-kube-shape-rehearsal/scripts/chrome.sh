#!/usr/bin/env bash
# A headless Chrome with its own home: it trusts the run's authority and resolves the lab's names.
set -euo pipefail
. "$(dirname "$0")/env.sh"
h=$W/chrome-home
mkdir -p "$h/.pki/nssdb"
certutil -d "sql:$h/.pki/nssdb" -N --empty-password
certutil -d "sql:$h/.pki/nssdb" -A -t C,, -n rehearsal-ca -i "$W/pki/ca.crt"
exec env HOME="$h" timeout 1500 google-chrome --headless=new --password-store=basic --no-first-run \
	--user-data-dir="$h/profile" --remote-debugging-port=19222 \
	--host-resolver-rules="MAP $app_host $app_ip, MAP $idp_host $idp_ip" about:blank

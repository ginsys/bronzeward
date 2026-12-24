#!/usr/bin/env bash
# Signs a synthetic person in on the identity provider's pages, in the headless browser:
# signin.sh <person> <url>. Ends on whatever page follows the password, and prints it.
set -euo pipefail
. "$(dirname "$0")/env.sh"
person=$1
url=$2
c() { node "$L/cdp.mjs" "$@"; }
pw=$W/secrets/idp-password
(umask 077 && printf 'Synthetic-Pass-1!' >"$pw") # the synthetic password idp.sh set
c goto "$url"
c type '#loginName' "=$person"
c click '#submit-button'
c type '#password' "$pw"
c click '#submit-button'
c url
c text

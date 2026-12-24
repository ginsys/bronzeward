#!/usr/bin/env bash
# No groups action: the console's answer kept, and the granted person's own reading.
set -euo pipefail
. "$(dirname "$0")/env.sh"
node "$L/cdp.mjs" shot "$ev/b-console-granted.png"
node "$L/cdp.mjs" text | grep '^Granted:' | tee "$ev/b-console-granted.txt"
bash "$L/ctl.sh" h-none whoami | tee "$ev/b-whoami-granted.txt"

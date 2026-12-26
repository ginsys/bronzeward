#!/bin/bash
# unshare -rn bash range.sh <download dir> <run dir>
# 254 addresses, one machine that answers, the rest silent.
set -euo pipefail
here=$(dirname "$0")
# shellcheck source=lib.sh
. "$here/lib.sh"

vm_start

# A silent address must run into the timeout, not come back at once.
python3 -I -c '
import socket, time
start = time.monotonic()
try:
    socket.create_connection(("10.99.0.7", 50000), timeout=10)
    outcome = "connected"
except OSError as error:
    outcome = type(error).__name__
elapsed = time.monotonic() - start
print(f"10.99.0.7:50000, timeout 10 s: {outcome} after {elapsed:.2f} s")
raise SystemExit(0 if outcome == "TimeoutError" and elapsed > 9 else 1)
' | tee "$EV/silent-address.txt"

# The one machine must answer on its range address before any time counts.
read_call range-answering-address 10.99.0.42 version
rg -q 'exit: 0,' "$EV/range-answering-address.txt"

: > "$EV/range.txt"
for timeout in 0.5 1 2; do
  for width in 16 64 254; do
    for _ in 1 2 3; do
      python3 -I "$here/probe.py" "$timeout" "$width" "$CTL" "$R/talosconfig" | tee -a "$EV/range.txt"
    done
  done
done
vm_stop
echo "done"

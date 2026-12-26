#!/bin/bash
# unshare -rn bash screen.sh <download dir> <run dir>
# Take a picture of the machine's own screen and note the certificate served then.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

# The monitor is how qemu is asked for the screen; it is not a Talos call.
VM+=(-monitor "unix:monitor.sock,server,nowait")
cd "$R" # a socket path has at most 107 bytes, so it is named from here

picture() {
  python3 -I -c '
import socket, sys, time
monitor = socket.socket(socket.AF_UNIX)
monitor.connect(sys.argv[1])
monitor.sendall(f"screendump {sys.argv[2]} -f png\n".encode())
time.sleep(2)
' monitor.sock "$EV/$1.png"
}

vm_start
picture screen-first-answer
sleep 30
picture screen-30s-later
timeout 20 openssl s_client -connect 127.0.0.1:50000 < /dev/null 2> /dev/null |
  openssl x509 -noout -pubkey | openssl pkey -pubin -outform DER | openssl sha256 -binary | base64 > "$EV/served-fingerprint.txt"
vm_stop
echo "done"

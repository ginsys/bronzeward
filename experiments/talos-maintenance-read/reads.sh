#!/bin/bash
# unshare -rn bash reads.sh <download dir> <run dir>
# Boot one machine without a configuration, run every read, read the certificate
# twice, power the machine off and on, and read it again. Only reads.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

{
  printf '%q ' "${VM[@]}" | clean
  printf '\n'
} > "$EV/vm-command.txt"

vm_start

read_call version 127.0.0.1 version
read_call rd 127.0.0.1 get rd
for r in systeminformation machinestatus hostnamestatus links addresses disks discoveredvolumes \
  systemdisk processors memorymodules securitystate version platformmetadata machineconfig nodeidentity; do
  read_call "get-$r" 127.0.0.1 get "$r" -o yaml
done

# Three states, the same call.
read_call state-without-configuration 127.0.0.1 version
read_call state-nothing-listens 127.0.0.1:50001 version
read_call state-silent-address 10.99.0.7 version

cert() {
  timeout 20 openssl s_client -connect 127.0.0.1:50000 -showcerts < /dev/null > "$R/s_client" 2> "$R/s_client.err" || true
  {
    openssl x509 -in "$R/s_client" -noout -subject -issuer -dates -serial -fingerprint -sha256 \
      -ext "subjectAltName,basicConstraints,extendedKeyUsage"
    printf 'certificates sent by the server: %s\n' "$(rg -c 'BEGIN CERTIFICATE' "$R/s_client")"
    printf 'public key fingerprint (sha256 of SubjectPublicKeyInfo, base64): '
    openssl x509 -in "$R/s_client" -noout -pubkey | openssl pkey -pubin -outform DER | openssl sha256 -binary | base64
  } > "$EV/$1.txt"
}
# What the machine wrote in its own log about that certificate (a person sees it on the console).
log_lines() {
  read_call dmesg 127.0.0.1 dmesg
  rg 'certificate issued|machine is reachable at|apply-config|node fingerprint check|exit: |^\$' "$EV/dmesg.txt" > "$EV/$1.txt"
  rm "$EV/dmesg.txt"
}
cert cert-1
log_lines log-fingerprint
sleep 5
cert cert-2
vm_stop
vm_start
cert cert-3-after-power-off
log_lines log-fingerprint-after-power-off
vm_stop
echo "done"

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
resources=(systeminformation machinestatus hostnamestatus links addresses disks discoveredvolumes
  systemdisk processors memorymodules securitystate version platformmetadata identities)
# An empty or refused answer counts only for a name the machine has: a plural or an alias in its own list.
for r in "${resources[@]}" machineconfig; do
  rg -q "ResourceDefinition +($r\.|\S+ +\S+ .*\b$r\b)" "$EV/rd.txt" || {
    echo "$r: not a registered resource, stopping" >&2
    exit 1
  }
done
for r in "${resources[@]}"; do
  read_call "get-$r" 127.0.0.1 get "$r" -o yaml
done
# These three answer with nothing: the saved file is the command and the exit line.
for r in hostnamestatus systemdisk identities; do
  if [ "$(wc -l < "$EV/get-$r.txt")" -ne 2 ]; then
    echo "get-$r: expected no answer, stopping" >&2
    exit 1
  fi
done
# This one is refused.
WANT=1 read_call get-machineconfig 127.0.0.1 get machineconfig -o yaml
expect get-machineconfig 'code = PermissionDenied'
expect version 'NODE:'
expect get-machinestatus 'stage: maintenance'
for value in MADEUP-SN-279 Madeup-Maker Madeup-Model-279 27900000-0000-4000-8000-000000000279; do
  expect get-systeminformation "$value"
done
expect get-platformmetadata 'platform: metal'
expect get-version 'version: v1.1'
expect get-links 52:54:00:27:90:01
expect get-links 52:54:00:27:90:02
expect get-addresses 'address: 10.0.2.15/24'
expect get-addresses 'address: 10.0.3.15/24'
expect get-disks ata-MADEUP-DISK_MADEUP-DISK-A
expect get-disks ata-MADEUP-DISK_MADEUP-DISK-B
expect get-discoveredvolumes 'dev_path: /dev/sda'
expect get-processors 'coreCount: 2'
expect get-memorymodules 'sizeMiB: 2048'
expect get-securitystate 'secureBoot: false'

# Three states, the same call.
read_call state-without-configuration 127.0.0.1 version
WANT=1 read_call state-nothing-listens 127.0.0.1:50001 version
expect state-nothing-listens 'connection refused'
WANT=1 read_call state-silent-address 10.99.0.7 version
expect state-silent-address 'i/o timeout'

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
served() { sed -n 's/^public key fingerprint.*: //p' "$EV/$1.txt"; }
# The last certificate the log names is the one served.
logged() { sed -n 's/.*certificate issued.*"fingerprint": "\([^"]*\)".*/\1/p' "$EV/$1.txt" | tail -n 1; }
same() {
  if [ -z "$1" ] || [ "$1" != "$2" ]; then
    echo "$3: '$1' and '$2' differ, stopping" >&2
    exit 1
  fi
}

cert cert-1
log_lines log-fingerprint
same "$(served cert-1)" "$(logged log-fingerprint)" "served and logged"
sleep 5
cert cert-2
same "$(served cert-1)" "$(served cert-2)" "two reads"
vm_stop
vm_start
cert cert-3-after-power-off
log_lines log-fingerprint-after-power-off
same "$(served cert-3-after-power-off)" "$(logged log-fingerprint-after-power-off)" "served and logged"
if [ "$(served cert-1)" = "$(served cert-3-after-power-off)" ]; then
  echo "the same certificate after a power off, stopping" >&2
  exit 1
fi
vm_stop
echo "done"

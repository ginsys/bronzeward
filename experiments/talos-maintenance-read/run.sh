#!/bin/bash
# run.sh <directory filled by fetch.sh>
# Every run of the record, then the saved output in evidence/. About ten minutes.
set -euo pipefail
here=$(dirname "$(realpath "$0")")
W=$(realpath "$1")
for v in v1.14.9 v1.15.0; do
  [ -f "$W/dl-$v/metal-amd64.iso" ] || {
    echo "no $v download in $W, stopping" >&2
    exit 1
  }
done
# A new directory each time; nothing that was there before is removed.
runs=$(mktemp -d "$W/runs.XXXXXX")

for v in v1.14.9 v1.15.0; do
  unshare -rn bash "$here/reads.sh" "$W/dl-$v" "$runs/reads-$v"
  DISK_SET=nvme-scsi unshare -rn bash "$here/disks.sh" "$W/dl-$v" "$runs/disks-$v"
done
unshare -rn bash "$here/range.sh" "$W/dl-v1.15.0" "$runs/range-v1.15.0"

# One file per run; trailing blanks are cut, nothing else. Everything is put
# together here and moved into evidence/ only when every run has succeeded.
new=$runs/evidence
mkdir "$new"
collect() {
  local out=$new/$1.txt dir=$runs/$1/out name gap=''
  shift
  for name in "$@"; do
    printf '%s### %s\n' "$gap" "$name"
    sed 's/[[:blank:]]*$//' "$dir/$name.txt"
    gap=$'\n'
  done > "$out"
}
for v in v1.14.9 v1.15.0; do
  collect "reads-$v" vm-command version state-without-configuration state-nothing-listens state-silent-address \
    get-machinestatus get-systeminformation get-platformmetadata get-hostnamestatus get-version \
    get-links get-addresses get-disks get-discoveredvolumes get-systemdisk get-processors get-memorymodules \
    get-securitystate get-identities get-machineconfig rd \
    cert-1 log-fingerprint cert-2 cert-3-after-power-off log-fingerprint-after-power-off
  collect "disks-$v" vm-command version get-disks-table get-disks
done
collect range-v1.15.0 silent-address range-answering-address range

# The screen pictures, in 16 colours to keep them small.
for v in v1.14.9 v1.15.0; do
  unshare -rn bash "$here/screen.sh" "$W/dl-$v" "$runs/screen-$v"
  for p in screen-first-answer screen-30s-later; do
    magick "$runs/screen-$v/out/$p.png" -strip -colors 16 "$new/$p-$v.png"
  done
  cp "$runs/screen-$v/out/served-fingerprint.txt" "$new/screen-served-fingerprint-$v.txt"
  # The whole serial console of that boot, without the screen control codes.
  sed 's/\x1b\[[0-9;=]*[A-Za-z]//g; s/\r//g; s/[[:blank:]]*$//' "$runs/screen-$v/console.log" \
    > "$new/console-$v.txt"
done

mkdir -p "$here/evidence"
mv "$new"/* "$here/evidence/"

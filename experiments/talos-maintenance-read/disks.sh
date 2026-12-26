#!/bin/bash
# DISK_SET=nvme-scsi unshare -rn bash disks.sh <download dir> <run dir>
# Boot with two NVMe and two SCSI disks and read what the machine says of them.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

{
  printf '%q ' "${VM[@]}" | clean
  printf '\n'
} > "$EV/vm-command.txt"

vm_start
read_call version 127.0.0.1 version
read_call get-disks-table 127.0.0.1 get disks
read_call get-disks 127.0.0.1 get disks -o yaml
for serial in NVME-A NVME-B SCSI-A SCSI-B; do
  expect get-disks "MADEUP-$serial"
done
vm_stop
echo "done"

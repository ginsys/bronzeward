# shellcheck shell=bash
# Shared parts. Source it from a script that runs inside `unshare -rn`, with:
#   $1 = directory holding metal-amd64.iso and talosctl-linux-amd64 of one Talos version
#   $2 = a run directory that does not exist yet (disks, firmware variables, saved output)

# Refuse to run anywhere but a new network: `unshare -rn` gives one loopback, down, with no address.
if [ "$(ip -o link show | wc -l)" -ne 1 ] || [ -n "$(ip -o addr show)" ]; then
  echo "not in an empty network namespace, stopping" >&2
  exit 1
fi

DL=$(realpath "$1")
CTL=$DL/talosctl-linux-amd64
if [ ! -f "$DL/metal-amd64.iso" ] || [ ! -x "$CTL" ]; then
  echo "no image or client in $DL, stopping" >&2
  exit 1
fi
# A new directory, so that no file of an earlier run (a process id above all) is read here.
mkdir -p "$(dirname "$2")"
mkdir "$2"
R=$(realpath "$2")
EV=$R/out
mkdir "$EV"
: > "$R/talosconfig"

ip link set lo up
ip link add d0 type dummy
ip addr add 10.99.0.42/24 dev d0
ip link set d0 up

VM=(qemu-system-x86_64 -machine "q35,accel=kvm" -cpu Nehalem -m 2048 -smp 2 -display none -monitor none
  -serial "file:$R/console.log" -daemonize -pidfile "$R/qemu.pid"
  -drive "if=pflash,format=raw,unit=0,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd"
  -drive "if=pflash,format=raw,unit=1,file=$R/vars.fd"
  -cdrom "$DL/metal-amd64.iso"
  -smbios "type=1,manufacturer=Madeup-Maker,product=Madeup-Model-279,serial=MADEUP-SN-279,uuid=27900000-0000-4000-8000-000000000279"
  -netdev "user,id=n0,hostfwd=tcp:127.0.0.1:50000-10.0.2.15:50000,hostfwd=tcp:10.99.0.42:50000-10.0.2.15:50000"
  -device "virtio-net-pci,netdev=n0,mac=52:54:00:27:90:01"
  -netdev "user,id=n1,restrict=on,net=10.0.3.0/24"
  -device "virtio-net-pci,netdev=n1,mac=52:54:00:27:90:02")

# Two equal disks of each kind asked for: SATA by default, or NVMe and SCSI.
disk() { VM+=(-drive "if=none,id=$1,format=qcow2,file=$R/$1.qcow2" -device "$2"); DISKS+=("$1"); }
DISKS=()
case ${DISK_SET:-sata} in
  sata)
    disk a "ide-hd,drive=a,bus=ide.0,model=MADEUP-DISK,serial=MADEUP-DISK-A"
    disk b "ide-hd,drive=b,bus=ide.1,model=MADEUP-DISK,serial=MADEUP-DISK-B"
    ;;
  nvme-scsi)
    disk n1 "nvme,drive=n1,serial=MADEUP-NVME-A"
    disk n2 "nvme,drive=n2,serial=MADEUP-NVME-B"
    VM+=(-device "virtio-scsi-pci,id=scsi0")
    disk s1 "scsi-hd,drive=s1,bus=scsi0.0,vendor=MADEUP,product=MADEUP-DISK,serial=MADEUP-SCSI-A"
    disk s2 "scsi-hd,drive=s2,bus=scsi0.0,vendor=MADEUP,product=MADEUP-DISK,serial=MADEUP-SCSI-B"
    ;;
  *)
    echo "unknown DISK_SET" >&2
    exit 1
    ;;
esac

# clean: take the run directory's host path out of saved text
clean() { sed "s|$R|\$R|g; s|$DL|\$DL|g"; }

# save NAME CMD...: run one command, keep the command, its whole answer and its exit code.
# The exit code must be $WANT (0 unless set), so a lost observation stops the run.
save() {
  local name=$1 rc start ns
  shift
  start=$(date +%s%N)
  rc=0
  timeout 60 "$@" > "$R/answer" 2>&1 || rc=$?
  ns=$(($(date +%s%N) - start))
  {
    printf '$'
    printf ' %s' "${@/#$CTL/talosctl}"
    printf '\n'
    cat "$R/answer"
    printf 'exit: %s, seconds: %d.%03d\n' "$rc" $((ns / 1000000000)) $((ns / 1000000 % 1000))
  } | clean > "$EV/$name.txt"
  echo "$name: exit $rc"
  if [ "$rc" -ne "${WANT:-0}" ]; then
    echo "$name: expected exit ${WANT:-0}, stopping" >&2
    exit 1
  fi
}

# expect NAME TEXT: the saved answer holds this text, or the run stops
expect() {
  rg -qF -- "$2" "$EV/$1.txt" || {
    echo "$1: no '$2' in the answer, stopping" >&2
    exit 1
  }
}

# read_call NAME NODE ARGS...: one read over the maintenance connection
read_call() {
  local name=$1 node=$2
  shift 2
  save "$name" "$CTL" --talosconfig "$R/talosconfig" --nodes "$node" "$@" --insecure
}

vm_start() {
  local d
  for d in "${DISKS[@]}"; do
    [ -f "$R/$d.qcow2" ] || qemu-img create -q -f qcow2 "$R/$d.qcow2" 8G
  done
  [ -f "$R/vars.fd" ] || cp /usr/share/OVMF/OVMF_VARS_4M.fd "$R/vars.fd"
  "${VM[@]}"
  local begin=$SECONDS
  until timeout 5 "$CTL" --talosconfig "$R/talosconfig" --nodes 127.0.0.1 version --insecure > "$R/wait.log" 2>&1; do
    if [ $((SECONDS - begin)) -gt 240 ]; then
      echo "no answer after 240 s; last:" >&2
      cat "$R/wait.log" >&2
      return 1
    fi
    sleep 3
  done
  echo "machine answers after $((SECONDS - begin)) s"
}

vm_stop() {
  [ -f "$R/qemu.pid" ] || return 0
  local pid
  pid=$(cat "$R/qemu.pid")
  # Signal the number only while it still is the machine of this run directory.
  if rg -qaF -- "$R/qemu.pid" "/proc/$pid/cmdline" 2> /dev/null; then
    kill "$pid"
  else
    rm -f "$R/qemu.pid"
    return 0
  fi
  while kill -0 "$pid" 2> /dev/null; do sleep 1; done
  rm -f "$R/qemu.pid"
}
trap vm_stop EXIT

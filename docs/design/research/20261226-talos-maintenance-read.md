# What a Talos machine without a configuration tells

26 December 2026. Record for [ginsys/bronzeward#1711](https://github.com/ginsys/bronzeward/issues/1711).
Talos v1.14.9 and v1.15.0, each on a disposable virtual machine, with its own `talosctl`. Only reads. Nothing in
Bronzeward was built or changed. Commands and whole answers are in
[the experiment](https://github.com/ginsys/bronzeward/tree/main/experiments/talos-maintenance-read).

## In plain words

1. Yes: without any certificate, such a machine tells its serial number, model, ID, cards, addresses and disks.
2. It also tells its Talos version, and that it is in maintenance: it has no configuration yet.
3. One catch: v1.14.9 leaves the disk serial field empty for SATA and SCSI disks. A disk link still holds it.
4. A machine, a closed port and a silent address each answer differently.
5. Reading 254 addresses took under half a minute, except with a 2 s wait and 16 at once (32 s).
6. The machine makes its own certificate, and another one after a power off.
7. A false machine can copy every value above. Compare the certificate's fingerprint with the machine's screen.
8. In our runs the screen had scrolled it away half a minute later. The screen's summary shows no serial number.

## What the "New cluster" page wants to show

Every call below is `talosctl ... --insecure`, which sends no client certificate. The values in the last
column are ones we gave the virtual machine, or ones it answered.

| What to show | v1.14.9 | v1.15.0 | Call | The answer |
|---|---|---|---|---|
| Serial number | yes | yes | `get systeminformation` | `MADEUP-SN-279`, as set |
| Maker and model | yes | yes | the same | `Madeup-Maker`, `Madeup-Model-279`, as set |
| Machine's own ID | yes | yes | the same | `27900000-0000-4000-8000-000000000279`, as set |
| Network cards, hardware addresses | yes | yes | `get links` | `52:54:00:27:90:01` and `…:02`, as set |
| Addresses in use | yes | yes | `get addresses` | `10.0.2.15/24`, `10.0.3.15/24`, IPv6 |
| Disk size and type | yes | yes | `get disks` | `8589934592` (8 GiB, as set), `sata`, `nvme` |
| Disk serial field | NVMe only | yes | `get disks` | see "Two equal disks" |
| Disk bus path and links | yes | yes | `get disks` | `bus_path`, `/dev/disk/by-id/…` |
| Talos version | yes | yes | `version` | `Tag: v1.14.9`, `Tag: v1.15.0` |
| That it has no configuration | yes | yes | `get machinestatus` | `stage: maintenance` |
| Host name | empty | empty | `get hostnamestatus` | nothing |
| Installed system disk | empty | empty | `get systemdisk` | nothing (none is installed) |
| Talos node identity | empty | empty | `get identities` | nothing (the ID above is the one to use) |
| Its configuration | no | no | `get machineconfig` | refused |

The empty and refused answers, whole, the same on both versions:

```text
get hostnamestatus   (no output, exit 0)
get systemdisk       (no output, exit 0)
get identities       (no output, exit 0)
get machineconfig    error listing resources on node 127.0.0.1: rpc error: code = PermissionDenied desc = not authorized
```

In place of a host name a person can compare the serial number or a hardware address.

The page has to drop two kinds of entry. `get links` also lists virtual links (`bond0`, `dummy0`, tunnels,
`lo`); in our runs only the two real cards had a `busPath`. `get disks` also lists a `loop0` image and the
boot DVD (`cdrom: true`).

## Two equal disks

Two disks of one size and model, in three kinds (the SCSI kind on an emulated `virtio-scsi` controller):

| Disk | `serial` field, v1.14.9 | `serial` field, v1.15.0 | `wwid` holds the serial | by-id link holds the serial |
|---|---|---|---|---|
| SATA | absent | yes | yes, as text | yes |
| NVMe | yes | yes | yes, hex-coded | yes |
| SCSI | absent | yes | there is no `wwid` | yes |

The pair differs in device name, bus path and links, and in `wwid` and `serial` where present. **One thing was
there in every case and holds the serial: a `/dev/disk/by-id/` link under `symlinks`**, for example
`ata-MADEUP-DISK_MADEUP-DISK-A` or `scsi-0MADEUP_MADEUP-DISK_MADEUP-SCSI-B`. An NVMe disk has three by-id
links; all three hold model and serial, two as text (one ends in `_1`), one hex-coded. The bus path differs, but names the slot, not
the disk. The emulated disks have no world-wide number, which real disks often have.

## Three states next to each other

The same `version` call (v1.14.9; v1.15.0 answers alike):

| State | What the client gets | Time |
|---|---|---|
| Talos without a configuration | the version answer, exit 0 | under 0.1 s |
| A port where nothing listens | `... connect: connection refused`, exit 1 | under 0.1 s |
| An address that does not answer | `... dial tcp 10.99.0.7:50000: i/o timeout`, exit 1 | 20 s |

A machine **with** a configuration was not run. From the source at v1.14.7: its API does not skip the client
certificate ([api_service_config.go](https://github.com/siderolabs/talos/blob/v1.14.7/internal/app/machined/pkg/controllers/runtime/api_service_config.go#L131-L135))
and then asks for mutual TLS
([provider.go](https://github.com/siderolabs/talos/blob/v1.14.7/internal/app/apid/pkg/provider/provider.go#L118-L123)),
so a client without one is expected to fail at the TLS handshake.

Also from the source, not run: on a machine without a configuration, a connection gets the Reader role, unless it comes over
SideroLink ([injector.go](https://github.com/siderolabs/talos/blob/v1.14.7/pkg/grpc/middleware/authz/injector.go#L92-L104)),
and the role table admits that role to sending a configuration and to wiping a disk, with checks left to each handler,
which we did not read
([machined.go](https://github.com/siderolabs/talos/blob/v1.14.7/internal/app/machined/pkg/system/services/machined.go#L55-L129)).

## Reading 254 addresses

One address was the machine, 253 were silent. A single connect to a silent one ran into its 10 s limit, so
silence here is real silence. For each address: TCP connect and TLS handshake, then one `version` read of what
answered. The client was tried with the v1.15.0 machine. Each setting three times, lowest to highest, in seconds:

| Wait per address | 16 at once | 64 at once | 254 at once |
|---|---|---|---|
| 0.5 s | 8.06 to 8.16 | 2.05 to 2.08 | 0.57 |
| 1 s | 16.05 to 16.06 | 4.05 | 1.06 to 1.08 |
| 2 s | 32.07 to 32.13 | 8.06 to 8.15 | 2.07 |

Every setting but one stays under half a minute. A 1 s wait with 64 at once takes about 4 s. Not tried: the
delay of a real network, or a switch that limits bursts. On a real network an absent address may answer "no
route to host" before the wait ends.

## The certificate

- The server sends one certificate: subject `CN=maintenance-service.talos.dev`, an empty issuer name, the
  machine's addresses as names, valid 24 hours.
- Read twice, 5 s apart: the same. After a power off and on: another one, with another key. Both versions.
- One start makes several, while the addresses come up. The machine logs `server certificate issued` with a
  fingerprint each time; **the last one matches the certificate it serves**.
- The fingerprint is SHA-256 of the public key in base64, the form `talosctl apply-config --cert-fingerprint`
  takes ([source](https://github.com/siderolabs/talos/blob/v1.14.7/internal/app/machined/pkg/controllers/runtime/maintenance_service_inform.go#L126-L146)).
- From the v1.14.7 source, not run: a new certificate is also made every 12 hours, half of its 24 hours
  ([api.go](https://github.com/siderolabs/talos/blob/v1.14.7/internal/app/machined/pkg/controllers/secrets/api.go#L466-L541),
  [constant](https://github.com/siderolabs/crypto/blob/v0.6.5/x509/constants.go#L10)).

**What the fingerprint proves.** A matching fingerprint says that the other end holds that certificate's private
key. Read over the network it says nothing about which machine that is: keeping it keeps you talking to the same
end, which can be a false one from the start, and the log line read over the same connection is that end's own
claim. It names the right machine only where a person gets it by another way they trust, the machine's own screen
or its management console.

**Can a person read it there?** On both versions, a picture of the screen taken when the machine first answered
shows the last line. The certificate served half a minute later had that fingerprint
([v1.14.9](https://github.com/ginsys/bronzeward/blob/main/experiments/talos-maintenance-read/evidence/screen-first-answer-v1.14.9.png),
[v1.15.0](https://github.com/ginsys/bronzeward/blob/main/experiments/talos-maintenance-read/evidence/screen-first-answer-v1.15.0.png)).
30 seconds later it had scrolled away
([v1.14.9](https://github.com/ginsys/bronzeward/blob/main/experiments/talos-maintenance-read/evidence/screen-30s-later-v1.14.9.png),
[v1.15.0](https://github.com/ginsys/bronzeward/blob/main/experiments/talos-maintenance-read/evidence/screen-30s-later-v1.15.0.png)),
pushed out by DNS and time errors of our closed network. A network with both was not tried, nor was scrolling
back. The serial console showed firmware and boot menu lines only
([v1.14.9](https://github.com/ginsys/bronzeward/blob/main/experiments/talos-maintenance-read/evidence/console-v1.14.9.txt),
[v1.15.0](https://github.com/ginsys/bronzeward/blob/main/experiments/talos-maintenance-read/evidence/console-v1.15.0.txt)).

**A stale line to avoid.** The help line `talosctl apply-config ... --cert-fingerprint '...'` is printed once,
for the first certificate
([source](https://github.com/siderolabs/talos/blob/v1.14.7/internal/app/machined/pkg/controllers/runtime/maintenance_service_inform.go#L140-L148)),
so on v1.14.9 and v1.15.0 it showed an old fingerprint. No open Talos issue was found
([search of 26 December](https://github.com/ginsys/bronzeward/blob/main/experiments/talos-maintenance-read/evidence/talos-issue-search.txt));
[siderolabs/talos#5613](https://github.com/siderolabs/talos/issues/5613) (closed) is about such lines scrolling away.

## What this means for the "New cluster" page

- Serial number, model, ID, cards, addresses, disks and version can all be shown before any configuration.
- Name a disk by its by-id link. The serial field alone is not enough on v1.14.9.
- The serial number, ID and addresses help a person pick the machine out. They authenticate nothing: every value
  is the answering end's own claim, and a false machine can copy each one.
- To be sure of the other end, take the current fingerprint from the machine's screen or management console and
  require it on the connection that sends the configuration (`--cert-fingerprint`). The isolated network of
  design §8.2 stays needed.
- Do not treat a fingerprint as lasting: a restart makes a new one. A changed one needs a new comparison.

## How it was run

A `qemu` virtual machine per version: UEFI, 2 GiB, the official metal ISO with its checksum checked, a made-up
serial number and model, two 8 GiB disks and two network cards. The disk table adds a boot with two NVMe and two
SCSI disks. Machine, reads and range test all ran inside `unshare -rn`, which has no network of the host.

Reads: `version`; `get` of `rd`, `systeminformation`, `machinestatus`, `hostnamestatus`, `links`, `addresses`,
`disks`, `discoveredvolumes`, `systemdisk`, `processors`, `memorymodules`, `securitystate`, `version`,
`platformmetadata`, `machineconfig`, `identities`; `dmesg`, added during the run for the fingerprint lines. Each
resource name is checked against the machine's own list (`rd`) before an empty or refused answer counts.
The certificate was read with `openssl s_client`; the screen pictures come from `qemu`, not from Talos.

## Not tried

Real hardware (placeholder serial numbers, USB, RAID or SAS controllers), an installed machine with no
configuration, arm64, secure boot, SideroLink, the other tabs of the machine's screen, and whether a disk's links
are the same after a restart.

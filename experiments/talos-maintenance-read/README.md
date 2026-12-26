# What a Talos machine without a configuration tells

The runs behind
[the record of 26 December 2026](https://github.com/ginsys/bronzeward/blob/main/docs/design/research/20261226-talos-maintenance-read.md)
for [ginsys/bronzeward#1711](https://github.com/ginsys/bronzeward/issues/1711). Talos v1.14.9 and v1.15.0 in
`qemu`, with made-up serial numbers. Every call over the Talos API is a read.

## Run it

Needs `qemu` with KVM and OVMF, `unshare` with user namespaces, `openssl`, `rg`, `magick` and `python3`. No
`sudo`. Images and disks go in the directory you name; allow 3 GB.

```bash
bash fetch.sh <new directory>   # images and clients of both versions, checksums checked
bash run.sh <that directory>    # every run, about ten minutes; rewrites evidence/
```

Every run starts `qemu` inside `unshare -rn`: a network with nothing in it but what the script adds, so no
packet can leave the computer. `lib.sh` and `probe.py` refuse to start outside one. Each run takes a new
directory and stops only the machine it started. A run stops at the first answer that is not the expected one,
and then `evidence/` is not rewritten.

| File | What it does |
|---|---|
| `lib.sh` | the virtual machine and the network of one run |
| `reads.sh` | the reads, the three states, the certificate before and after a power off |
| `disks.sh` | two NVMe and two SCSI disks |
| `range.sh`, `probe.py` | 254 addresses, one machine, the rest silent |
| `screen.sh` | pictures of the machine's screen |

`evidence/` holds each command with its whole answer, exit code and time. Trailing blanks are cut, and the run's
own directory is written as `$R`. From `dmesg`, only the lines about the certificate and the help text are kept.

The first network card runs without `restrict=on`: with it the machine did not finish a connection made to an
address other than `127.0.0.1`.

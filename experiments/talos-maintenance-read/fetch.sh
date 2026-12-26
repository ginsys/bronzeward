#!/bin/bash
# fetch.sh <new directory>
# Fetch the two Talos releases and check them against the published checksums.
set -euo pipefail
mkdir -p "$1"
W=$(realpath "$1")
for v in v1.14.9 v1.15.0; do
  d=$W/dl-$v
  mkdir "$d"
  cd "$d"
  for f in sha256sum.txt metal-amd64.iso talosctl-linux-amd64; do
    curl -fsSL -o "$f" "https://github.com/siderolabs/talos/releases/download/$v/$f"
  done
  sha256sum --ignore-missing -c sha256sum.txt
  chmod u+x talosctl-linux-amd64
done

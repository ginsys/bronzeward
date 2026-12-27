#!/usr/bin/env bash
# Runs the experiment in a throwaway copy of HEAD, with the machinery library go.mod pins.
#
# usage: run.sh <empty work directory on disk> [go test -run pattern]
set -euo pipefail

work=${1:?usage: run.sh <empty work directory> [pattern]}
pattern=${2:-^TestPlaces}
here=$(cd "$(dirname "$0")" && pwd)
root=$(git -C "$here" rev-parse --show-toplevel)

mkdir -p "$work"
git -C "$root" archive HEAD | tar -x -C "$work"
for f in "$here"/*_test.go.txt; do
	name=$(basename "$f" _test.go.txt)
	cp "$f" "$work/internal/api/places_${name}_test.go"
done
cp "$here/reveal.go.txt" "$work/internal/compile/places_reveal.go"
cd "$work"
echo "HOST $(nproc) logical CPUs, $(uname -m), load $(cut -d' ' -f1-3 /proc/loadavg)"
go list -m github.com/siderolabs/talos/pkg/machinery
go test ./internal/api -run "$pattern" -count=1 -v

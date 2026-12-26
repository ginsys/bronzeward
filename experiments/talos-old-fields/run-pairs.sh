#!/usr/bin/env bash
# Runs pairs_test.go.txt in a throwaway copy of HEAD, once with the machinery
# library go.mod pins and once with the other version.
#
# usage: run-pairs.sh <empty work directory> <machinery version>...
set -euo pipefail

work=${1:?usage: run-pairs.sh <empty work directory> <machinery version>...}
shift
here=$(cd "$(dirname "$0")" && pwd)
root=$(git -C "$here" rev-parse --show-toplevel)

for v in "$@"; do
	dir=$work/$v
	mkdir -p "$dir"
	git -C "$root" archive HEAD | tar -x -C "$dir"
	cp "$here/pairs_test.go.txt" "$dir/internal/compile/oldfields_test.go"
	(
		cd "$dir"
		go get "github.com/siderolabs/talos/pkg/machinery@$v" >/dev/null 2>&1
		go mod tidy >/dev/null 2>&1
		go test ./internal/compile -run '^TestOldFieldPairs$' -count=1 -v
		mkdir -p internal/oldfields
		cp "$here/fields_test.go.txt" internal/oldfields/fields_test.go
		cp "$here/cases_test.go.txt" internal/oldfields/cases_test.go
		go test ./internal/oldfields -run '^TestOldFields$' -count=1 -v
	)
done

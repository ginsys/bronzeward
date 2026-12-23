#!/usr/bin/env bash
# Prints the previous release: the highest release tag (v0.1.0-alpha.1 or v0.1.0) that HEAD contains
# and is not on, or nothing when there is none. scripts/release/schema.sh and
# scripts/ci/previous-release.sh share it. A shallow checkout hides releases, so it is refused.
# Run from the repository root. With --all, prints every such tag, highest first
# (scripts/release/web-package.sh, which passes over a tag that has no published release).
set -euo pipefail

shallow=$(git rev-parse --is-shallow-repository)
if [ "$shallow" != false ]; then
	echo "::error::this is a shallow checkout, so the previous release cannot be found: check out with fetch-depth: 0" >&2
	exit 1
fi
# The suffixes sort a pre-release before its release, and alpha before beta before rc.
tags=$(git -c versionsort.suffix=-alpha -c versionsort.suffix=-beta -c versionsort.suffix=-rc \
	tag --list 'v*' --merged HEAD --no-contains HEAD --sort=-version:refname)
for tag in $tags; do
	if [[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-(alpha|beta|rc)\.[0-9]+)?$ ]]; then
		echo "$tag"
		[ "${1:-}" = --all ] || break
	fi
done

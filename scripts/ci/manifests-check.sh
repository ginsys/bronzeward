#!/usr/bin/env bash
# Every directory under deploy/kubernetes/ builds with kustomize, and kubeconform -strict accepts what
# it builds against the pinned Kubernetes version (fixtures/versions.env) and custom resources
# (deploy/kubernetes-versions.env). A kind with no schema fails.
# Usage: manifests-check.sh [directory, default deploy/kubernetes]
# Kubernetes' own schemas are in kubernetes-schemas/<version>/, written by kubernetes-schemas.py.
# BW_CRD_CACHE: a directory that keeps the downloaded CRD files between runs, default
# build/manifests-cache. A damaged file there fails the check: delete the directory.
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
root=$(cd "${1:-$repo/deploy/kubernetes}" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() {
  echo "manifests: $*" >&2
  exit 1
}

pin() { # <file> <name>
  local value
  value=$(sed -n "s/^$2=//p" "$1")
  [ -n "$value" ] || fail "no $2 in $1"
  printf '%s\n' "$value"
}

kubernetes=$(pin "$repo/fixtures/versions.env" KUBERNETES_VERSION)

schemas=$repo/scripts/ci/kubernetes-schemas/$kubernetes
[ -d "$schemas" ] ||
  fail "no schemas for Kubernetes $kubernetes: run python3 scripts/ci/kubernetes-schemas.py"
(cd "$schemas" && sha256sum --check --quiet --strict SHA256SUMS) ||
  fail "scripts/ci/kubernetes-schemas/$kubernetes does not match its SHA256SUMS"

cache=${BW_CRD_CACHE:-$repo/build/manifests-cache}
mkdir -p "$cache" "$tmp/schemas"
crds=()
for name in CNPG GATEWAY FLUX_OPERATOR FLUX; do
  url=$(pin "$repo/deploy/kubernetes-versions.env" "${name}_CRDS_URL")
  sum=$(pin "$repo/deploy/kubernetes-versions.env" "${name}_CRDS_SHA256")
  file=$cache/$sum.yaml
  if [ ! -f "$file" ]; then
    # Two runs can share the cache, from two containers too: each download gets a name of its own,
    # and the shared name only when it is the pinned file.
    part=$(mktemp "$file.XXXXXX")
    chmod 644 "$part"
    curl -sSfL --retry 3 --max-time 120 -o "$part" "$url"
    echo "$sum  $part" | sha256sum --check --quiet || fail "$url did not give the pinned $name file"
    mv "$part" "$file"
  fi
  echo "$sum  $file" | sha256sum --check --quiet || fail "$file is not the pinned $name file"
  crds+=("$file")
done
python3 "$repo/scripts/ci/crd-schemas.py" "$tmp/schemas" "${crds[@]}"

# Every directory that holds a file is a directory somebody applies.
mapfile -t dirs < <(find "$root" -type f -printf '%h\n' | sort -u)
[ "${#dirs[@]}" -gt 0 ] || fail "no file under $root"

for dir in "${dirs[@]}"; do
  rel=${dir#"$root"/}
  [ -f "$dir/kustomization.yaml" ] || fail "$rel has no kustomization.yaml"
  # A file its kustomization does not name is applied by nobody and checked by nothing. Read the
  # parsed lists: a commented-out line names nothing.
  named=$(python3 -c 'import os, sys, yaml
k = yaml.safe_load(open(sys.argv[1], encoding="utf-8"))
paths = [*k.get("resources", []), *(p["path"] for p in k.get("patches", []) if "path" in p)]
print(*map(os.path.normpath, paths), sep="\n")' \
    "$dir/kustomization.yaml") || fail "$rel/kustomization.yaml cannot be read"
  for file in "$dir"/*.yaml; do
    [ -e "$file" ] || continue
    name=${file##*/}
    [ "$name" = kustomization.yaml ] || grep -qxF -- "$name" <<<"$named" ||
      fail "$rel/$name is not named in $rel/kustomization.yaml"
  done

  build=$dir
  if grep -qx 'kind: Component' "$dir/kustomization.yaml"; then
    # A component has no objects of its own to patch: build it on the directory it extends.
    case $rel in
    options/openbao-static-seal | options/openbao-transit-seal) target=options/openbao ;;
    options/postgres-backup) target=options/postgres-cloudnativepg ;;
    *) fail "$rel is a component and manifests-check.sh names no directory it extends" ;;
    esac
    rm -rf "$tmp/tree"
    cp -R "$root" "$tmp/tree"
    build=$tmp/tree/component-check
    mkdir "$build"
    printf 'resources: [../%s]\ncomponents: [../%s]\n' "$target" "$rel" >"$build/kustomization.yaml"
  fi

  kustomize build "$build" >"$tmp/built.yaml" || fail "$rel does not build"
  grep -q '^kind:' "$tmp/built.yaml" || fail "$rel builds no object"
  echo "manifests: $rel"
  # Both locations are files: validation asks no network.
  rc=0
  kubeconform -strict -summary \
    -schema-location "$tmp/schemas/{{.Group}}_{{.ResourceKind}}_{{.ResourceAPIVersion}}.json" \
    -schema-location "$schemas/{{.ResourceKind}}{{.KindSuffix}}.json" \
    "$tmp/built.yaml" >"$tmp/report" 2>&1 || rc=$?
  cat "$tmp/report"
  if [ "$rc" -ne 0 ]; then
    ! grep -qF 'could not find schema for' "$tmp/report" ||
      echo "manifests: for a kind of Kubernetes' own, add it to scripts/ci/kubernetes-schemas.py and run it" >&2
    fail "$rel does not validate"
  fi
done

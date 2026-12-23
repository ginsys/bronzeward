#!/usr/bin/env bash
# scripts/ci/manifests-check.sh passes on deploy/kubernetes/ and fails on each planted defect, with a
# message that names the defect's directory.
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
check=$repo/scripts/ci/manifests-check.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export BW_CRD_CACHE=$tmp/crds
failures=0

fresh() {
  rm -rf "$tmp/tree"
  cp -R "$repo/deploy/kubernetes" "$tmp/tree"
}

# A plant that changes nothing would pass for a defect the check missed, or hide one.
plant() { # <file under the tree> <sed expression>
  cp "$tmp/tree/$1" "$tmp/before"
  sed -i "$2" "$tmp/tree/$1"
  if cmp -s "$tmp/before" "$tmp/tree/$1"; then
    echo "not ok - the plant $2 does not change $1" >&2
    exit 1
  fi
}

refused() { # <case> <message the output must hold>
  local out
  if out=$(bash "$check" "$tmp/tree" 2>&1); then
    echo "not ok - $1: the check passed" >&2
    failures=$((failures + 1))
  elif ! grep -qF -- "$2" <<<"$out"; then
    echo "not ok - $1: no '$2' in:" >&2
    printf '%s\n' "$out" >&2
    failures=$((failures + 1))
  else
    echo "ok - $1"
  fi
}

fresh
bash "$check" "$tmp/tree"
echo "ok - the tree passes"

fresh
plant base/deployment.yaml 's/^  replicas:/  replicaz:/'
refused "an unknown field of a built-in kind" "base does not validate"

fresh
plant options/postgres-cloudnativepg/cluster.yaml 's/^  instances:/  instancez:/'
refused "an unknown field of a custom resource" "additional properties 'instancez' not allowed"

fresh
plant options/exposure-httproute/backendtlspolicy.yaml 's/^kind: BackendTLSPolicy$/kind: BackendTLSPolicee/'
refused "a kind with no schema" "options/exposure-httproute does not validate"

fresh
plant options/exposure-httproute/httproute.yaml 's/^kind: HTTPRoute$/kind: HttpRoute/'
refused "a kind in the wrong case" "value must be 'HTTPRoute'"

# A path written another way names the same file.
fresh
plant base/kustomization.yaml 's/^  - service\.yaml$/  - .\/service.yaml/'
bash "$check" "$tmp/tree" >/dev/null
echo "ok - a path with ./ names its file"

# The operator page's database patch on base/: prepare still runs before migrate, which reads the file
# prepare writes. Kustomize moves the containers a patch names to the front.
fresh
{
  printf 'resources: [base]\n'
  awk '/^```yaml$/ { f = 1; b = ""; next }
    f && /^```$/ { f = 0; if (b ~ /bronzeward-db-app/) printf "%s", b; next }
    f { b = b $0 "\n" }' "$repo/docs/operator/deployment/kubernetes-database-and-openbao.md"
} >"$tmp/tree/kustomization.yaml"
rendered=$(kustomize build "$tmp/tree")
grep -q 'name: bronzeward-db-app' <<<"$rendered" || { echo "not ok - the page's database patch is not applied" >&2; exit 1; }
order=$(sed -nE 's/^        name: (prepare|migrate)$/\1/p' <<<"$rendered" | paste -sd ' ')
if [ "$order" = "prepare migrate" ]; then
  echo "ok - the page's database patch keeps prepare first"
else
  echo "not ok - the page's database patch: init containers run as '$order'" >&2
  failures=$((failures + 1))
fi

fresh
cp "$tmp/tree/base/service.yaml" "$tmp/tree/base/extra.yaml"
refused "a file no kustomization names" "base/extra.yaml is not named"

fresh
plant base/kustomization.yaml 's/^  - service\.yaml$/  # - service.yaml/'
refused "a file whose line is commented out" "base/service.yaml is not named"

fresh
rm "$tmp/tree/base/service.yaml"
refused "a named file that is missing" "base does not build"

fresh
rm "$tmp/tree/options/openbao/kustomization.yaml"
refused "a directory without a kustomization" "options/openbao has no kustomization.yaml"

[ "$failures" -eq 0 ] || exit 1

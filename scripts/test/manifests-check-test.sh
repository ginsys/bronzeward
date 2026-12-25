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

# Kubernetes' own schemas are the repository's: with only the CRD files kept and every connection
# refused, the check still passes. kubeconform's default location is the control: the proxy stops it.
offline=(env HTTPS_PROXY=http://127.0.0.1:1 https_proxy=http://127.0.0.1:1 NO_PROXY= no_proxy=)
mkdir "$tmp/offline"
cp "$BW_CRD_CACHE"/*.yaml "$tmp/offline/"
fresh
if out=$("${offline[@]}" kubeconform -strict "$tmp/tree/base/service.yaml" 2>&1) || ! grep -qF proxyconnect <<<"$out"; then
  echo "not ok - the dead proxy does not stop kubeconform, so the next case proves nothing:" >&2
  printf '%s\n' "$out" >&2
  failures=$((failures + 1))
fi
if out=$(BW_CRD_CACHE=$tmp/offline "${offline[@]}" bash "$check" "$tmp/tree" 2>&1); then
  echo "ok - the check passes with no network"
else
  echo "not ok - the check passes with no network:" >&2
  printf '%s\n' "$out" >&2
  failures=$((failures + 1))
fi

# A kind of Kubernetes' own that has no schema here.
fresh
printf 'apiVersion: v1\nkind: LimitRange\nmetadata: {name: planted}\nspec: {limits: []}\n' >"$tmp/tree/base/limitrange.yaml"
plant base/kustomization.yaml 's/^  - service\.yaml$/&\n  - limitrange.yaml/'
refused "a Kubernetes kind with no schema" "could not find schema for LimitRange"

# A copy of the check and what it reads, so that the schemas and the version can be damaged.
copy() {
  rm -rf "$tmp/repo"
  mkdir -p "$tmp/repo/fixtures"
  cp -R "$repo/scripts" "$repo/deploy" "$tmp/repo/"
  cp "$repo/fixtures/versions.env" "$tmp/repo/fixtures/"
}
copied=$tmp/repo/scripts/ci/manifests-check.sh
version=$(sed -n 's/^KUBERNETES_VERSION=//p' "$repo/fixtures/versions.env")

fresh
copy
printf '{"type": "object", "prop' >"$tmp/repo/scripts/ci/kubernetes-schemas/$version/service-v1.json"
check=$copied refused "a damaged schema" "scripts/ci/kubernetes-schemas/$version does not match its SHA256SUMS"

copy
sed -i 's/^KUBERNETES_VERSION=.*/KUBERNETES_VERSION=0.0.1/' "$tmp/repo/fixtures/versions.env"
check=$copied refused "a Kubernetes version with no schemas" "run python3 scripts/ci/kubernetes-schemas.py"

# The script removes a schema's description and keeps a property of that name.
if python3 -c 'import runpy, sys
bare = runpy.run_path(sys.argv[1])["bare"]
prop = {"type": "string", "description": "a property"}
got = bare({"description": "a schema", "properties": {"description": prop}})
assert got == {"properties": {"description": {"type": "string"}}}, got' "$repo/scripts/ci/kubernetes-schemas.py"; then
  echo "ok - only a schema's description is removed"
else
  echo "not ok - only a schema's description is removed" >&2
  failures=$((failures + 1))
fi

# A download that is not the pinned file never gets the pinned file's name: another run sharing the
# cache may be reading that.
mkdir "$tmp/other"
cat >"$tmp/other/curl" <<'EOF'
#!/bin/sh
while [ "$1" != -o ]; do shift; done
echo other >"$2"
EOF
chmod +x "$tmp/other/curl"
fresh
if out=$(BW_CRD_CACHE=$tmp/wrong PATH=$tmp/other:$PATH bash "$check" "$tmp/tree" 2>&1) ||
  ! grep -qF "did not give the pinned CNPG file" <<<"$out" || compgen -G "$tmp/wrong/*.yaml" >/dev/null; then
  echo "not ok - a download that is not the pinned file stays out of the cache:" >&2
  printf '%s\n' "$out" >&2
  failures=$((failures + 1))
else
  echo "ok - a download that is not the pinned file stays out of the cache"
fi

[ "$failures" -eq 0 ] || exit 1

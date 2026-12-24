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

# Only a failed download is tried again. A stand-in kubeconform fails its first STUB_FAILS calls with
# STUB_SAYS and the call's number, and passes after them; a stand-in sleep keeps the pauses out of
# the test.
mkdir "$tmp/stub"
cat >"$tmp/stub/kubeconform" <<'EOF'
#!/bin/sh
echo call >>"$STUB_CALLS"
[ "$(wc -l <"$STUB_CALLS")" -gt "$STUB_FAILS" ] && exit 0
echo "$STUB_SAYS (call $(wc -l <"$STUB_CALLS"))"
exit 1
EOF
printf '#!/bin/sh\n' >"$tmp/stub/sleep"
chmod +x "$tmp/stub/kubeconform" "$tmp/stub/sleep"

stubbed() { # <case> <failing calls> <what they say> <the check's exit> <kubeconform calls>
  local out rc=0
  : >"$tmp/calls"
  out=$(STUB_CALLS=$tmp/calls STUB_FAILS=$2 STUB_SAYS=$3 PATH=$tmp/stub:$PATH bash "$check" "$tmp/tree" 2>&1) || rc=$?
  # A failing case shows what its last call said.
  if [ "$rc" -eq "$4" ] && [ "$(wc -l <"$tmp/calls")" -eq "$5" ] && { [ "$rc" -eq 0 ] || grep -qF -- "$3 (call $5)" <<<"$out"; }; then
    echo "ok - $1"
  else
    echo "not ok - $1: exit $rc after $(wc -l <"$tmp/calls") calls:" >&2
    printf '%s\n' "$out" >&2
    failures=$((failures + 1))
  fi
}

fresh
directories=$(find "$tmp/tree" -type f -printf '%h\n' | sort -u | wc -l)
download="Service bronzeward failed validation: failed downloading schema at https://schemas.invalid/x"
stubbed "a download that keeps failing fails the check after three tries" 100 "$download" 1 3
stubbed "a download that works on the second try passes" 1 "$download" 0 "$((directories + 1))"
# kubeconform quotes a manifest's own field names, so those can hold the same words.
stubbed "a refused manifest is not tried again" 100 \
  "Service bronzeward is invalid: additional properties 'failed downloading schema' not allowed" 1 1

# A damaged cached schema fails the check; it never passes it. The case also fails where the schemas
# are not read from the cache.
fresh
for file in "$BW_CRD_CACHE"/schemas/*; do
  printf '{"type": "object", "prop' >"$file"
done
refused "a damaged cached schema" "failed validation: unexpected EOF"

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

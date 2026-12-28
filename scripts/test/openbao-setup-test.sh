#!/usr/bin/env bash
# deploy/kubernetes/options/openbao-setup/setup.sh against a real OpenBao at the pinned image, started
# with the deployment's own configuration (TLS, integrated Raft, the audit device), as its user and
# with a read-only root filesystem. Needs docker, openssl and python3 with PyYAML.
#
# It covers: the Job's way waits while OpenBao is uninitialised and sealed; a run killed part way is
# completed by the next; the root token is revoked and refused afterwards; a refused token fails; by
# hand the script keeps the token and repeats safely; what it leaves behind; how an operator gets a
# root token again once the last one is revoked; and, on an empty OpenBao, the way of somebody who has
# only their own login: the dry run, the rights of operator-rights.hcl, and reads that are refused.
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
setup_dir=$repo/deploy/kubernetes/options/openbao-setup
image=$(sed -n 's/^OPENBAO_IMAGE=//p' "$repo/fixtures/versions.env")
[ -n "$image" ] || { echo "openbao-setup-test: no OPENBAO_IMAGE" >&2; exit 1; }
name=bw-setup-test-$$
tmp=$(mktemp -d)
finished=
server_log() { docker logs "$name" 2>&1 | grep -v '^{' >&2 || true; } # without the audit device's lines
trap '[ -n "$finished" ] || server_log; docker rm -f "$name" >/dev/null 2>&1 || true; docker volume rm "$name" >/dev/null 2>&1 || true; rm -rf "$tmp"' EXIT
failures=0

ok() { echo "ok - $1"; }
not_ok() {
  echo "not ok - $1" >&2
  failures=$((failures + 1))
}
die() {
  echo "openbao-setup-test: $*" >&2
  exit 1
}
is() { # <case> <got> <want>
  if [ "$2" = "$3" ]; then ok "$1"; else not_ok "$1: got '$2', want '$3'"; fi
}
expect() { # <case> <command>...
  local case=$1
  shift
  if "$@" >/dev/null 2>&1; then ok "$case"; else not_ok "$case"; fi
}
says() { # <exit> <file> <text>: a failed run whose output holds the text
  [ "$1" -ne 0 ] && grep -q -- "$3" "$2"
}

mkdir "$tmp/tls" "$tmp/setup" "$tmp/shim" "$tmp/token" "$tmp/config" "$tmp/serviceaccount"
# What the Pod mounts at /setup: the script and the policies, as ConfigMap bronzeward-openbao-setup.
cp "$setup_dir/setup.sh" "$tmp/setup/"
for identity in ingestion compiler metadata executor signer presence orphan-report; do
  cp "$repo/fixtures/openbao/policies/bw-$identity.hcl" "$tmp/setup/"
done
python3 - "$repo/deploy/kubernetes/options/openbao/config.yaml" >"$tmp/config/config.hcl" <<'EOF'
import sys, yaml
print(yaml.safe_load(open(sys.argv[1], encoding="utf-8"))["data"]["config.hcl"], end="")
EOF

# A synthetic authority and certificate, readable by the container's user.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 -subj /CN=bw-setup-test-ca \
  -keyout "$tmp/ca.key" -out "$tmp/tls/ca.crt" 2>/dev/null
openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj /CN=bronzeward-openbao \
  -keyout "$tmp/tls/tls.key" -out "$tmp/tls.csr" 2>/dev/null
printf 'subjectAltName=DNS:bronzeward-openbao.bronzeward.svc,IP:127.0.0.1\n' >"$tmp/san"
openssl x509 -req -in "$tmp/tls.csr" -CA "$tmp/tls/ca.crt" -CAkey "$tmp/ca.key" -CAcreateserial -days 1 \
  -extfile "$tmp/san" -out "$tmp/tls/tls.crt" 2>/dev/null

# A bao that, in the run that asks for it, kills the script at the first call whose arguments match, or
# answers that call with a text no OpenBao has used: every time, or once and after the call was made.
cat >"$tmp/shim/bao" <<'EOF'
#!/bin/sh
case "$*" in
*"${BW_STOP_AT:-no such call}"*)
  kill -9 "$(cat /run/bw-test/setup.pid)"
  exit 1
  ;;
*"${BW_ODD_AT:-no such call}"*)
  if [ -n "${BW_ODD_ONCE:-}" ]; then
    [ ! -e "$BW_ODD_ONCE" ] || exec /usr/bin/bao "$@"
    /usr/bin/bao "$@" >/dev/null || exit # its own error, so the simulated one comes only after a success
    touch "$BW_ODD_ONCE"
  fi
  printf '%s\n' "$BW_ODD" >&2
  exit 2
  ;;
esac
exec /usr/bin/bao "$@"
EOF
# What a Pod has: the auth method reads OpenBao's own token and the cluster's authority from here.
cp "$tmp/tls/ca.crt" "$tmp/serviceaccount/ca.crt"
printf synthetic >"$tmp/serviceaccount/token"
chmod 755 "$tmp" "$tmp"/{tls,setup,shim,token,config,serviceaccount} "$tmp/shim/bao"
chmod 644 "$tmp/tls/"* "$tmp/setup/"* "$tmp/config/config.hcl" "$tmp/serviceaccount/"*

# What the Pod can write besides its data: its emptyDir mounts and nothing else. /run/bw-test is the
# test's own, for the shim.
scratch=$(python3 -c 'import sys, yaml
spec = yaml.safe_load(open(sys.argv[1], encoding="utf-8"))["spec"]["template"]["spec"]
empty = {v["name"] for v in spec["volumes"] if "emptyDir" in v}
[openbao] = [c for c in spec["containers"] if c["name"] == "openbao"]
for m in openbao["volumeMounts"]:
    if m["name"] in empty and not m.get("readOnly"):
        print(m["mountPath"])' "$repo/deploy/kubernetes/options/openbao/statefulset.yaml")
tmpfs=(--tmpfs /run/bw-test:mode=1777)
for path in $scratch; do tmpfs+=(--tmpfs "$path"); done

start() { # an OpenBao that holds nothing
  # A volume, so that the data outlives a restart.
  docker volume create "$name" >/dev/null
  docker run --rm --user 0 -v "$name:/data" --entrypoint chown "$image" 100:1000 /data
  docker run -d --name "$name" --user 100:1000 --read-only --cap-drop ALL \
    -v "$name:/openbao/data" "${tmpfs[@]}" \
    -v "$tmp/config:/openbao/config:ro" -v "$tmp/tls:/tls:ro" -v "$tmp/setup:/setup:ro" \
    -v "$tmp/shim:/shim:ro" -v "$tmp/token:/root-token:ro" \
    -v "$tmp/serviceaccount:/var/run/secrets/kubernetes.io/serviceaccount:ro" \
    -e BAO_ADDR=https://127.0.0.1:8200 -e BAO_CACERT=/tls/ca.crt \
    -e BW_KUBERNETES_NAMESPACE=bronzeward -e BW_KUBERNETES_HOST=https://kubernetes.default.svc \
    --entrypoint bao "$image" server -config=/openbao/config/config.hcl >/dev/null
}
start

via=() # docker exec options for a simulated answer
in_bao() { docker exec "${via[@]}" "$name" "$@"; }
# bao with a token, in a namespace ("" is the root).
as() { # <token> <namespace> <args>...
  local token=$1 ns=$2
  shift 2
  docker exec -e "BAO_TOKEN=$token" -e "BAO_NAMESPACE=$ns" "$name" bao "$@"
}
json() { python3 -c 'import json,sys; v=json.load(sys.stdin); print(eval(sys.argv[1]))' "$1"; }

# The listener answers "uninitialised or sealed" (exit 2) once it is up.
up() {
  local rc
  for _ in $(seq 30); do
    rc=0
    in_bao bao status >/dev/null 2>&1 || rc=$?
    [ "$rc" -ne 2 ] || return 0
    sleep 1
  done
  die "OpenBao did not come up with the deployment's configuration (bao status exit $rc)"
}
# An unsealed OpenBao is not active at once, and until then it answers a write with a 500. sys/health
# succeeds, without a token, only on an active one.
active() {
  for _ in $(seq 30); do
    ! in_bao bao read sys/health >/dev/null 2>&1 || return 0
    sleep 1
  done
  die "OpenBao did not become active after the unseal"
}
# The first write after an unseal can still get a 500, for a reason not known (ginsys/bronzeward#1753).
# It is repeated for a bounded time, and only after a 5xx.
write_seconds=30
first_write() { # <file for its standard input> <command>...
  local input=$1 end=$((SECONDS + write_seconds)) repeats=0
  shift
  until "$@" <"$input" >"$tmp/write.out" 2>"$tmp/write.err"; do
    cat "$tmp/write.err" >&2
    grep -Eq '^Code: 5[0-9][0-9]\.' "$tmp/write.err" || die "the first write after the unseal is refused"
    [ "$SECONDS" -lt "$end" ] || die "the first write after the unseal still gets a 5xx, repeats: $repeats"
    repeats=$((repeats + 1))
    sleep 1
  done
  [ "$repeats" -eq 0 ] || { echo "the first write after the unseal is accepted, repeats: $repeats" >&2 && server_log; }
  cat "$tmp/write.out"
}
# A try that got a 5xx can have started an attempt, and OpenBao refuses a second one beside it.
attempt() {
  in_bao bao delete sys/generate-root/attempt >/dev/null &&
    in_bao bao write -format=json -f sys/generate-root/attempt
}
up

mounted=/root-token # where the Job mounts its Secret
job() { timeout 90 docker exec -e "BW_ROOT_TOKEN_FILE=$mounted/token" "$name" sh /setup/setup.sh; }

# The Job's way, started before anything exists: it waits, and does not fail.
job >"$tmp/first.log" 2>&1 &
first=$!
sleep 3
expect "waits while OpenBao is uninitialised" kill -0 "$first"

in_bao bao operator init -key-shares=1 -key-threshold=1 -format=json >"$tmp/init.json"
unseal=$(json 'v["unseal_keys_b64"][0]' <"$tmp/init.json")
root=$(json 'v["root_token"]' <"$tmp/init.json")
printf %s "$root" >"$tmp/token/token"
chmod 644 "$tmp/token/token"
sleep 6
expect "waits while OpenBao is sealed" kill -0 "$first"

in_bao bao operator unseal "$unseal" >/dev/null
rc=0
wait "$first" || rc=$?
is "the waiting run completes after the unseal" "$rc" 0
[ "$rc" -eq 0 ] || cat "$tmp/first.log" >&2

rc=0
as "$root" "" token lookup >"$tmp/lookup.log" 2>&1 || rc=$?
expect "the root token is revoked" says "$rc" "$tmp/lookup.log" "Code: 403"
# The refusal is the token's: OpenBao still answers.
expect "OpenBao still answers" in_bao bao status

rc=0
job >"$tmp/again.log" 2>&1 || rc=$?
expect "a refused token fails and says so" says "$rc" "$tmp/again.log" "the token is refused"

# A root token again, the way the operator page gives it. As deployed, OpenBao refuses to start a
# generation without a token, and no token is left.
rc=0
in_bao bao operator generate-root -init >"$tmp/refused.log" 2>&1 || rc=$?
expect "as deployed, no root token without a token" says "$rc" "$tmp/refused.log" "permission denied"
sed -i '/tls_key_file/a\  disable_unauthed_generate_root_endpoints = false' "$tmp/config/config.hcl"
docker restart "$name" >/dev/null
up
in_bao bao operator unseal "$unseal" >/dev/null
active
first_write /dev/null attempt >"$tmp/generate.json"
nonce=$(json 'v.get("data",v)["nonce"]' <"$tmp/generate.json")
otp=$(json 'v.get("data",v)["otp"]' <"$tmp/generate.json")
# The unseal key on standard input, as the page has it: never an argument.
encoded=$(printf %s "$unseal" | docker exec -i "$name" bao write -format=json sys/generate-root/update "nonce=$nonce" key=- |
  json 'v.get("data",v)["encoded_token"]')
# bao's own -decode asks the server, which wants a token.
root=$(python3 -c 'import base64,sys; e,o=sys.argv[1:]; print(bytes(a^b for a,b in zip(base64.b64decode(e+"="*(-len(e)%4)),o.encode())).decode())' "$encoded" "$otp")
is "a new root token" "$(as "$root" "" token lookup -format=json | json 'v["data"]["policies"]')" "['root']"
printf %s "$root" >"$tmp/token/token"

# Killed at a point in the keys, at one in the roles, and just before the revocation.
stopped() { # <pattern the killed call holds>
  local rc=0
  docker exec -e "BW_ROOT_TOKEN_FILE=$mounted/token" -e BW_BAO_NAMESPACE=ops/bronzeward \
    -e "BW_STOP_AT=$1" -e PATH=/shim:/usr/bin:/bin "$name" \
    sh -c 'echo $$ >/run/bw-test/setup.pid; exec sh /setup/setup.sh' >"$tmp/stopped.log" 2>&1 || rc=$?
  is "a run is killed at '$1'" "$rc" 137
  [ "$rc" -eq 137 ] || cat "$tmp/stopped.log" >&2
}
stopped "write -f transit/keys/bw-digest"
rc=0
as "$root" ops/bronzeward read transit/keys/bw-artifact >/dev/null 2>&1 || rc=$?
expect "the killed run left the keys incomplete" test "$rc" -ne 0
stopped "write auth/kubernetes/role/bw-metadata"
stopped "token revoke"
rc=0
as "$root" "" token lookup >/dev/null 2>&1 || rc=$?
is "the token is kept while the run is incomplete" "$rc" 0

# An inspector's token, so the next run can revoke the root token it was given.
inspector=$(as "$root" "" token create -orphan -policy=root -field=token)
rc=0
docker exec -e "BW_ROOT_TOKEN_FILE=$mounted/token" -e BW_BAO_NAMESPACE=ops/bronzeward "$name" \
  sh /setup/setup.sh >"$tmp/completed.log" 2>&1 || rc=$?
is "the next run completes after three killed ones" "$rc" 0
[ "$rc" -eq 0 ] || cat "$tmp/completed.log" >&2

# What a run leaves, in the default namespace and in the nested one.
for ns in bronzeward ops/bronzeward; do
  is "$ns: secret/ is KV version 2" "$(as "$inspector" "$ns" read -field=options sys/mounts/secret)" "map[version:2]"
  is "$ns: transit is mounted" "$(as "$inspector" "$ns" read -field=type sys/mounts/transit)" transit
  is "$ns: the four Transit keys" \
    "$(as "$inspector" "$ns" list -format=json transit/keys | json '" ".join(sorted(v))')" \
    "bw-artifact bw-baseline bw-digest bw-staging"
  is "$ns: the roles, and no orphan report's" \
    "$(as "$inspector" "$ns" list -format=json auth/kubernetes/role | json '" ".join(sorted(v))')" \
    "bw-compiler bw-executor bw-ingestion bw-metadata bw-presence bw-signer"
  is "$ns: the auth method's API server" \
    "$(as "$inspector" "$ns" read -field=kubernetes_host auth/kubernetes/config)" https://kubernetes.default.svc
  is "$ns: a role's bindings" \
    "$(as "$inspector" "$ns" read -format=json auth/kubernetes/role/bw-compiler | json '"|".join(str(v["data"][k]) for k in ("bound_service_account_names","bound_service_account_namespaces","audience","token_policies","token_no_default_policy","token_ttl","token_max_ttl"))')" \
    "['bronzeward']|['bronzeward']|bronzeward-openbao|['bw-compiler']|True|3600|3600"
  for policy in bw-compiler bw-executor bw-ingestion bw-metadata bw-presence bw-signer; do
    as "$inspector" "$ns" policy read "$policy" >"$tmp/policy"
    # policy read ends the text with its own newline.
    diff -q <(sed -e :a -e '/^\n*$/{$d;N;ba' -e '}' "$tmp/policy") \
      <(sed -e :a -e '/^\n*$/{$d;N;ba' -e '}' "$repo/fixtures/openbao/policies/$policy.hcl") >/dev/null ||
      not_ok "$ns: policy $policy is not the fixture's"
  done
done

# By hand: the operator's token in the environment, kept by the script, and a repeat changes no key.
by_hand() { # [-e NAME=VALUE]...
  local rc=0
  docker exec -e "BAO_TOKEN=$inspector" "$@" "$name" sh /setup/setup.sh >"$tmp/hand.log" 2>&1 || rc=$?
  is "by hand${*:+ with $*}" "$rc" 0
  [ "$rc" -eq 0 ] || cat "$tmp/hand.log" >&2
}
versions() {
  local key version
  for key in artifact baseline digest staging; do
    version=$(as "$inspector" bronzeward read -field=latest_version "transit/keys/bw-$key") || return 1
    printf '%s ' "$version"
  done
}
roles() { as "$inspector" bronzeward list -format=json auth/kubernetes/role | json '" ".join(sorted(v))'; }
before=$(versions) || die "cannot read the key versions"
is "four keys, one version each" "$before" "1 1 1 1 "
by_hand
by_hand -e BW_REPORT=true
rc=0
as "$inspector" "" token lookup >/dev/null 2>&1 || rc=$?
is "by hand the token is kept" "$rc" 0
after=$(versions) || die "cannot read the key versions"
is "a repeat adds no key version" "$after" "$before"
is "report: true adds its role" \
  "$(as "$inspector" bronzeward read -field=token_policies auth/kubernetes/role/bw-orphan-report)" "[bw-orphan-report]"
by_hand -e BW_SIGNER=false -e BW_PRESENCE=false
is "switching identities off removes their roles" "$(roles)" "bw-compiler bw-executor bw-ingestion bw-metadata"
is "and their policies" \
  "$(as "$inspector" bronzeward policy list -format=json | json '" ".join(sorted(p for p in v if p.startswith("bw-")))')" \
  "bw-compiler bw-executor bw-ingestion bw-metadata"

refused() { # <case> <text the output holds> [-e NAME=VALUE]...
  local case=$1 text=$2 rc=0
  shift 2
  docker exec -e "BAO_TOKEN=$inspector" "$@" "$name" sh /setup/setup.sh >"$tmp/bad.log" 2>&1 || rc=$?
  expect "$case" says "$rc" "$tmp/bad.log" "$text"
}
refused "a value that is no boolean is refused" BW_SIGNER -e BW_SIGNER=yes
refused "every namespace is refused" "one Kubernetes namespace" -e 'BW_KUBERNETES_NAMESPACE=*'
refused "a list of namespaces is refused" "one Kubernetes namespace" -e BW_KUBERNETES_NAMESPACE=bronzeward,other
refused "a namespace no cluster can have is refused" "one Kubernetes namespace" -e BW_KUBERNETES_NAMESPACE=bronzeward-
refused "one name for two keys is refused" "four different names" -e BW_KEY_STAGING=bw-baseline
refused "a key name with a space is refused" "no Transit key name" -e "BW_KEY_STAGING=bw staging"
refused "a key name with a pattern is refused" "no Transit key name" -e 'BW_KEY_STAGING=bw-[s]taging'
refused "a key name that starts with a dot is refused" "no Transit key name" -e BW_KEY_STAGING=.staging
refused "a key name that ends with a hyphen is refused" "no Transit key name" -e BW_KEY_STAGING=staging-
refused "a key name Bronzeward cannot load is refused" "no Transit key name" \
  -e "BW_KEY_STAGING=$(printf '%228s' '' | tr ' ' k)"
as "$inspector" bronzeward write transit/keys/bw-derived derived=true >/dev/null
refused "a derived key is refused" "cannot use it" -e BW_KEY_STAGING=bw-derived
as "$inspector" bronzeward write transit/keys/bw-signs type=ed25519 >/dev/null
refused "a key that cannot encrypt is refused" "cannot use it" -e BW_KEY_STAGING=bw-signs
refused "an OpenBao that does not answer is not a refused token" "could not look up the token" \
  -e BAO_ADDR=https://127.0.0.1:1 -e BAO_MAX_RETRIES=0

# The operator page's backup command: the snapshot comes out on standard output.
rc=0
printf '%s\n' "$inspector" | docker exec -i "$name" sh -c \
  'read -r BAO_TOKEN && export BAO_TOKEN && bao operator raft snapshot save /openbao/data/backup.snap >&2 && cat /openbao/data/backup.snap && rm /openbao/data/backup.snap' \
  >"$tmp/openbao.snap" 2>"$tmp/snapshot.log" || rc=$?
is "the backup command succeeds" "$rc" 0
[ "$rc" -eq 0 ] || cat "$tmp/snapshot.log" >&2
listed=0
tar -tzf "$tmp/openbao.snap" >"$tmp/snapshot.list" 2>&1 || listed=$?
is "and gives a whole archive" "$listed" 0
expect "that holds the Raft state" grep -qx state.bin "$tmp/snapshot.list"
expect "and leaves no file behind" in_bao test ! -e /openbao/data/backup.snap

# The operator page's restore. OpenBao first writes the snapshot under /tmp, so the Pod has to mount
# something writable there.
docker exec -i "$name" sh -c 'cat >/openbao/data/restore.snap' <"$tmp/openbao.snap"
rc=0
as "$inspector" "" operator raft snapshot restore -force /openbao/data/restore.snap >"$tmp/restore.log" 2>&1 || rc=$?
is "a snapshot restore is accepted" "$rc" 0
[ "$rc" -eq 0 ] || cat "$tmp/restore.log" >&2
in_bao rm /openbao/data/restore.snap

docker logs "$name" >"$tmp/server.log" 2>&1
expect "the audit device writes to the log" grep -q '"type":"response"' "$tmp/server.log"

# An OpenBao somebody already runs, set up with their own login and no root token.
docker rm -f "$name" >/dev/null
docker volume rm "$name" >/dev/null
start
up
in_bao bao operator init -key-shares=1 -key-threshold=1 -format=json >"$tmp/init.json"
root=$(json 'v["root_token"]' <"$tmp/init.json")
in_bao bao operator unseal "$(json 'v["unseal_keys_b64"][0]' <"$tmp/init.json")" >/dev/null
active

rights=$setup_dir/operator-rights.hcl
policy() { # <name>: the policy on standard input, under that name
  docker exec -i "${via[@]}" -e "BAO_TOKEN=$root" "$name" bao policy write "$1" - >/dev/null
}
token() { # <name>: a token with the policy of that name, which the audit device calls token-<name>
  as "$root" "" token create -policy="$1" -display-name="$1" -field=token
}
everything='capabilities = ["create", "read", "update", "delete", "list", "sudo"]'
first_write "$rights" policy operator
sed -E 's/capabilities = \[[^]]*\]/capabilities = ["read"]/' "$rights" | policy reader
sed '/"bronzeward\/sys\/mounts\/secret"/,/}/ s/"read", //' "$rights" | policy no-read
printf 'path "%s" { %s }\n' 'sys/*' "$everything" 'auth/*' "$everything" 'transit/*' "$everything" | policy shallow
printf 'path "*" { %s }\n' "$everything" | policy admin
reader=$(token reader)
no_read=$(token no-read)

# The create, update and delete requests the audit device saw from a token, by its display name.
writes() {
  docker logs "$name" 2>/dev/null | python3 -c 'import json, sys
n = 0
for line in sys.stdin:
    if line.startswith("{"):
        e = json.loads(line)
        if e.get("type") == "request" and e.get("auth", {}).get("display_name") == sys.argv[1]:
            n += e["request"]["operation"] in ("create", "update", "delete")
print(n)' "$1"
}
# setup.sh by hand with a token, or with the stored login when it is "": sets rc.
run() { # <token> <argument or ""> [docker exec options]...
  local token=$1 argument=$2
  shift 2
  [ -z "$token" ] || set -- -e "BAO_TOKEN=$token" "$@"
  rc=0
  docker exec "$@" "$name" sh /setup/setup.sh ${argument:+"$argument"} >"$tmp/own.log" 2>&1 || rc=$?
}
exits() { # <case> <0 or failure> <text the output holds>...
  local case=$1 want=$2 text
  shift 2
  if { [ "$want" = 0 ] && [ "$rc" -ne 0 ]; } || { [ "$want" != 0 ] && [ "$rc" -eq 0 ]; }; then
    not_ok "$case: exit $rc"
    cat "$tmp/own.log" >&2
    return 0
  fi
  for text in "$@"; do
    grep -qF -- "$text" "$tmp/own.log" || {
      not_ok "$case: no '$text' in the output"
      cat "$tmp/own.log" >&2
      return 0
    }
  done
  ok "$case"
}

simulated() { # <the call> <its answer> <file to answer only once, or ""> <first_write's arguments>...: sets rc
  via=(-e "BW_ODD_AT=$1" -e "BW_ODD=$2" -e "BW_ODD_ONCE=$3" -e PATH=/shim:/usr/bin:/bin)
  shift 3
  rc=0
  (write_seconds=2 && first_write "$@") 2>"$tmp/own.log" >/dev/null || rc=$?
  via=()
}
simulated "policy write" $'Code: 500. Errors:\n\n* internal error' /run/bw-test/policy "$rights" policy operator
exits "a first write that gets a 500 is repeated" 0 "accepted, repeats: 1" "core: "
json '"\n".join([v["root_token"]] + v["unseal_keys_b64"] + v["unseal_keys_hex"])' <"$tmp/init.json" >"$tmp/secrets"
is "what it prints holds no token, no unseal key and no audit line" \
  "$(grep -cF -f "$tmp/secrets" "$tmp/own.log") $(grep -c '^{' "$tmp/own.log")" "0 0"
simulated "-f sys/generate-root/attempt" "Code: 500." /run/bw-test/attempt /dev/null attempt
exits "also where the first try started an attempt" 0 "accepted, repeats: 1"
simulated "policy write" "Code: 500." "" "$rights" policy operator
exits "a 500 that stays ends the repeats" fail "still gets a 5xx"
expect "after more than one try" test "$(grep -c '^Code: 500' "$tmp/own.log")" -gt 1
simulated "policy write" "Code: 403." "" "$rights" policy operator
exits "another refusal ends the script" fail "is refused"
is "after one try" "$(grep -c '^Code: 403' "$tmp/own.log")" 1

run "$reader" --dry-run
exits "a dry run of an empty OpenBao says what it would make" 0 \
  "would create namespace bronzeward" "would enable secret/" "would create key bw-artifact" \
  "would create policy bw-compiler" "would create role bw-signer" "would write auth/kubernetes/config"
rc=0
as "$root" "" namespace lookup bronzeward >"$tmp/lookup.log" 2>&1 || rc=$?
expect "and makes no namespace" test "$rc $(cat "$tmp/lookup.log")" = "2 Namespace not found"
is "and sends no write" "$(writes token-reader)" 0
run "$reader" --dryrun
exits "an unknown argument is refused" fail "unknown argument"
run "$reader" --dry-run -e BW_ROOT_TOKEN_FILE=$mounted/token
exits "a dry run is refused with the Job's token file" fail "by hand"
is "neither sends a write" "$(writes token-reader)" 0

# The rights without the one to make a role: on the empty OpenBao it gets as far as the first role.
sed '/"bronzeward\/auth\/kubernetes\/role\//s/"create", //' "$rights" | policy half
run "$(token half)" ""
exits "a missing right stops the run at its call" fail "Code: 403" auth/kubernetes/role/bw-ingestion

# The login as the guide has it, and no token in the environment.
as "$root" "" auth enable userpass >/dev/null
as "$root" "" write auth/userpass/users/op password=synthetic token_policies=operator >/dev/null
login=(-e HOME=/run/bw-test)
docker exec "${login[@]}" "$name" bao login -method=userpass username=op password=synthetic >/dev/null
run "" "" "${login[@]}"
exits "the operator's rights finish what that run left" 0 "OpenBao holds the mounts"
run "" "" "${login[@]}"
exits "and run it again" 0 "OpenBao holds the mounts"
expect "the login stays" docker exec "${login[@]}" "$name" bao token lookup
made=$(writes userpass-op)
expect "the audit device sees the writes of a real run" test "$made" -gt 0
rc=0
docker exec "${login[@]}" -e BAO_NAMESPACE=bronzeward "$name" bao write -f transit/keys/bw-baseline/rotate \
  >"$tmp/rotate.log" 2>&1 || rc=$?
expect "the rights do not rotate a key" says "$rc" "$tmp/rotate.log" "Code: 403"
made=$(writes userpass-op)
# Full rights on sys/, auth/ and transit/ of the root namespace are not rights in bronzeward.
run "$(token shallow)" ""
exits "a policy that does not name the namespace's paths stops the run" fail "Code: 403" sys/mounts/secret
run not-a-token "" "${login[@]}"
exits "a BAO_TOKEN in the shell wins over the login" fail "the token is refused"

run "" --dry-run "${login[@]}"
exits "a dry run of a set up OpenBao names what is there" 0 \
  "namespace bronzeward is present" "secret/ is present" "key bw-baseline is present" \
  "would rewrite policy bw-compiler" "would rewrite role bw-compiler" "would replace auth/kubernetes/config"
expect "and would create nothing" test "$(grep -c 'would create' "$tmp/own.log")" = 0
run "" --dry-run "${login[@]}" -e BW_SIGNER=false
exits "a dry run names what it would remove" 0 "would remove role bw-signer" "would remove policy bw-signer"
expect "and removes nothing" as "$root" bronzeward read auth/kubernetes/role/bw-signer
is "neither dry run sends a write" "$(writes userpass-op)" "$made"

run "$no_read" --dry-run
exits "a refused read stops a dry run" fail "could not read" "Code: 403"
run "$no_read" ""
exits "and a real run" fail "could not read" "Code: 403"
is "which writes nothing" "$(writes token-no-read)" 0
odd() { # <case> <the call> <its answer>: an answer that only looks absent
  run "" "" "${login[@]}" -e "BW_ODD_AT=$2" -e "BW_ODD=$3" -e PATH=/shim:/usr/bin:/bin
  exits "$1" fail "$2): ${3%%$'\n'*}"
}
odd "a failure that only quotes an absent answer stops it" sys/mounts/transit \
  "Code: 503. upstream unavailable: Namespace not found; No secret engine mount at its cache"
odd "an absent answer with more after it stops it" "read transit/keys/bw-baseline" \
  $'No value found at transit/keys/bw-baseline\nCode: 503. upstream unavailable'
odd "a second error beside the absent one stops it" sys/mounts/transit \
  $'Code: 400. Errors:\n\n* No secret engine mount at transit/\n* storage unavailable'
odd "another thing's absence stops it" "read transit/keys/bw-baseline" "No value found at transit/keys/other"
odd "no namespace, said of a key, stops it" "read transit/keys/bw-baseline" "Namespace not found"
odd "a refusal quoted inside another failure stops it" sys/mounts/transit \
  $'Code: 503. Errors:\n\n* upstream reported: Code: 400. Errors:\n\n* No secret engine mount at transit/'

# Rights on every path reach into a namespace; a nested one that does not exist yet.
admin=$(token admin)
run "$admin" --dry-run -e BW_BAO_NAMESPACE=ops/bronzeward
exits "a dry run of a nested namespace" 0 "would create namespace ops/bronzeward"
expect "that names the missing parent too" grep -qx 'setup: would create namespace ops' "$tmp/own.log"
run "$admin" "" -e BW_BAO_NAMESPACE=ops/bronzeward
exits "a policy for every path sets it up" 0 "OpenBao holds the mounts"

finished=1
[ "$failures" -eq 0 ] || exit 1

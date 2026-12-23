#!/usr/bin/env bash
# OpenBao at the pinned image with the deployment's config.hcl plus the static seal's seal.hcl:
# restart, snapshot restore into an empty volume, another key, and a new root token made with the
# recovery key. Needs docker, openssl and python3 with PyYAML. Every key is made here and deleted
# with the run; no key or token is printed.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(cd "$here/../../../../.." && pwd)
image=$(sed -n 's/^OPENBAO_IMAGE=//p' "$repo/fixtures/versions.env")
run=bw-seal-probe-$$
tmp=$(mktemp -d)
cleanup() {
  docker rm -f "$run-a" "$run-b" >/dev/null 2>&1 || true
  docker volume rm "$run-a" "$run-b" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
failures=0
is() { # <case> <got> <want>
  if [ "$2" = "$3" ]; then
    echo "ok - $1"
  else
    echo "not ok - $1: got '$2', want '$3'"
    failures=$((failures + 1))
  fi
}

mkdir "$tmp/tls" "$tmp/config" "$tmp/seal" "$tmp/other"
extract() { # <manifest> <key>
  python3 -I -c 'import sys, yaml
print(yaml.safe_load(open(sys.argv[1], encoding="utf-8"))["data"][sys.argv[2]], end="")' "$1" "$2"
}
extract "$repo/deploy/kubernetes/options/openbao/config.yaml" config.hcl >"$tmp/config/config.hcl"
extract "$repo/deploy/kubernetes/options/openbao-static-seal/config.yaml" seal.hcl >"$tmp/seal/seal.hcl"
cp "$tmp/seal/seal.hcl" "$tmp/other/seal.hcl"
openssl rand -out "$tmp/seal/unseal.key" 32
openssl rand -out "$tmp/other/unseal.key" 32

openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 -subj /CN=bw-probe-ca \
  -keyout "$tmp/ca.key" -out "$tmp/tls/ca.crt" 2>/dev/null
openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj /CN=bronzeward-openbao \
  -keyout "$tmp/tls/tls.key" -out "$tmp/tls.csr" 2>/dev/null
printf 'subjectAltName=DNS:bronzeward-openbao.bronzeward.svc,IP:127.0.0.1\n' >"$tmp/san"
openssl x509 -req -in "$tmp/tls.csr" -CA "$tmp/tls/ca.crt" -CAkey "$tmp/ca.key" -CAcreateserial -days 1 \
  -extfile "$tmp/san" -out "$tmp/tls/tls.crt" 2>/dev/null
# Readable by the container's user. The parent stays 0700, so no other user of the host reads them.
chmod 755 "$tmp"/{tls,config,seal,other}
chmod 644 "$tmp/tls/"* "$tmp/config/config.hcl" "$tmp/seal/"* "$tmp/other/"*

volume() {
  docker volume create "$1" >/dev/null
  docker run --rm --user 0 -v "$1:/data" --entrypoint chown "$image" 100:1000 /data
}
start() { # <container and volume> <seal directory>
  docker rm -f "$1" >/dev/null 2>&1 || true
  docker run -d --name "$1" --user 100:1000 --read-only --cap-drop ALL \
    -v "$1:/openbao/data" --tmpfs /tmp \
    -v "$tmp/config:/openbao/config:ro" -v "$tmp/tls:/tls:ro" -v "$2:/seal:ro" \
    -e BAO_ADDR=https://127.0.0.1:8200 -e BAO_CACERT=/tls/ca.crt \
    --entrypoint bao "$image" server -config=/openbao/config/config.hcl -config=/seal/seal.hcl >/dev/null
}
status() { # <container>: the exit code of bao status, once the server answers
  local rc _
  for _ in $(seq 60); do
    rc=0
    docker exec "$1" bao status >"$tmp/status" 2>&1 || rc=$?
    [ "$rc" = 1 ] || break
    sleep 0.5
  done
  echo "$rc"
}
settled() { # <container>: wait up to 30 s for unsealed, then report the code
  local rc _
  for _ in $(seq 60); do
    rc=$(status "$1")
    [ "$rc" != 0 ] || break
    sleep 0.5
  done
  echo "$rc"
}
field() { # <json file> <python expression on v>
  python3 -I -c 'import json, sys; v = json.load(open(sys.argv[1])); print(eval(sys.argv[2]))' "$1" "$2"
}
as() { # <token> <container> <bao arguments>...
  local token=$1 container=$2
  shift 2
  BAO_TOKEN=$token docker exec -e BAO_TOKEN "$container" bao "$@"
}
initialise() { # <container>: sets root and recovery
  docker exec "$1" bao operator init -recovery-shares=1 -recovery-threshold=1 -format=json >"$tmp/init.json"
  root=$(field "$tmp/init.json" 'v["root_token"]')
  recovery=$(field "$tmp/init.json" 'v["recovery_keys_b64"][0]')
}

a=$run-a b=$run-b
volume "$a"
start "$a" "$tmp/seal"
is "before init it is not ready" "$(status "$a")" 2
is "the seal from the second file is in use" "$(sed -n 's/^Seal Type *//p' "$tmp/status")" static
initialise "$a"
token_a=$root recovery_a=$recovery
is "init unseals it" "$(settled "$a")" 0
as "$token_a" "$a" secrets enable -path=probe kv >/dev/null
as "$token_a" "$a" kv put probe/marker value=before-backup >/dev/null
docker restart "$a" >/dev/null
is "after a restart it unlocks itself" "$(settled "$a")" 0
# A token that the snapshot holds and that is revoked after it.
late=$(as "$token_a" "$a" token create -orphan -policy=default -field=token)
# shellcheck disable=SC2016 # expanded in the container
BAO_TOKEN=$token_a docker exec -e BAO_TOKEN "$a" sh -c \
  'bao operator raft snapshot save /openbao/data/backup.snap >&2 &&
   cat /openbao/data/backup.snap && rm /openbao/data/backup.snap' >"$tmp/openbao.snap"
is "a snapshot is taken" "$(gzip -t "$tmp/openbao.snap" && echo yes)" yes
refused() { # <token> <container>: OpenBao's own status for the token's lookup, 200 when it answers
  local rc=0
  as "$1" "$2" token lookup >"$tmp/lookup" 2>&1 || rc=$?
  if [ "$rc" = 0 ]; then echo 200; else sed -n 's/^Code: \([0-9]*\).*/\1/p' "$tmp/lookup"; fi
}
# The same lookup answers before and is refused after: the refusal is the revocation's.
is "the token works before it is revoked" "$(refused "$late" "$a")" 200
as "$late" "$a" token revoke -self >/dev/null
is "the revoked token is refused" "$(refused "$late" "$a")" 403

volume "$b"
start "$b" "$tmp/seal"
status "$b" >/dev/null
docker exec "$b" bao status -format=json >"$tmp/status.json" || true
is "the empty volume is not initialised" "$(field "$tmp/status.json" 'v["initialized"]')" False
initialise "$b"
token_b=$root
is "the second one is unsealed" "$(settled "$b")" 0
is "its own token works before the restore" "$(refused "$token_b" "$b")" 200
docker exec -i "$b" sh -c 'cat >/openbao/data/restore.snap' <"$tmp/openbao.snap"
rc=0
as "$token_b" "$b" operator raft snapshot restore -force /openbao/data/restore.snap || rc=$?
is "snapshot restore -force is accepted" "$rc" 0
docker exec "$b" rm /openbao/data/restore.snap
is "after the restore it is unsealed" "$(settled "$b")" 0
is "the restored data reads with the old token" "$(as "$token_a" "$b" kv get -field=value probe/marker 2>&1)" before-backup
is "the empty OpenBao's own token is refused" "$(refused "$token_b" "$b")" 403
rc=0
as "$late" "$b" token lookup >/dev/null 2>&1 || rc=$?
is "a token revoked after the snapshot works again" "$rc" 0
docker restart "$b" >/dev/null
is "the restored one unlocks itself after a restart" "$(settled "$b")" 0

start "$b" "$tmp/other"
sleep 5
rc=0
docker exec "$b" bao status >/dev/null 2>&1 || rc=$?
is "another key does not open it: sealed" "$rc" 2
docker logs "$b" >"$tmp/log" 2>&1
is "and the log says why" "$(grep -c 'failed to decrypt keys from storage' "$tmp/log" | sed 's/^[1-9].*/yes/')" yes

# A new root token, as the operator page does it, with the recovery key.
sed -i 's/^\( *tls_key_file.*\)$/\1\n  disable_unauthed_generate_root_endpoints = false/' "$tmp/config/config.hcl"
start "$b" "$tmp/seal"
is "it opens again with the right key" "$(settled "$b")" 0
docker exec "$b" bao write -f -format=json sys/generate-root/attempt >"$tmp/attempt.json"
nonce=$(field "$tmp/attempt.json" 'v.get("data", v)["nonce"]')
otp=$(field "$tmp/attempt.json" 'v.get("data", v)["otp"]')
printf %s "$recovery_a" |
  docker exec -i "$b" bao write -format=json sys/generate-root/update "nonce=$nonce" key=- >"$tmp/update.json"
encoded=$(field "$tmp/update.json" 'v.get("data", v)["encoded_token"]')
root=$(python3 -I -c 'import base64, sys
e, o = sys.argv[1:]
print(bytes(a ^ b for a, b in zip(base64.b64decode(e + "=" * (-len(e) % 4)), o.encode())).decode())' "$encoded" "$otp")
as "$root" "$b" token lookup -format=json >"$tmp/lookup.json"
is "the old recovery key makes a new root token after the restore" \
  "$(field "$tmp/lookup.json" 'v["data"]["policies"]')" "['root']"

echo "failures: $failures"
[ "$failures" = 0 ]

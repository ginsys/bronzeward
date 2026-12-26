#!/usr/bin/env bash
# Two OpenBao servers at the pinned image. "other" holds a Transit key. "included" runs the deployment's
# config.hcl plus the transit seal's seal.hcl: restart, the other one stopped, sealed and unreachable, a
# token revoked, expired or not renewable, restore into an empty volume, another key, and what says the
# token is gone. Needs docker, openssl and python3 with PyYAML, and runs for about 20 minutes. Every key
# and token is made here and deleted with the run; none is printed.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(cd "$here/../../../../.." && pwd)
image=$(sed -n 's/^OPENBAO_IMAGE=//p' "$repo/fixtures/versions.env")
run=bw-transit-probe-$$
tmp=$(mktemp -d)
cleanup() {
  docker rm -fv "$run-other" "$run-a" "$run-b" >/dev/null 2>&1 || true
  docker volume rm "$run-other" "$run-a" "$run-b" >/dev/null 2>&1 || true
  docker network rm "$run" >/dev/null 2>&1 || true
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

mkdir "$tmp/tls" "$tmp/othertls" "$tmp/config" "$tmp/otherconfig" "$tmp/seal"
extract() { # <manifest> <key>
  python3 -I -c 'import sys, yaml
print(yaml.safe_load(open(sys.argv[1], encoding="utf-8"))["data"][sys.argv[2]], end="")' "$1" "$2"
}
extract "$repo/deploy/kubernetes/options/openbao/config.yaml" config.hcl >"$tmp/config/config.hcl"
sed -e 's/bronzeward-openbao-0/other-0/' -e 's/bronzeward-openbao\.bronzeward\.svc/other/' \
  "$tmp/config/config.hcl" >"$tmp/otherconfig/config.hcl"
# The component's seal.hcl with this run's address and its private CA, or "public" authorities, or "none":
# no tls_ca_cert line at all.
seal_hcl() { # <key name> [public|none]
  local ca=/seal/ca.crt drop=
  [ "${2-}" != public ] || ca=/etc/ssl/certs/ca-certificates.crt
  [ "${2-}" != none ] || drop='/tls_ca_cert/d'
  extract "$repo/deploy/kubernetes/options/openbao-transit-seal/config.yaml" seal.hcl |
    sed -e 's|https://openbao\.example\.invalid:8200|https://other:8200|' -e "s|\"bronzeward-unseal\"|\"$1\"|" \
      -e "s|/etc/ssl/certs/ca-certificates\.crt|$ca|" -e "$drop" >"$tmp/seal/seal.hcl"
  chmod 644 "$tmp/seal/"*
}

cert() { # <dir> <ca name> <san>
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 -subj "/CN=$2" \
    -keyout "$tmp/$2.key" -out "$1/ca.crt" 2>/dev/null
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj /CN=leaf \
    -keyout "$1/tls.key" -out "$tmp/$2.csr" 2>/dev/null
  printf 'subjectAltName=%s\n' "$3" >"$tmp/$2.san"
  openssl x509 -req -in "$tmp/$2.csr" -CA "$1/ca.crt" -CAkey "$tmp/$2.key" -CAcreateserial -days 1 \
    -extfile "$tmp/$2.san" -out "$1/tls.crt" 2>/dev/null
}
cert "$tmp/tls" ownca "DNS:bronzeward-openbao.bronzeward.svc,IP:127.0.0.1"
cert "$tmp/othertls" otherca "DNS:other,IP:127.0.0.1"
cp "$tmp/othertls/ca.crt" "$tmp/seal/ca.crt"
cat "$tmp/tls/ca.crt" "$tmp/othertls/ca.crt" >"$tmp/seal/both.crt"
# Readable by the container's user. The parent stays 0700, so no other user of the host reads them.
chmod 755 "$tmp"/{tls,othertls,config,otherconfig,seal}
chmod 644 "$tmp"/{tls,othertls}/* "$tmp"/{config,otherconfig}/config.hcl

docker network create "$run" >/dev/null
for v in other a b; do
  docker volume create "$run-$v" >/dev/null
  docker run --rm --user 0 -v "$run-$v:/data" --entrypoint chown "$image" 100:1000 /data
done
common=(--user 100:1000 --read-only --cap-drop ALL --network "$run" --tmpfs /tmp
  -e BAO_ADDR=https://127.0.0.1:8200 -e BAO_CACERT=/tls/ca.crt --entrypoint bao)

rc_of() {
  local rc=0
  "$@" >/dev/null 2>&1 || rc=$?
  echo "$rc"
}
wait_rc() { # <container> <want> <seconds>: the exit code of bao status, once it is the wanted one
  local end=$((SECONDS + $3)) rc
  while :; do
    rc=$(rc_of docker exec "$1" bao status)
    if [ "$rc" = "$2" ] || [ "$SECONDS" -ge "$end" ]; then break; fi
    sleep 1
  done
  echo "$rc"
}
field() { # <json file> <python expression on v>
  python3 -I -c 'import json, sys; v = json.load(open(sys.argv[1])); print(eval(sys.argv[2]))' "$1" "$2"
}
o() { BAO_TOKEN=$oroot docker exec -i -e BAO_TOKEN "$run-other" bao "$@"; }
unseal_other() {
  [ "$(wait_rc "$run-other" 2 60)" = 2 ]
  field "$tmp/oinit.json" 'v["unseal_keys_b64"][0]' | tr -d '\n' |
    docker exec -i "$run-other" bao write sys/unseal key=- >/dev/null
  [ "$(wait_rc "$run-other" 0 60)" = 0 ]
}
docker run -d --name "$run-other" --network-alias other "${common[@]}" -v "$run-other:/openbao/data" \
  -v "$tmp/otherconfig:/openbao/config:ro" -v "$tmp/othertls:/tls:ro" "$image" server \
  -config=/openbao/config/config.hcl >/dev/null
[ "$(wait_rc "$run-other" 2 60)" = 2 ]
docker exec "$run-other" bao operator init -key-shares=1 -key-threshold=1 -format=json >"$tmp/oinit.json"
oroot=$(field "$tmp/oinit.json" 'v["root_token"]')
unseal_other
o secrets enable transit >/dev/null
o write -f transit/keys/bronzeward-unseal >/dev/null
o write -f transit/keys/another >/dev/null
policy() { # <name> <key> <renew yes|no>
  {
    printf 'path "transit/encrypt/%s" { capabilities = ["update"] }\n' "$2"
    printf 'path "transit/decrypt/%s" { capabilities = ["update"] }\n' "$2"
    [ "$3" = no ] || printf 'path "auth/token/renew-self" { capabilities = ["update"] }\n'
  } | o policy write "$1" - >/dev/null
}
policy bronzeward-unseal bronzeward-unseal yes
policy norenew bronzeward-unseal no
policy another another yes
token() { # <period> [policy]: sets VAULT_TRANSIT_SEAL_TOKEN and accessor
  o token create -orphan -no-default-policy -policy="${2:-bronzeward-unseal}" -period="$1" -format=json >"$tmp/token.json"
  VAULT_TRANSIT_SEAL_TOKEN=$(field "$tmp/token.json" 'v["auth"]["client_token"]')
  accessor=$(field "$tmp/token.json" 'v["auth"]["accessor"]')
  printf '%s\n' "$VAULT_TRANSIT_SEAL_TOKEN" >>"$tmp/tokens"
  export VAULT_TRANSIT_SEAL_TOKEN
}
# What the operator page's command shows: the seconds left and whether it was ever renewed, or why not.
life() {
  if o token lookup -format=json -accessor "$accessor" >"$tmp/life" 2>&1; then
    field "$tmp/life" '"%s %s" % (v["data"]["ttl"], "renewed" if v["data"].get("last_renewal_time") else "never")'
  else
    grep -q 'invalid accessor' "$tmp/life" && echo "invalid accessor"
  fi
}
printf '%s\n' "$oroot" >"$tmp/tokens"
: >"$tmp/leaks"
: >"$tmp/volumes"
# Before a container goes: note its volumes and whether its log holds any token made so far. It is stopped
# first, so the log is complete, and a log that cannot be read counts.
drop() { # <a|b|other>
  docker container inspect "$run-$1" >/dev/null 2>&1 || return 0
  docker container inspect --format '{{range .Mounts}}{{if eq .Type "volume"}}{{println .Name}}{{end}}{{end}}' \
    "$run-$1" | sed '/^$/d' >>"$tmp/volumes"
  docker stop "$run-$1" >/dev/null || echo "$1: not stopped" >>"$tmp/leaks"
  docker logs "$run-$1" >"$tmp/droplog" 2>&1 || echo "$1: log not read" >>"$tmp/leaks"
  local found=0
  grep -q -F -f "$tmp/tokens" "$tmp/droplog" || found=$?
  # 1 is no match; a match and a failed search both count.
  [ "$found" = 1 ] || echo "$1: a token in the log, or the search failed ($found)" >>"$tmp/leaks"
  docker rm -fv "$run-$1" >/dev/null
}
caenv=()
start() { # <a|b> [restart policy]
  drop "$1"
  docker run -d --name "$run-$1" --restart "${2:-no}" "${common[@]}" "${caenv[@]}" -e VAULT_TRANSIT_SEAL_TOKEN \
    -v "$run-$1:/openbao/data" -v "$tmp/config:/openbao/config:ro" -v "$tmp/tls:/tls:ro" -v "$tmp/seal:/seal:ro" \
    "$image" server -config=/openbao/config/config.hcl -config=/seal/seal.hcl >/dev/null
}
says() { # <a|b> <pattern>: whether the log holds it
  docker logs "$run-$1" >"$tmp/log" 2>&1 || { echo unreadable; return 0; }
  if grep -q -E "$2" "$tmp/log"; then echo yes; else echo no; fi
}
ends() { # <a|b>: start it and report its exit code
  start "$1"
  timeout 120 docker wait "$run-$1" || echo still-running
}
opens() { # <a|b>
  start "$1"
  wait_rc "$run-$1" 0 60
}

is "the image has public CA certificates" \
  "$(rc_of docker run --rm --entrypoint test "$image" -s /etc/ssl/certs/ca-certificates.crt)" 0

token 768h
is "a new 768h token has never been renewed" "$(life | cut -d' ' -f2)" never
seal_hcl bronzeward-unseal public
is "with only public authorities, a private CA is refused" "$(ends a)" 1
is "and the log says why" "$(says a 'x509: certificate signed by unknown authority')" yes

seal_hcl bronzeward-unseal none
is "with no tls_ca_cert and the pod's own BAO_CACERT, a private CA is refused" "$(ends a)" 1
is "and the log says why" "$(says a 'x509: certificate signed by unknown authority')" yes
caenv=(-e BAO_CACERT=/seal/both.crt)
start a
is "with no tls_ca_cert, BAO_CACERT decides whom the seal trusts" "$(wait_rc "$run-a" 2 60)" 2
caenv=()

seal_hcl bronzeward-unseal
start a
is "before init it is not ready" "$(wait_rc "$run-a" 2 60)" 2
is "the seal from the second file is in use" \
  "$(docker exec "$run-a" bao status 2>/dev/null | sed -n 's/^Seal Type *//p')" transit
docker exec "$run-a" bao operator init -recovery-shares=1 -recovery-threshold=1 -format=json >"$tmp/init.json"
root=$(field "$tmp/init.json" 'v["root_token"]')
printf '%s\n' "$root" >>"$tmp/tokens"
is "init unseals it" "$(wait_rc "$run-a" 0 60)" 0
a() { BAO_TOKEN=$root docker exec -e BAO_TOKEN "$run-a" bao "$@"; }
a secrets enable -path=probe kv >/dev/null
a kv put probe/marker value=before-backup >/dev/null
# shellcheck disable=SC2016 # expanded in the container
BAO_TOKEN=$root docker exec -e BAO_TOKEN "$run-a" sh -c \
  'bao operator raft snapshot save /openbao/data/s >&2 && cat /openbao/data/s && rm /openbao/data/s' >"$tmp/snap"
read -r ttl renewed <<<"$(life)"
is "OpenBao renewed its token at the start" "$renewed" renewed
is "and more than 200h are left" "$((ttl > 720000))" 1

docker restart "$run-a" >/dev/null
is "after a restart it unlocks itself" "$(wait_rc "$run-a" 0 60)" 0
is "and the value reads" "$(a kv get -field=value probe/marker)" before-backup
o write -f transit/keys/bronzeward-unseal/rotate >/dev/null
docker restart "$run-a" >/dev/null
is "after the other key is rotated, a restart unlocks it" "$(wait_rc "$run-a" 0 60)" 0

docker stop "$run-other" >/dev/null
sleep 5
is "the other one stopping does not seal a running one" "$(rc_of docker exec "$run-a" bao status)" 0
drop a
is "a restart while the other one is unreachable ends the server" "$(ends a)" 1
is "and the log says why" "$(says a 'Error configuring seal "transit".*dial tcp')" yes

docker start "$run-other" >/dev/null
[ "$(wait_rc "$run-other" 2 60)" = 2 ]
start a on-failure
sleep 20
is "with the other one sealed it is not unsealed" "$([ "$(rc_of docker exec "$run-a" bao status)" = 0 ] || echo yes)" yes
is "and the log says why" "$(says a 'Vault is sealed')" yes
unseal_other
is "once the other is unsealed it unlocks itself, with no command" "$(wait_rc "$run-a" 0 120)" 0
drop a

o token revoke -accessor "$accessor" >/dev/null
is "a revoked token does not open it" "$(ends a)" 1
is "and the log says why" "$(says a 'permission denied')" yes
is "the lookup says the token is gone" "$(life)" "invalid accessor"
token 768h
is "a new token opens it" "$(opens a)" 0
is "and the value reads" "$(a kv get -field=value probe/marker)" before-backup
drop a

token 20s
is "a 20s token opens it" "$(opens a)" 0
drop a
sleep 30
is "stopped for longer than the token had left, it is gone" "$(life)" "invalid accessor"
is "and it does not open" "$(ends a)" 1

token 40s
is "a 40s token opens it" "$(opens a)" 0
low=40
end=$((SECONDS + 100))
while [ "$SECONDS" -lt "$end" ]; do
  read -r ttl _ <<<"$(life)"
  [ "$ttl" -ge "$low" ] || low=$ttl
  sleep 2
done
echo "# lowest time left seen: ${low}s of 40s"
is "running past the period keeps the token" "$(life | cut -d' ' -f2)" renewed
is "and its time left stays above a fifth of its lifetime" "$((low > 8))" 1
drop a
is "and a restart opens it" "$(opens a)" 0
drop a

token 90s
is "a 90s token opens it" "$(opens a)" 0
sleep 50
docker stop "$run-other" >/dev/null
sleep 20
docker start "$run-other" >/dev/null
unseal_other
sleep 100
is "the other one gone for 20s and back in time keeps the token" "$(life | cut -d' ' -f2)" renewed
docker stop "$run-other" >/dev/null
sleep 100
docker start "$run-other" >/dev/null
unseal_other
is "cut off for longer than the period, the token is gone" "$(life)" "invalid accessor"
is "while it keeps running unsealed" "$(rc_of docker exec "$run-a" bao status)" 0
is "with no log line about a renewal" "$(says a 'renew')" no
drop a
is "and the next restart does not open" "$(ends a)" 1

token 40s norenew
is "a token that may not renew itself opens it" "$(opens a)" 0
sleep 50
is "and it runs out" "$(life)" "invalid accessor"
is "with no log line about a renewal" "$(says a 'renew')" no
drop a

token 768h
start b
[ "$(wait_rc "$run-b" 2 60)" = 2 ]
docker exec "$run-b" bao operator init -recovery-shares=1 -recovery-threshold=1 -format=json >"$tmp/binit.json"
is "a second one, with an empty volume, unlocks itself" "$(wait_rc "$run-b" 0 60)" 0
field "$tmp/binit.json" 'v["root_token"]' >>"$tmp/tokens"
docker exec -i "$run-b" sh -c 'cat >/openbao/data/r' <"$tmp/snap"
rc=0
BAO_TOKEN=$(field "$tmp/binit.json" 'v["root_token"]') docker exec -e BAO_TOKEN "$run-b" \
  bao operator raft snapshot restore -force /openbao/data/r || rc=$?
is "snapshot restore -force is accepted" "$rc" 0
docker exec "$run-b" rm /openbao/data/r
b() { BAO_TOKEN=$root docker exec -e BAO_TOKEN "$run-b" bao "$@"; }
is "after the restore it is unsealed" "$(wait_rc "$run-b" 0 60)" 0
is "the restored value reads with the old token" "$(b kv get -field=value probe/marker 2>&1)" before-backup
docker restart "$run-b" >/dev/null
is "the restored one unlocks itself after a restart" "$(wait_rc "$run-b" 0 60)" 0

is "no health warning while the token lives" "$(says b 'failed to encrypt seal health test value')" no
o token revoke -accessor "$accessor" >/dev/null
end=$((SECONDS + 660))
until [ "$(says b 'failed to encrypt seal health test value')" = yes ] || [ "$SECONDS" -ge "$end" ]; do
  sleep 30
done
is "within 11 minutes of a revoked token the log warns" \
  "$(says b 'failed to encrypt seal health test value')" yes
is "and it is still unsealed" "$(rc_of docker exec "$run-b" bao status)" 0

seal_hcl another
token 768h another
start b
sleep 15
is "another key does not open it: sealed" "$(rc_of docker exec "$run-b" bao status)" 2
is "and the log says why" "$(says b 'failed to decrypt keys from storage')" yes

drop a
drop b
drop other
is "no log held a token" "$(wc -l <"$tmp/leaks")" 0
docker volume rm "$run-other" "$run-a" "$run-b" >/dev/null
docker volume ls -q >"$tmp/after"
is "the containers had volumes" "$([ -s "$tmp/volumes" ] && echo yes)" yes
is "and none of them is left" "$(grep -c -x -F -f "$tmp/volumes" "$tmp/after" || true)" 0
echo "failures: $failures"
[ "$failures" = 0 ]

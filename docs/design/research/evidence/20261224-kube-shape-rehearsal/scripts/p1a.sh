#!/usr/bin/env bash
# The services: PostgreSQL 17.12 under CloudNativePG, and OpenBao 2.7.4 as kube runs it
# (chart 0.30.9, three raft pods, static seal, one address under its own certificate name).
set -euo pipefail
. "$(dirname "$0")/env.sh"
mkdir -p -m 700 "$W/secrets"
s=$W/secrets
if [ "${1:-}" != init ]; then # "init" goes on from services that are already applied
(
	umask 077
	openssl rand -hex 24 | tr -d '\n' >"$s/db-password"
	openssl rand -hex 32 | tr -d '\n' >"$s/seal-key"
	openssl rand -hex 24 | tr -d '\n' >"$s/admin-password"
)

say "PostgreSQL"
k create namespace db
k -n db create secret generic pg-app --type=kubernetes.io/basic-auth \
	--from-literal=username=bronzeward --from-file=password="$s/db-password"
k apply -f - <<'EOF'
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata: {name: pg, namespace: db}
spec:
  instances: 1
  imageName: ghcr.io/cloudnative-pg/postgresql:17.12-system-bookworm@sha256:dec0122a759c4b9d3d11d96e8ad6cb11f17e8d81ae2f303d82d4badd23c4277e
  storage: {size: 2Gi}
  bootstrap:
    initdb: {database: bronzeward, owner: bronzeward, secret: {name: pg-app}}
EOF

say "OpenBao"
k create namespace openbao
k -n openbao create secret generic openbao-seal --from-file=key="$s/seal-key"
k -n openbao create secret generic openbao-tls --from-file=tls.crt="$W/pki/openbao.crt" \
	--from-file=tls.key="$W/pki/openbao.key" --from-file=ca.crt="$W/pki/ca.crt"
k apply -f "$L/openbao.yaml"

fi
k -n db wait --for=condition=Ready cluster.postgresql.cnpg.io/pg --timeout=600s
# The chart starts the second pod only once the first is Ready, so the first is initialised alone.
k -n openbao wait --for=create pod/openbao-0 --timeout=300s
k -n openbao wait --for=jsonpath='{.status.phase}'=Running pod/openbao-0 --timeout=300s
sleep 10
(umask 077 && k -n openbao exec openbao-0 -- env BAO_CACERT=/openbao/tls/ca.crt bao operator init -recovery-shares=1 -recovery-threshold=1 -format=json >"$s/init.json")
for i in 0 1 2; do
	k -n openbao wait --for=create pod/openbao-$i --timeout=300s
	k -n openbao wait --for=condition=Ready pod/openbao-$i --timeout=300s
done
ok "three OpenBao pods ready, unsealed by the static seal"
k -n openbao get pods -L openbao-active -o wide | tee "$ev/openbao-pods.txt"

say "the administrator: a userpass login with the script's rights and no more; the root token revoked"
bao=$(mise which bao)
mkdir -p "$s/bao-home"
git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$tag" https://github.com/ginsys/bronzeward/ "$W/clone"
b() { env -u VAULT_TOKEN -u BAO_TOKEN -u VAULT_ADDR HOME="$s/bao-home" BAO_ADDR="https://$bao_ip:8200" \
	BAO_TLS_SERVER_NAME="$bao_host" BAO_CACERT="$W/pki/ca.crt" "$bao" "$@"; }
b version
python3 -I -c 'import json,sys; sys.stdout.write(json.load(open(sys.argv[1]))["root_token"])' "$s/init.json" |
	b login -no-print -
b operator raft list-peers
b policy write bw-setup-rights "$W/clone/deploy/kubernetes/options/openbao-setup/operator-rights.hcl"
b auth enable userpass
b write auth/userpass/users/admin password=- token_policies=bw-setup-rights <"$s/admin-password"
# A second login for the snapshot of p3b-backup.sh, as kube's snapshot agent has one.
printf 'path "sys/storage/raft/snapshot" { capabilities = ["read"] }\n' | b policy write bw-snapshot -
b write auth/userpass/users/backup password=- token_policies=bw-snapshot <"$s/admin-password"
b token revoke -self
if b token lookup >/dev/null 2>&1; then die "the root token still works"; fi
ok "the root token is revoked"
b login -no-print -method=userpass username=admin password=- <"$s/admin-password"
b token lookup -format=json | jq -c '.data | {display_name, policies}'

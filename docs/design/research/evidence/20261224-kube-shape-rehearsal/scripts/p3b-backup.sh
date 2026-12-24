#!/usr/bin/env bash
# Backup and loss: a record, the backups (database first, OpenBao no earlier), a second record,
# then both services deleted with their volumes. Needs h-recovery signed in.
set -euo pipefail
. "$(dirname "$0")/env.sh"
s=$W/secrets
ctl() { bash "$L/ctl.sh" h-recovery "$@"; }
add() { ctl cluster add --name "$1" --endpoint "https://$1.rehearsal.test:6443" --contract v1.14 --talos-cluster-id "$(openssl rand -base64 32)"; }
bao=$(mise which bao)
b() { env -u VAULT_TOKEN -u BAO_TOKEN -u VAULT_ADDR HOME="$s/bao-backup" BAO_ADDR="https://$bao_ip:8200" \
	BAO_TLS_SERVER_NAME="$bao_host" BAO_CACERT="$W/pki/ca.crt" "$bao" "$@"; }

say "a record before the backups"
add before-backup

say "backups: the database, then OpenBao"
db_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
(umask 077 && k -n db exec pg-1 -c postgres -- pg_dump -Fc bronzeward >"$s/db.dump")
mkdir -p "$s/bao-backup"
b login -no-print -method=userpass username=backup password=- <"$s/admin-password"
bao_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
b operator raft snapshot save "$s/bao.snap"
(cd "$s" && wc -c db.dump bao.snap)
printf 'db_at=%s\nbao_at=%s\ndb_sha=%s\nbao_sha=%s\n' "$db_at" "$bao_at" "$(sha256sum "$s/db.dump" | cut -c1-16)" \
	"$(sha256sum "$s/bao.snap" | cut -c1-16)" | tee "$W/backup.env"

say "a record after the backups"
add after-backup
ctl cluster list | tee "$ev/clusters-before-loss.txt"

say "stop Bronzeward, then delete both services and their data"
k -n "$ns" patch resourcesetinputprovider bronzeward --type=merge -p '{"spec":{"defaultValues":{"stopped":true}}}'
k -n "$ns" wait --for=delete pod -l app.kubernetes.io/name=bronzeward --timeout=300s
echo "stopped_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)" >>"$W/backup.env"
k -n db delete cluster.postgresql.cnpg.io/pg --wait=true --interactive=false
k -n db delete pvc --all --wait=true --interactive=false
k -n flux-system delete helmrelease openbao --wait=true --interactive=false
k -n openbao delete pvc --all --wait=true --interactive=false
k -n db get pods,pvc
k -n openbao get pods,pvc
ok "database and OpenBao gone, with their volumes"

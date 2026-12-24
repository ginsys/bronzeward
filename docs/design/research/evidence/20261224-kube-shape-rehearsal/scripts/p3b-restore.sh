#!/usr/bin/env bash
# Restore and recovery: both services made empty again and restored, Bronzeward started for recovery,
# the entry, a normal start, the exit. The row made after the backup is gone.
set -euo pipefail
. "$(dirname "$0")/env.sh"
s=$W/secrets
. "$W/backup.env"
: "${db_at:?}" "${bao_at:?}" "${db_sha:?}" "${bao_sha:?}" "${stopped_at:?}"
ctl() { bash "$L/ctl.sh" h-recovery "$@"; }
bao=$(mise which bao)
b() { env -u VAULT_TOKEN -u BAO_TOKEN -u VAULT_ADDR HOME="$s/bao-restore" BAO_ADDR="https://$bao_ip:8200" \
	BAO_TLS_SERVER_NAME="$bao_host" BAO_CACERT="$W/pki/ca.crt" "$bao" "$@"; }
param() { k -n "$ns" patch resourcesetinputprovider bronzeward --type=merge -p "{\"spec\":{\"defaultValues\":$1}}"; }

say "empty services again"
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
k apply -f "$L/openbao.yaml"
k -n db wait --for=condition=Ready cluster.postgresql.cnpg.io/pg --timeout=600s
k -n openbao wait --for=create pod/openbao-0 --timeout=300s
k -n openbao wait --for=jsonpath='{.status.phase}'=Running pod/openbao-0 --timeout=300s
sleep 10

say "restore the database"
k -n db exec -i pg-1 -c postgres -- pg_restore -d bronzeward --clean --if-exists --exit-on-error <"$s/db.dump"

say "restore OpenBao"
(umask 077 && k -n openbao exec openbao-0 -- env BAO_CACERT=/openbao/tls/ca.crt bao operator init -recovery-shares=1 -recovery-threshold=1 -format=json >"$s/init2.json")
for i in 0 1 2; do
	k -n openbao wait --for=create pod/openbao-$i --timeout=300s
	k -n openbao wait --for=condition=Ready pod/openbao-$i --timeout=300s
done
mkdir -p "$s/bao-restore"
python3 -I -c 'import json,sys; sys.stdout.write(json.load(open(sys.argv[1]))["root_token"])' "$s/init2.json" |
	b login -no-print -
b operator raft snapshot restore -force "$s/bao.snap"
rm -rf "$s/bao-restore"
sleep 15
for i in 0 1 2; do k -n openbao wait --for=condition=Ready pod/openbao-$i --timeout=300s; done
b status | sed -n '1,20p'

say "the new database has a new authority: the pod's bundle is written again"
k -n db get secret pg-ca -o json | jq -r '.data["ca.crt"]' | base64 -d >"$W/cnpg-ca.crt"
cat "$W/pki/ca.crt" "$W/cnpg-ca.crt" >"$W/bundle.crt"
k -n "$ns" create secret generic bronzeward-ca-bundle --from-file=ca.crt="$W/bundle.crt" --dry-run=client -o yaml | k apply --server-side --force-conflicts -f -

say "start for recovery"
param '{"stopped":false,"recoveryStart":true}'
k -n "$ns" wait --for=create pod -l app.kubernetes.io/name=bronzeward --timeout=300s
k -n "$ns" rollout status deployment/bronzeward --timeout=300s
ctl cluster list || true
printf 'y\n' | ctl recovery enter --stopped-at "$stopped_at" --reason "rehearsal: database and OpenBao restored" \
	--restored "family=database,backup=db.dump sha256:$db_sha,taken-at=$db_at" \
	--restored "family=provider,backup=bao.snap sha256:$bao_sha,taken-at=$bao_at" | tee "$ev/recovery-entry.txt"

say "a normal start, then the exit"
param '{"recoveryStart":false}'
k -n "$ns" wait --for=jsonpath='{.spec.template.spec.containers[?(@.name=="server")].command[4]}'= deployment/bronzeward --timeout=60s 2>/dev/null || sleep 30
k -n "$ns" rollout status deployment/bronzeward --timeout=300s
ctl recovery status | tee "$ev/recovery-status.txt"
printf 'y\n' | ctl recovery exit | tee "$ev/recovery-exit.txt"
ctl recovery status
ctl cluster list | tee "$ev/clusters-after-restore.txt"
grep -q before-backup "$ev/clusters-after-restore.txt" || die "the record made before the backup is missing"
! grep -q after-backup "$ev/clusters-after-restore.txt" || die "the record made after the backup is still there"
ok "restored: the earlier record is there, the later one is gone, recovery entered and left"

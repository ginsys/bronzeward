#!/usr/bin/env bash
# The database archived and backed up by CloudNativePG's Barman Cloud plugin to an S3 store,
# lost, restored to a chosen time into a new cluster, then Bronzeward's recovery. barman.sh [restore]
# ("restore" goes on once the backup exists and the chosen time is written).
set -euo pipefail
. "$(dirname "$0")/env.sh"
. "$L/idp-api.sh"
. "$W/idp.env"
: "${groups_target:?}"
s=$W/secrets
s3=$name-s3
s3_ip=10.73.0.103
image=ghcr.io/versity/versitygw:v1.12.0
pg_image=ghcr.io/cloudnative-pg/postgresql:17.12-system-bookworm@sha256:dec0122a759c4b9d3d11d96e8ad6cb11f17e8d81ae2f303d82d4badd23c4277e
ctl() { bash "$L/ctl.sh" h-recovery "$@"; }
add() { ctl cluster add --name "$1" --endpoint "https://$1.rehearsal.test:6443" --contract v1.14 --talos-cluster-id "$(openssl rand -base64 32)"; }
sql() { k -n db exec pg-1 -c postgres -- psql -d bronzeward -Atc "$1"; }
param() { k -n "$ns" patch resourcesetinputprovider bronzeward --type=merge -p "{\"spec\":{\"defaultValues\":$1}}"; }

if [ "${1:-}" != restore ]; then
	say "the groups action back, and h-recovery signed in with its groups again"
	docker start "$name-idpgroups" >/dev/null
	api PUT /v2/actions/executions \
		"{\"condition\":{\"function\":{\"name\":\"preaccesstoken\"}},\"targets\":[\"$groups_target\"]}" >/dev/null
	bash "$L/device.sh" h-recovery
	ctl whoami

	say "cert-manager 1.22.0, the Barman Cloud plugin 0.16.0"
	k apply --server-side -f "$DL/cert-manager.yaml" >/dev/null
	k -n cert-manager wait --for=condition=Available deployment --all --timeout=600s
	k apply --server-side -f "$DL/barman-plugin.yaml" >/dev/null
	k -n cnpg-system wait --for=condition=Available deployment --all --timeout=600s

	say "an S3 store beside the cluster"
	docker image inspect "$image" >/dev/null 2>&1 || printf '%s\n' "$image" >>"$W/images.pulled"
	(
		umask 077
		openssl rand -hex 24 | tr -d '\n' >"$s/s3-secret"
		printf 'ROOT_ACCESS_KEY=lab\nROOT_SECRET_KEY=%s\n' "$(cat "$s/s3-secret")" >"$s/s3.env"
	)
	mkdir -p "$W/s3/bronzeward"
	docker rm -f "$s3" >/dev/null 2>&1 || true # this script's own store from an earlier try
	k -n db delete secret s3 --ignore-not-found --interactive=false
	docker run -d --name "$s3" --network "$name" --ip "$s3_ip" --user "$(id -u):$(id -g)" \
		--env-file "$s/s3.env" -v "$W/s3:/data" "$image" posix /data >/dev/null
	k -n db create secret generic s3 --from-literal=key=lab --from-file=secret="$s/s3-secret"
	cat >"$W/objectstore.yaml" <<EOF
apiVersion: barmancloud.cnpg.io/v1
kind: ObjectStore
metadata: {name: bronzeward-backup, namespace: db}
spec:
  configuration:
    destinationPath: s3://bronzeward/
    endpointURL: http://$s3_ip:7070
    s3Credentials:
      accessKeyId: {name: s3, key: key}
      secretAccessKey: {name: s3, key: secret}
EOF
	k apply --server-side -f "$W/objectstore.yaml"
	k -n db patch cluster.postgresql.cnpg.io pg --type=merge \
		-p '{"spec":{"plugins":[{"name":"barman-cloud.cloudnative-pg.io","isWALArchiver":true,"parameters":{"barmanObjectName":"bronzeward-backup"}}]}}'
	sleep 20
	k -n db wait --for=condition=Ready cluster.postgresql.cnpg.io/pg --timeout=600s
	k -n db wait --for=condition=ContinuousArchiving cluster.postgresql.cnpg.io/pg --timeout=600s

	say "a ScheduledBackup that runs at once"
	k apply -f - <<'EOF'
apiVersion: postgresql.cnpg.io/v1
kind: ScheduledBackup
metadata: {name: bronzeward, namespace: db}
spec:
  schedule: "0 0 3 * * *"
  immediate: true
  cluster: {name: pg}
  method: plugin
  pluginConfiguration: {name: barman-cloud.cloudnative-pg.io}
EOF
	k -n db wait --for=create backup.postgresql.cnpg.io -l cnpg.io/scheduled-backup=bronzeward --timeout=120s
	k -n db wait --for=jsonpath='{.status.phase}'=completed backup.postgresql.cnpg.io -l cnpg.io/scheduled-backup=bronzeward --timeout=600s
	k -n db get backup.postgresql.cnpg.io -o wide | tee "$ev/barman-backup.txt"

	say "a record, the chosen time, a second record"
	add before-time
	sleep 5
	target=$(date -u +%Y-%m-%dT%H:%M:%SZ)
	sleep 5
	add after-time
	ctl cluster list | tee "$ev/barman-before-loss.txt"
	segment=$(sql 'select pg_walfile_name(pg_switch_wal())')
	for _ in $(seq 60); do
		[[ $(sql 'select coalesce(last_archived_wal, $$$$) from pg_stat_archiver') < $segment ]] || break
		sleep 5
	done
	echo "chosen time $target; archived up to $(sql 'select last_archived_wal from pg_stat_archiver') (wanted $segment)"
	echo "$target" >"$W/barman-target"
fi
target=$(cat "$W/barman-target")

say "stop Bronzeward, then delete the database cluster and its volume"
param '{"stopped":true}'
k -n "$ns" wait --for=delete pod -l app.kubernetes.io/name=bronzeward --timeout=300s
stopped_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
k -n db delete scheduledbackup.postgresql.cnpg.io/bronzeward --interactive=false
k -n db delete cluster.postgresql.cnpg.io/pg --wait=true --interactive=false
k -n db delete pvc --all --wait=true --interactive=false

say "a new cluster, restored from the store to $target"
cat >"$W/pg-restored.yaml" <<EOF
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata: {name: pg, namespace: db}
spec:
  instances: 1
  imageName: $pg_image
  storage: {size: 2Gi}
  bootstrap:
    recovery:
      source: origin
      database: bronzeward
      owner: bronzeward
      secret: {name: pg-app}
      recoveryTarget: {targetTime: "$target"}
  externalClusters:
    - name: origin
      plugin:
        name: barman-cloud.cloudnative-pg.io
        parameters: {barmanObjectName: bronzeward-backup, serverName: pg}
EOF
k apply -f "$W/pg-restored.yaml"
k -n db wait --for=condition=Ready cluster.postgresql.cnpg.io/pg --timeout=600s

say "the new cluster's authority into caBundleSecret"
k -n db get secret pg-ca -o json | jq -r '.data["ca.crt"]' | base64 -d >"$W/cnpg-ca.crt"
cat "$W/pki/ca.crt" "$W/cnpg-ca.crt" >"$W/bundle.crt"
k -n "$ns" create secret generic bronzeward-ca-bundle --from-file=ca.crt="$W/bundle.crt" --dry-run=client -o yaml |
	k apply --server-side --force-conflicts -f -

say "start for recovery, the entry, a normal start, the exit"
param '{"stopped":false,"recoveryStart":true}'
k -n "$ns" wait --for=create pod -l app.kubernetes.io/name=bronzeward --timeout=300s
k -n "$ns" rollout status deployment/bronzeward --timeout=300s
printf 'y\n' | ctl recovery enter --stopped-at "$stopped_at" --reason "rehearsal: database restored to a chosen time" \
	--restored "family=database,backup=barman pg to $target,taken-at=$target" | tee "$ev/barman-entry.txt"
param '{"recoveryStart":false}'
sleep 30
k -n "$ns" rollout status deployment/bronzeward --timeout=300s
ctl recovery status | tee "$ev/barman-status.txt"
printf 'y\n' | ctl recovery exit | tee "$ev/barman-exit.txt"
ctl cluster list | tee "$ev/barman-after-restore.txt"
grep -q before-time "$ev/barman-after-restore.txt" || die "the record made before the chosen time is missing"
! grep -q after-time "$ev/barman-after-restore.txt" || die "the record made after the chosen time is still there"
ok "restored to the chosen time: the earlier record is there, the later one is not"

#!/usr/bin/env bash
# The slow initialisation test (ginsys/bronzeward#1610, ginsys/bronzeward#1606; docs/spec/
# kubernetes-deployment.md §10): on a throwaway Talos cluster in Docker, two installations through the
# ResourceSet, OpenBao left uninitialised until every Flux timeout has passed, then set up, one by
# hand and one by the setup Job. Both must become ready with nothing applied or reconciled, and no pod
# replaced or restarted.
#
#   slow-init-cluster.sh WORK        build, create the cluster, run, tear down
#   slow-init-cluster.sh down WORK   tear down what a killed run left; refuses a WORK no run marked
#
# WORK is a new or empty directory on disk; the evidence is left in WORK/evidence. BW_SLOW_INIT_NAME
# names the cluster (default bw-slow-init). Needs Docker, mise, kubectl, openssl, curl and python3,
# about 8 GiB of free memory and about an hour. It builds into build/ and dist/ as mise run package
# does, and leaves them there. Every key and password of the run is synthetic. It is not a CI job: it
# needs a privileged cluster.
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
self=$repo/scripts/test/slow-init-cluster.sh
files=$repo/scripts/test/slow-init
observe() { python3 -I "$files/observe.py" "$@"; }
name=${BW_SLOW_INIT_NAME:-bw-slow-init}
# Fixed, because scripts/test/slow-init/*.yaml name the registry.
subnet=10.62.0.0/24
node=10.62.0.2
registry_ip=10.62.0.100
version=v0.0.0-alpha.1
namespaces="bronzeward bronzeward-job"
marker=slow-init-cluster.name # in WORK: the run's cluster name

say() { echo "== $(date -u +%H:%M:%S) $*"; }
ok() { echo "ok - $1"; }
die() {
	echo "not ok - $1" >&2
	exit 1
}
# A finding: the run goes on, to collect what it can, and fails at its end.
failed=0
finding() {
	echo "not ok - $1" >&2
	failed=1
}
pin() { # <file> <name>
	local value
	value=$(sed -n "s/^$2=//p" "$repo/$1")
	[ -n "$value" ] || die "no $2 in $1"
	printf '%s\n' "$value"
}
talos_image=$(pin fixtures/versions.env TALOS_IMAGE)

# Removes what the run made, then its mark, so that a second `down` removes nothing. While a
# container or network is left, or Docker does not answer, the run's files stay for another `down`.
down() {
	local left nets
	set +e
	[ -z "${child:-}" ] || {
		kill "$child" 2>/dev/null
		wait "$child" 2>/dev/null
	}
	say "tear down"
	docker rm -f -v "$name-registry" >/dev/null 2>&1
	[ ! -x "$work/talosctl" ] || [ ! -d "$work/talos-state" ] ||
		"$work/talosctl" cluster destroy --name "$name" --state "$work/talos-state" --force
	docker ps -aq --filter "name=^$name-" | xargs -r docker rm -f -v >/dev/null
	docker network rm "$name" >/dev/null 2>&1
	left=$(docker ps -aq --filter "name=^$name-") && nets=$(docker network ls -q --filter "name=^$name\$") &&
		[ -z "$left$nets" ] || {
		echo "not ok - containers or the network of $name are left: run down again" >&2
		return 1
	}
	echo "left: no container, no network"
	[ ! -f "$work/images.built" ] || xargs -r docker rmi <"$work/images.built" >/dev/null 2>&1
	[ ! -f "$work/talos-image.pulled" ] || docker rmi "$talos_image" >/dev/null 2>&1
	# The audit logs stay with the run's log and states, so that a check can be read again without a
	# cluster. They hold request metadata, no request body.
	rm -rf "${work:?}"/{talos-state,kubeconfig,talosconfig,secrets,pki,images,stage,talosctl,crds,patch.yaml,cache,"$marker"}
}

case ${1:-} in
down)
	work=$(cd "${2:?usage: slow-init-cluster.sh down WORK}" && pwd)
	[ -s "$work/$marker" ] || die "$work holds no run of this test: nothing removed"
	name=$(cat "$work/$marker")
	down || exit 1
	exit 0
	;;
inner)
	work=$2
	[ -s "$work/$marker" ] || die "run it without inner"
	;;
*)
	mkdir -p "${1:?usage: slow-init-cluster.sh WORK}"
	work=$(cd "$1" && pwd)
	[ -z "$(ls -A "$work")" ] || die "$work is not empty"
	# Before the trap: the teardown removes only what this run makes.
	left=$(docker ps -aq --filter "name=^$name-")
	[ -z "$left" ] || die "containers named $name-* exist"
	! docker network inspect "$name" >/dev/null 2>&1 || die "the network $name exists"
	# The run's first write: down removes nothing from a directory without it.
	printf '%s\n' "$name" >"$work/$marker"
	child=
	trap 'down || exit 1' EXIT
	trap 'exit 130' INT TERM
	timeout --kill-after=60 80m bash "$self" inner "$work" &
	child=$!
	status=0
	wait "$child" || status=$?
	child=
	exit "$status"
	;;
esac

# Everything below is the run itself.
export KUBECONFIG=$work/kubeconfig TALOSCONFIG=$work/talosconfig KUBECTL_KUBERC=false
ev=$work/evidence
secrets=$work/secrets
mkdir -p "$ev" "$work/audit" "$work/pki"
mkdir -m 700 "$secrets"
(umask 077 && : >"$secrets/values")
cd "$repo" # where mise's shims read their versions from
exec > >(tee -a "$work/run.log") 2>&1

k() { kubectl --kubeconfig "$work/kubeconfig" "$@"; }
talosctl() { "$work/talosctl" "$@"; }

watcher=
trap '[ -z "$watcher" ] || kill "$watcher" 2>/dev/null || true' EXIT

fetch() { # <url> <sha256> <file>
	curl -sSfL --retry 3 --max-time 300 -o "$3" "$1"
	echo "$2  $3" | sha256sum --check --quiet || die "$3 is not the pinned file"
}

say "tools and manifests"
fetch "$(pin fixtures/versions.env TALOSCTL_URL)" "$(pin fixtures/versions.env TALOSCTL_SHA256)" "$work/talosctl"
chmod +x "$work/talosctl"
mkdir "$work/crds"
for n in CNPG GATEWAY FLUX_OPERATOR FLUX; do
	fetch "$(pin deploy/kubernetes-versions.env ${n}_CRDS_URL)" "$(pin deploy/kubernetes-versions.env ${n}_CRDS_SHA256)" "$work/crds/$n.yaml"
done
fetch https://raw.githubusercontent.com/rancher/local-path-provisioner/v0.0.39/deploy/local-path-storage.yaml \
	6e588dc255fea9799e13e5d34336fbd84fe1d9a9700acf61c6dd6138cc754103 "$work/crds/local-path.yaml"

say "the release's archives and images, built from $(git -C "$repo" rev-parse HEAD)"
build() { # <mise task>
	BW_VERSION=$version BW_IMAGES_DIR="$work/images" mise run "$1" >>"$work/build.log" 2>&1 || {
		tail -30 "$work/build.log"
		die "mise run $1 failed"
	}
}
build package
build images

say "cluster"
cat >"$work/patch.yaml" <<EOF
apiVersion: v1alpha1
kind: UserVolumeConfig
name: local-path-provisioner
volumeType: directory
---
apiVersion: v1alpha1
kind: RegistryMirrorConfig
name: bw.local
endpoints:
  - url: http://$registry_ip:5000
EOF
docker image inspect "$talos_image" >/dev/null 2>&1 || : >"$work/talos-image.pulled"
talosctl cluster create docker --name "$name" --state "$work/talos-state" --subnet "$subnet" \
	--image "$talos_image" --kubernetes-version "$(pin fixtures/versions.env KUBERNETES_VERSION)" \
	--workers 1 --memory-controlplanes 2GiB --memory-workers 6GiB \
	--config-patch "@$work/patch.yaml" --talosconfig-destination "$work/talosconfig"
[ "$(k get nodes -o name | grep -c "/$name-")" = 2 ] || die "the kubeconfig is not this cluster's"

say "registry, images and the deployment artifact"
docker run -d --name "$name-registry" --network "$name" --ip "$registry_ip" -p 127.0.0.1::5000 \
	"$(pin packaging/versions.env REGISTRY_IMAGE)" >/dev/null
port=$(docker port "$name-registry" 5000/tcp | sed -n '1s/.*://p')
for _ in $(seq 50); do
	curl -fsS "http://127.0.0.1:$port/v2/" >/dev/null 2>&1 && break
	sleep 0.2
done
push_image() { # <server|web> <repository>: prints the reference the cluster pulls, by digest
	local local_ref=127.0.0.1:$port/$2:$version digest
	docker load -q -i "$work/images/$1.tar" >&2
	docker tag "bw-images-test/$1:${version#v}" "$local_ref"
	printf '%s\n' "bw-images-test/$1:${version#v}" "$local_ref" >>"$work/images.built"
	digest=$(docker push "$local_ref" | sed -n 's/.*digest: \(sha256:[0-9a-f]*\).*/\1/p' | tail -1)
	[ -n "$digest" ] || die "no digest for $2"
	printf 'bw.local/%s@%s\n' "$2" "$digest"
}
server=$(push_image server bronzeward)
web=$(push_image web bronzeward-web)
# Staged as scripts/release/artifact.sh stages it; pushed unsigned and without its licence annotation.
mkdir "$work/stage"
cp -R "$repo/deploy/kubernetes/." "$work/stage/"
python3 -I "$repo/scripts/release/fill-resourceset.py" --tag "$version" --server-image "$server" \
	--web-image "$web" --output "$work/stage/install/resourceset.yaml"
chmod -R u=rwX,go=rX "$work/stage"
flux push artifact "oci://127.0.0.1:$port/bronzeward/deploy:$version" --path="$work/stage" --reproducible \
	--insecure-registry --source=https://github.com/ginsys/bronzeward \
	--revision="$version@sha1:$(git -C "$repo" rev-parse HEAD)"

say "operators and storage"
sed 's|/opt/local-path-provisioner|/var/mnt/local-path-provisioner|g' "$work/crds/local-path.yaml" >"$work/crds/local-path-talos.yaml"
k apply -f "$work/crds/local-path-talos.yaml" >/dev/null
k label namespace local-path-storage pod-security.kubernetes.io/enforce=privileged --overwrite
k annotate storageclass local-path storageclass.kubernetes.io/is-default-class=true --overwrite
k apply --server-side -f "$work/crds/FLUX.yaml" >/dev/null
k apply --server-side -f "$work/crds/FLUX_OPERATOR.yaml" >/dev/null
k apply --server-side -f "$work/crds/GATEWAY.yaml" >/dev/null
k apply --server-side -f "$work/crds/CNPG.yaml" >/dev/null
for n in local-path-storage flux-system cnpg-system; do
	k -n "$n" wait --for=condition=Available deployment --all --timeout=600s
done

say "namespaces, prerequisites and synthetic certificates"
for ns in $namespaces; do k create namespace "$ns"; done
k apply -k "$repo/deploy/kubernetes/prerequisites"
# The second installation: its own namespace, and its own name for the cluster-wide binding.
sed -s -e '1s/^/---\n/' -e 's/namespace: bronzeward$/namespace: bronzeward-job/' \
	-e 's/^  name: bronzeward-openbao-token-review$/  name: bronzeward-job-openbao-token-review/' \
	"$repo"/deploy/kubernetes/prerequisites/{reconciler-rbac,openbao-token-review}.yaml | k apply -f -
cd "$work/pki"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=slow-init-ca \
	-keyout ca.key -out ca.crt 2>/dev/null
leaf() { # <file> <subjectAltName>
	openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj "/CN=$1" \
		-keyout "$1.key" -out "$1.csr" 2>/dev/null
	printf 'subjectAltName=%s\n' "$2" >"$1.san"
	openssl x509 -req -in "$1.csr" -CA ca.crt -CAkey ca.key -CAcreateserial -days 2 -extfile "$1.san" \
		-out "$1.crt" 2>/dev/null
}
for ns in $namespaces; do
	leaf "openbao-$ns" "DNS:bronzeward-openbao.$ns.svc,IP:127.0.0.1"
	leaf "web-$ns" "DNS:bronzeward.$ns.svc"
	k -n "$ns" create secret generic bronzeward-openbao-tls --from-file=tls.crt="openbao-$ns.crt" \
		--from-file=tls.key="openbao-$ns.key" --from-file=ca.crt
	k -n "$ns" create secret generic bronzeward-internal-tls --from-file=tls.crt="web-$ns.crt" \
		--from-file=tls.key="web-$ns.key"
	k -n "$ns" create configmap bronzeward-internal-ca --from-file=ca.crt
done
cd "$repo"

# The audit log: all of its files, and markers the administrator writes around what a read of it has
# to cover.
read_audit() {
	local f list
	rm -f "$work"/audit/*
	list=$(talosctl -n "$node" ls /var/log/audit/kube) || die "cannot list the audit logs"
	while read -r f; do
		talosctl -n "$node" read "/var/log/audit/kube/$f" </dev/null >"$work/audit/$f"
	done < <(awk '$NF ~ /\.log$/ {print $NF}' <<<"$list")
}
mark() { k -n default create configmap "slow-init-mark-$1" >/dev/null; }
# declared <namespace> <resource> <subresource> <name> <command>...: run a write of the script's own
# and record it, so that the audit check can tell it from anybody else's.
declared() {
	local ns=$1 resource=$2 sub=$3 object=$4 start
	shift 4
	start=$(date +%s.%N)
	"$@"
	printf '{"ns":"%s","resource":"%s","subresource":"%s","name":"%s","start":%s,"end":%s}\n' \
		"$ns" "$resource" "$sub" "$object" "$start" "$(date +%s.%N)" >>"$work/declared.jsonl"
}

# The control of the audit check, on this cluster's own log and before the long part: of two writes,
# one declared, it must report exactly the other.
say "the audit check reports an undeclared write"
mark probe-from
declared default configmaps "" slow-init-mark-probe-declared mark probe-declared
mark probe-other
mark probe-to
sleep 5
read_audit
status=0
observe audit "$work/declared.jsonl" slow-init-mark-probe-from slow-init-mark-probe-to \
	"$work"/audit/* >"$ev/writes-probe.tsv" || status=$?
if [ "$status" != 1 ] || [ "$(grep -c '^declared' "$ev/writes-probe.tsv")" != 1 ] ||
	[ "$(grep '^UNDECLARED' "$ev/writes-probe.tsv" | cut -f5)" != slow-init-mark-probe-other ]; then
	cat "$ev/writes-probe.tsv"
	die "the audit check does not report exactly the undeclared write"
fi
ok "the audit check reports exactly the undeclared write"

say "apply the three objects of each installation"
: >"$work/declared.jsonl"
python3 -I "$files/observe.py" watch "$work/kubeconfig" "$work/watch.jsonl" &
watcher=$!
applied=$(date +%s)
k apply -f "$files/operator.yaml"
k apply -f "$files/operator-job.yaml"
# From here, after the two applies, every write of the administrator is one the script declares.
mark before

restart_counts() {
	for ns in $namespaces; do k -n "$ns" get pods -o json | observe restarts; done
}
say "the hold: OpenBao stays uninitialised"
for ns in $namespaces; do
	k -n "$ns" wait --for=create pod/bronzeward-openbao-0 --timeout=10m
	k -n "$ns" wait --for=jsonpath='{.status.phase}'=Running pod/bronzeward-openbao-0 --timeout=10m
	k -n "$ns" wait --for=create deployment/bronzeward --timeout=10m
	# A wait on a selector fails at once while no pod has the label yet.
	for _ in $(seq 120); do
		[ -z "$(k -n "$ns" get pods -l app.kubernetes.io/name=bronzeward -o name)" ] || break
		sleep 5
	done
	k -n "$ns" wait --for=jsonpath='{.status.phase}'=Running pod -l app.kubernetes.io/name=bronzeward --timeout=10m ||
		die "$ns: the Bronzeward pod did not start"
done
restart_counts >"$work/restarts.start"
while :; do
	sleep 30
	held=0
	observe hold "$work/watch.jsonl" || held=$?
	[ "$held" != 0 ] || break
	[ "$held" = 1 ] || die "the hold failed"
done
ok "both held: the health check of bronzeward-app, the ResourceSet's step and the Deployment's deadline have all timed out"
restart_counts >"$work/restarts.setup"

in_openbao() { # <namespace> <command>...; standard input goes to the command
	local ns=$1
	shift
	declared "$ns" pods exec bronzeward-openbao-0 k -n "$ns" exec -i bronzeward-openbao-0 -- "$@"
}
json() { python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$@"; }
# Sets root. Keys and tokens go on standard input only: a command line is in the audit log.
init_and_unseal() { # <namespace>
	local out=$secrets/init-$1.json unseal hex
	(umask 077 && in_openbao "$1" bao operator init -key-shares=1 -key-threshold=1 -format=json </dev/null >"$out")
	unseal=$(python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1]))["unseal_keys_b64"][0])' "$out")
	hex=$(python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1]))["unseal_keys_hex"][0])' "$out")
	root=$(json "$out" root_token)
	# an empty value would make the scan report clean without having looked for it
	[ -n "$unseal" ] && [ -n "$hex" ] && [ -n "$root" ] || die "$1: init gave an empty key or token"
	printf '%s\n' "$unseal" "$root" "$hex" >>"$secrets/values"
	printf %s "$unseal" | in_openbao "$1" bao write sys/unseal key=- >/dev/null
}

say "bronzeward: set up by hand"
init_and_unseal bronzeward
printf '%s\n' "$root" | in_openbao bronzeward sh -c 'read -r BAO_TOKEN && export BAO_TOKEN && sh /setup/setup.sh && bao token revoke -self'
setup_hand=$(date +%s)

say "bronzeward-job: set up by the Job"
init_and_unseal bronzeward-job
create_root_secret() {
	printf %s "$root" | k -n bronzeward-job create secret generic bronzeward-openbao-root --from-file=token=/dev/stdin
}
declared bronzeward-job secrets "" bronzeward-openbao-root create_root_secret
setup_job=$(date +%s)
k -n bronzeward-job wait --for=condition=complete job/bronzeward-openbao-setup --timeout=10m ||
	finding "bronzeward-job: the setup Job did not complete"

say "recovery, with nothing applied or reconciled"
until_deadline() { # <time of the set-up>: what is left of its 20 minutes, as a kubectl timeout
	local left=$(($1 + 20 * 60 - $(date +%s)))
	echo "$((left > 1 ? left : 1))s"
}
recovered() { # <namespace> <time of its set-up>: ready within 20 minutes of it
	if k -n "$1" wait --for=condition=Ready resourceset/bronzeward --timeout="$(until_deadline "$2")" &&
		k -n "$1" wait --for=condition=Ready kustomizations.kustomize.toolkit.fluxcd.io --all --timeout="$(until_deadline "$2")" &&
		k -n "$1" wait --for=condition=Available deployment/bronzeward --timeout="$(until_deadline "$2")"; then
		ok "$1 is ready, read $(($(date +%s) - $2)) s after its set-up"
	else
		finding "$1 is not ready 20 minutes after its set-up"
	fi
}
recovered bronzeward "$setup_hand"
recovered bronzeward-job "$setup_job"
sleep 60
restart_counts >"$work/restarts.ready"
mark after

say "no pod was replaced or restarted, and the administrator wrote nothing else"
{
	echo "# namespace pod uid container restarts, at the start of the hold"
	cat "$work/restarts.start"
	echo "# at the set-up"
	cat "$work/restarts.setup"
	echo "# when ready"
	cat "$work/restarts.ready"
} >"$ev/restarts.txt"
if cmp -s "$work/restarts.start" "$work/restarts.ready" && cmp -s "$work/restarts.start" "$work/restarts.setup"; then
	ok "the same pods, with the same restart counts"
else
	finding "a pod was replaced or a container restarted during the hold or the recovery"
fi
read_audit
if observe audit "$work/declared.jsonl" slow-init-mark-before slow-init-mark-after "$work"/audit/* >"$ev/writes.tsv"; then
	ok "the administrator wrote nothing undeclared, anywhere in the cluster, from after the applies to ready"
else
	finding "see writes.tsv"
fi

say "record"
kill -0 "$watcher" 2>/dev/null || finding "the watcher stopped"
observe report "$work/watch.jsonl" "$ev" "$applied" "bronzeward=$setup_hand" "bronzeward-job=$setup_job" ||
	finding "the states do not show both recoveries"
k get events -A -o json | observe events >"$ev/events.tsv" || finding "no events read"
{
	echo "head $(git -C "$repo" rev-parse HEAD)"
	echo "applied $(date -u -d "@$applied" +%FT%TZ)"
	echo "set up by hand $(date -u -d "@$setup_hand" +%FT%TZ), by the Job $(date -u -d "@$setup_job" +%FT%TZ)"
	echo "talos $talos_image"
	echo "kubernetes $(pin fixtures/versions.env KUBERNETES_VERSION)"
	grep -E '^# (CloudNativePG|Flux|Gateway)' "$repo/deploy/kubernetes-versions.env"
	echo "server $server"
	echo "web $web"
} >"$ev/versions.txt"

say "no secret value and no local name in the evidence"
# What the scan looks for: the values CloudNativePG made, from the throwaway cluster straight into
# the file and never to output, the run's own authority's keys, and the cluster administrator's,
# each as stored and decoded.
{
	for ns in $namespaces; do
		list=$(k -n "$ns" get secrets -o name | grep '^secret/bronzeward-db') || die "$ns: no database Secret to scan for"
		for s in $list; do
			found=
			for field in password 'tls\.key' 'ca\.key'; do
				value=$(k -n "$ns" get "$s" -o "jsonpath={.data.$field}") || die "$ns: cannot read $s"
				[ -n "$value" ] || continue
				found=1
				printf '%s\n' "$value"
				base64 -d <<<"$value"
				echo
			done
			[ -n "$found" ] || die "$ns: $s holds nothing to scan for"
		done
	done
	cat "$work"/pki/*.key
	for f in kubeconfig talosconfig; do
		value=$(sed -n 's/^ *\(client-key-data\|key\): *//p' "$work/$f")
		[ -n "$value" ] || die "$f: no client key read for the scan"
		printf '%s\n' "$value"
		base64 -d <<<"$value"
		echo
	done
} >>"$secrets/values"
cp "$work/run.log" "$ev/run.log"
# No path of this computer goes into the evidence; the scan counts what is left, and the names too.
sed -i -e "s|$work|WORK|g" -e "s|$repo|REPO|g" -e "s|$HOME|HOME|g" -e 's|~/|HOME/|g' "$ev"/*.*
observe scan "$secrets/values" "$ev"/*.* || {
	mv "$ev" "$work/unchecked"
	die "a secret value or a local name is in the evidence, now in unchecked/: do not commit it"
}
(cd "$ev" && sha256sum ./*.* >SHA256SUMS)
size=$(cat "$ev"/*.* | wc -c)
echo "the evidence is $size bytes"
[ "$size" -le 102400 ] || echo "note: over 100 KB: trim it before committing"
[ "$failed" = 0 ] || die "the run has findings"
say "passed"

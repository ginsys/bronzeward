#!/usr/bin/env bash
# The throwaway cluster, its operators, Cilium, the certificates and the identity provider.
set -euo pipefail
. "$(dirname "$0")/env.sh"

mkdir -p "$W/pki" "$ev" "$W/idp"
chmod 700 "$W/idp" "$W/pki"
talos_image=$(pin fixtures/versions.env TALOS_IMAGE)
kube_version=$(pin fixtures/versions.env KUBERNETES_VERSION)

create=
if [ "${1:-}" != addons ]; then # "addons" goes on from a cluster that came up after all
say "host"
read -r _ load5 _ </proc/loadavg
mem_kib=$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)
free_mib=$(df -Pm /home | awk 'NR==2 {print $4}')
echo "load5=$load5 MemAvailable=$((mem_kib / 1024 / 1024))GiB /home=${free_mib}MiB"
awk -v l="$load5" 'BEGIN {exit !(l < 20)}' || die "the 5-minute load is 20 or more" # the host's load limit
[ "$mem_kib" -gt $((12 * 1024 * 1024)) ] || die "not more than 12 GiB available"
[ "$free_mib" -ge 15000 ] || die "/home has under 15 GB free"
docker ps --format '{{.Names}}'
[ -z "$(docker ps -aq --filter "name=^$name-")" ] || die "containers named $name-* exist"
! docker network inspect "$name" >/dev/null 2>&1 || die "the network $name exists"

say "cluster"
for i in "$talos_image" ghcr.io/zitadel/zitadel:v4.21.0 "$(pin fixtures/versions.env POSTGRES_IMAGE)"; do
	docker image inspect "$i" >/dev/null 2>&1 || printf '%s\n' "$i" >>"$W/images.pulled"
done
cp "$L/patch.yaml" "$W/patch.yaml"
t cluster create docker --name "$name" --state "$W/talos-state" --subnet "$subnet" \
	--image "$talos_image" --kubernetes-version "$kube_version" --workers 1 \
	--memory-controlplanes 2GiB --memory-workers 8GiB \
	--config-patch "@$W/patch.yaml" --talosconfig-destination "$W/talosconfig" >"$W/create.log" 2>&1 &
create=$!
# One node's log goes to a file from its first second.
(
	for _ in $(seq 300); do
		docker inspect "$name-controlplane-1" >/dev/null 2>&1 && exec docker logs -f "$name-controlplane-1"
		sleep 1
	done
) >"$W/node-controlplane.log" 2>&1 &
# Without a CNI the create waits for its nodes; fetch the kubeconfig and install Cilium meanwhile.
got=
for _ in $(seq 180); do
	sleep 5
	kill -0 "$create" 2>/dev/null || break
	[ -s "$W/talosconfig" ] || continue
	if t -n "$cp_ip" kubeconfig "$W/kubeconfig" --force >/dev/null 2>&1 &&
		[ "$(k get nodes -o name 2>/dev/null | grep -c "/$name-")" = 2 ]; then
		got=1
		break
	fi
done
[ -n "$got" ] || {
	tail -20 "$W/create.log"
	docker logs "$name-worker-1" >"$W/node-worker.log" 2>&1 || true
	if kill -0 "$create" 2>/dev/null; then
		echo "talosctl cluster create is still running"
	else
		rc=0
		wait "$create" || rc=$?
		echo "talosctl cluster create ended with exit code $rc"
	fi
	die "no kubeconfig with both nodes"
}
fi

say "Gateway API 1.6.3 and Cilium 1.20.5"
k apply --server-side -f "$DL/GATEWAY.yaml" >/dev/null
helm --kubeconfig "$W/kubeconfig" install cilium "$DL/cilium-1.20.5.tgz" -n kube-system \
	--set ipam.mode=kubernetes --set kubeProxyReplacement=true --set operator.replicas=1 \
	--set securityContext.capabilities.ciliumAgent="{CHOWN,KILL,NET_ADMIN,NET_RAW,IPC_LOCK,SYS_ADMIN,SYS_RESOURCE,DAC_OVERRIDE,FOWNER,SETGID,SETUID}" \
	--set securityContext.capabilities.cleanCiliumState="{NET_ADMIN,SYS_ADMIN,SYS_RESOURCE}" \
	--set cgroup.autoMount.enabled=false --set cgroup.hostRoot=/sys/fs/cgroup \
	--set k8sServiceHost=localhost --set k8sServicePort=7445 \
	--set gatewayAPI.enabled=true --set l2announcements.enabled=true --set externalIPs.enabled=true >/dev/null
k -n kube-system rollout status daemonset/cilium --timeout=600s
k -n kube-system wait --for=condition=Available deployment --all --timeout=600s
[ -z "$create" ] || wait "$create" || {
	tail -20 "$W/create.log"
	die "talosctl cluster create failed"
}
k wait --for=condition=Ready node --all --timeout=600s
k apply -f - >/dev/null <<EOF
apiVersion: cilium.io/v2
kind: CiliumLoadBalancerIPPool
metadata: {name: lab}
spec:
  blocks: [{start: $app_ip, stop: 10.73.0.220}]
---
apiVersion: cilium.io/v2alpha1
kind: CiliumL2AnnouncementPolicy
metadata: {name: lab}
spec:
  interfaces: [eth0]
  externalIPs: true
  loadBalancerIPs: true
EOF

say "storage, Flux 2.10.2, Flux Operator 0.65.0, CloudNativePG 1.31.0"
sed 's|/opt/local-path-provisioner|/var/mnt/local-path-provisioner|g' "$DL/local-path.yaml" >"$W/local-path.yaml"
k apply -f "$W/local-path.yaml" >/dev/null
k label namespace local-path-storage pod-security.kubernetes.io/enforce=privileged --overwrite
k annotate storageclass local-path storageclass.kubernetes.io/is-default-class=true --overwrite
for n in FLUX FLUX_OPERATOR CNPG; do k apply --server-side -f "$DL/$n.yaml" >/dev/null; done
for n in local-path-storage flux-system cnpg-system; do
	k -n "$n" wait --for=condition=Available deployment --all --timeout=600s
done

say "names in the cluster's DNS"
k -n kube-system get configmap coredns -o json | python3 -I -c '
import json, sys
cm = json.load(sys.stdin)
hosts = "    hosts {\n      %s %s\n      %s %s\n      %s %s\n      fallthrough\n    }\n" % tuple(sys.argv[1:7])
corefile = cm["data"]["Corefile"]
at = corefile.index("    kubernetes ")
cm["data"]["Corefile"] = corefile[:at] + hosts + corefile[at:]
json.dump({"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "coredns", "namespace": "kube-system"}, "data": cm["data"]}, sys.stdout)
' "$app_ip" "$app_host" "$bao_ip" "$bao_host" "$idp_ip" "$idp_host" | k apply --server-side --force-conflicts -f - >/dev/null
k -n kube-system rollout restart deployment/coredns >/dev/null
k -n kube-system rollout status deployment/coredns --timeout=300s

say "certificates"
(
	cd "$W/pki"
	umask 077
	for ca in ca wrong-ca; do
		openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3 -subj "/CN=rehearsal-$ca" \
			-keyout "$ca.key" -out "$ca.crt" 2>/dev/null
	done
)
leaf gateway "DNS:$app_host"
leaf openbao "DNS:$bao_host"
leaf idp "DNS:$idp_host"
leaf web "DNS:bronzeward.$ns.svc"

say "identity provider"
bash "$L/idp.sh"
say "up"

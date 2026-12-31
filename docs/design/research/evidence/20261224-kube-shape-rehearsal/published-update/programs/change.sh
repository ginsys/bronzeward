#!/usr/bin/env bash
# One change of version by the guide, under load: only spec.ref.tag of OCIRepository bronzeward.
#   change.sh LABEL VERSION    (VERSION as v0.1.0-alpha.3)
. "$(dirname "$0")/env.sh"
L=$1
V=$2
server_image() { k -n bronzeward get deployment bronzeward -o json | jq -r '.spec.template.spec.containers[] | select(.name == "server") | .image'; }
rolled() {
	k -n bronzeward get deployment bronzeward -o json | jq -e '.metadata.generation == .status.observedGeneration
		and .status.replicas == 2 and .status.updatedReplicas == 2 and .status.readyReplicas == 2' >/dev/null
}
versions() {
	k -n bronzeward get ocirepositories.source.toolkit.fluxcd.io -o json |
		jq -r '.items[] | select(.metadata.name | startswith("bronzeward")) | "OCIRepository \(.metadata.name) tag=\(.spec.ref.tag) revision=\(.status.artifact.revision) " +
			([.status.conditions[] | select(.type == "Ready" or .type == "SourceVerified") | "\(.type)=\(.status) \(.message)"] | join(" | "))'
	k -n bronzeward get pods -l app.kubernetes.io/name=bronzeward -o json |
		jq -r '.items[] | "pod \(.metadata.name) restarts=\([.status.containerStatuses[].restartCount] | add) " +
			([.status.containerStatuses[] | select(.name == "server") | .imageID] | join(""))'
}
before=$(server_image)
{
	echo "# before, $(date -u +%H:%M:%S) UTC"
	versions
} >"$E/ev/versions-$L.txt"
cluster=$(cd "$E" && python3 -c 'import api; print(api.call("GET", "/api/v1/clusters")[2]["items"][0]["id"])')
rm -f "$E/ev/$L.stop"
(cd "$E" && exec python3 load.py "$L" "$cluster") &
load=$!
trap 'touch "$E/ev/$L.stop"; wait "$load"' EXIT
sleep 30
say "set spec.ref.tag to $V"
echo "tag set to $V at $(date -u +%H:%M:%S) UTC" >>"$E/ev/versions-$L.txt"
k -n bronzeward patch ocirepositories.source.toolkit.fluxcd.io bronzeward --type merge -p "{\"spec\":{\"ref\":{\"tag\":\"$V\"}}}"
done=
for _ in $(seq 300); do
	if [ "$(server_image)" != "$before" ] && rolled; then
		done=1
		break
	fi
	sleep 2
done
[ -n "$done" ] || say "NOT rolled out after 10 minutes"
echo "Deployment rolled out: ${done:-no}, at $(date -u +%H:%M:%S) UTC" >>"$E/ev/versions-$L.txt"
sleep 60
{
	echo "# after, $(date -u +%H:%M:%S) UTC"
	versions
	echo "# server image of the Deployment: $(server_image)"
} >>"$E/ev/versions-$L.txt"
: >"$E/ev/migrate-$L.txt"
for p in $(k -n bronzeward get pods -l app.kubernetes.io/name=bronzeward -o name); do
	{ echo "# $p, container migrate"; k -n bronzeward logs "$p" -c migrate; } >>"$E/ev/migrate-$L.txt"
done
touch "$E/ev/$L.stop"
wait "$load"
trap - EXIT
cat "$E/ev/versions-$L.txt" "$E/ev/migrate-$L.txt"
[ -n "$done" ]

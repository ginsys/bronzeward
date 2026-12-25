#!/bin/bash
# What ran: cluster, node, controller and image versions, read from the lab cluster.
set -euo pipefail
W=LAB
K=(kubectl --kubeconfig "$W/state/kubeconfig")
mkdir -p "$W/ev"
{
  echo "read $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  "$W/bin/talosctl" version --client --short 2>/dev/null | head -2
  "${K[@]}" get nodes -o custom-columns=NODE:.metadata.name,KUBELET:.status.nodeInfo.kubeletVersion,OS:.status.nodeInfo.osImage
  echo "images of every running container:"
  "${K[@]}" get pods -A -o jsonpath='{range .items[*]}{range .spec.containers[*]}{.image}{"\n"}{end}{range .spec.initContainers[*]}{.image}{"\n"}{end}{end}' | sort -u
  echo "release pulled by the installation:"
  "${K[@]}" -n bronzeward get ocirepository -o custom-columns=NAME:.metadata.name,TAG:.spec.ref.tag,REVISION:.status.artifact.revision,VERIFIED:.status.conditions[?\(@.type==\'SourceVerified\'\)].status
} | tee "$W/ev/versions.txt"

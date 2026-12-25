#!/bin/bash
# B: the gateway's own time limits, as the generated Envoy configuration sets them.
set -euo pipefail
W=LAB
mkdir -p "$W/ev"
cec=$(kubectl --kubeconfig "$W/state/kubeconfig" -n gateway get ciliumenvoyconfig cilium-gateway-public -o yaml)
{
  echo "CiliumEnvoyConfig gateway/cilium-gateway-public, every line that sets a time limit, read $(date -u +%H:%M:%S) UTC"
  grep -E 'Timeout|timeout|maxStreamDuration|timeouts:' <<<"$cec" | sed 's/^ *//' | sort | uniq -c
} | tee "$W/ev/gateway-timeouts.txt"

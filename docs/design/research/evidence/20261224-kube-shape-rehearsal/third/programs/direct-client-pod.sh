#!/bin/bash
# B's client pod in namespace default, with the lab's authority, to reach the Service without the gateway.
set -euo pipefail
W=LAB
K=(kubectl --kubeconfig "$W/state/kubeconfig" -n default)
"${K[@]}" run rehearsal-curl --image=curlimages/curl:8.17.0 --restart=Never --command -- sleep 7200
"${K[@]}" wait --for=condition=Ready pod/rehearsal-curl --timeout=120s
"${K[@]}" exec -i rehearsal-curl -- sh -c 'cat >/tmp/ca.crt' <"$W/pki/ca.crt"
"${K[@]}" exec rehearsal-curl -- sh -c 'curl --version | head -1; test -s /tmp/ca.crt'

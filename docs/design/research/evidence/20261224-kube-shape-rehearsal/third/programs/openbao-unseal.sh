#!/bin/bash
# C: the seal status before, one unseal by hand with the key on standard input, and the status after.
set -euo pipefail
W=LAB
K=(kubectl --kubeconfig "$W/state/kubeconfig" -n bronzeward)
status() {
  # "bao status" exits 2 while sealed, which is one of the two answers wanted here.
  "${K[@]}" exec bronzeward-openbao-0 -- sh -c 'bao status; [ $? = 0 ] || [ $? = 2 ] || true' |
    grep -E '^(Seal Type|Initialized|Sealed|Version) '
}
{
  echo "after the restart, $(date -u +%H:%M:%S) UTC"
  status
  jq -r '.unseal_keys_b64[0]' "$W/secrets/init.json" | tr -d '\n' |
    "${K[@]}" exec -i bronzeward-openbao-0 -- bao write sys/unseal key=- >/dev/null
  echo "after one unseal by hand, $(date -u +%H:%M:%S) UTC"
  status
} | tee "$W/ev/openbao-unseal.txt"

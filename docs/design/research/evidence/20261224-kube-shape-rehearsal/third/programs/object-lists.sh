#!/bin/bash
# C: the names (never the contents) of what the namespace holds, and the two data pods' identities.
set -euo pipefail
W=LAB
K=(kubectl --kubeconfig "$W/state/kubeconfig" -n bronzeward)
{
  echo "read $(date -u +%H:%M:%S) UTC"
  "${K[@]}" get deployments,statefulsets,jobs,services,serviceaccounts,configmaps,secrets,persistentvolumeclaims,pods -o name
  "${K[@]}" get httproutes,backendtlspolicies,clusters.postgresql.cnpg.io,ocirepositories,kustomizations.kustomize.toolkit.fluxcd.io,resourcesets,resourcesetinputproviders -o name
  "${K[@]}" get pods bronzeward-openbao-0 bronzeward-db-1 -o custom-columns=POD:.metadata.name,UID:.metadata.uid,STARTED:.status.startTime
} | tee "$W/ev/objects-$1.txt"

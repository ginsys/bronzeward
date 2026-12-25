export BW_KUBERNETES_NAMESPACE=bronzeward
export BW_KUBERNETES_HOST=https://kubernetes.default.svc
sh openbao-setup/setup.sh --dry-run
sh openbao-setup/setup.sh
kubectl -n bronzeward wait --for=condition=Available deployment/bronzeward --timeout=5m

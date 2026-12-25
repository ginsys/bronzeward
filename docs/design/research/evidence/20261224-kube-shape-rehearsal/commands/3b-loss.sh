kubectl -n bronzeward patch resourcesetinputprovider bronzeward --type=merge \
  -p '{"spec":{"defaultValues":{"stopped":true}}}'
kubectl -n bronzeward wait --for=delete pod -l app.kubernetes.io/name=bronzeward --timeout=5m
stopped_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
kubectl -n db delete cluster.postgresql.cnpg.io/pg
kubectl -n db delete pvc --all
kubectl -n flux-system delete helmrelease openbao
kubectl -n openbao delete pvc --all

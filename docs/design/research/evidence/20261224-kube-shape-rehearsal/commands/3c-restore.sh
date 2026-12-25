backup=$(kubectl -n db get backup.postgresql.cnpg.io -l cnpg.io/scheduled-backup=bronzeward \
  -o jsonpath='{.items[0].metadata.name}')
taken_at=$(kubectl -n db get backup.postgresql.cnpg.io "$backup" -o jsonpath='{.status.stoppedAt}')
kubectl -n bronzeward patch resourcesetinputprovider bronzeward --type=merge \
  -p '{"spec":{"defaultValues":{"stopped":true}}}'
kubectl -n bronzeward wait --for=delete pod -l app.kubernetes.io/name=bronzeward --timeout=5m
stopped_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
kubectl -n db delete scheduledbackup.postgresql.cnpg.io/bronzeward
kubectl -n db delete cluster.postgresql.cnpg.io/pg
kubectl -n db delete pvc --all
sed "s/TARGET_TIME/$target/" pg-restored.yaml | kubectl apply -f -
kubectl -n db wait --for=condition=Ready cluster.postgresql.cnpg.io/pg --timeout=10m

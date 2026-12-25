kubectl apply -f pg.yaml
kubectl apply -f openbao.yaml
kubectl -n db wait --for=condition=Ready cluster.postgresql.cnpg.io/pg --timeout=10m
kubectl -n openbao wait --for=create pod/openbao-0 --timeout=5m
kubectl -n openbao wait --for=jsonpath='{.status.phase}'=Running pod/openbao-0 --timeout=5m
sleep 10
kubectl -n db exec -i pg-1 -c postgres -- pg_restore -d bronzeward --clean --if-exists --exit-on-error <db.dump
(umask 077 && kubectl -n openbao exec openbao-0 -- env BAO_CACERT=/openbao/tls/ca.crt \
  bao operator init -recovery-shares=1 -recovery-threshold=1 -format=json >init.json)
for i in 0 1 2; do
  kubectl -n openbao wait --for=create pod/openbao-$i --timeout=5m
  kubectl -n openbao wait --for=condition=Ready pod/openbao-$i --timeout=5m
done
jq -j .root_token init.json | bao login -no-print -
bao operator raft snapshot restore -force bao.snap
rm init.json
sleep 15
for i in 0 1 2; do
  kubectl -n openbao wait --for=condition=Ready pod/openbao-$i --timeout=5m
done

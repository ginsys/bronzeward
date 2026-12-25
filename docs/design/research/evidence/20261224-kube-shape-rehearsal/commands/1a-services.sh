kubectl create namespace db
kubectl -n db create secret generic pg-app --type=kubernetes.io/basic-auth \
  --from-literal=username=bronzeward --from-file=password=db-password
kubectl apply -f pg.yaml
kubectl create namespace openbao
kubectl -n openbao create secret generic openbao-seal --from-file=key=seal-key
kubectl -n openbao create secret generic openbao-tls \
  --from-file=tls.crt=openbao.crt --from-file=tls.key=openbao.key --from-file=ca.crt=ca.crt
kubectl apply -f openbao.yaml
kubectl -n db wait --for=condition=Ready cluster.postgresql.cnpg.io/pg --timeout=10m
kubectl -n openbao wait --for=create pod/openbao-0 --timeout=5m
kubectl -n openbao wait --for=jsonpath='{.status.phase}'=Running pod/openbao-0 --timeout=5m
sleep 10
(umask 077 && kubectl -n openbao exec openbao-0 -- env BAO_CACERT=/openbao/tls/ca.crt \
  bao operator init -recovery-shares=1 -recovery-threshold=1 -format=json >init.json)
for i in 0 1 2; do
  kubectl -n openbao wait --for=create pod/openbao-$i --timeout=5m
  kubectl -n openbao wait --for=condition=Ready pod/openbao-$i --timeout=5m
done

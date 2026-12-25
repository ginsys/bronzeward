kubectl create namespace bronzeward
kubectl apply -f bronzeward/deploy/kubernetes/prerequisites/reconciler-rbac.yaml
kubectl -n bronzeward create secret generic bronzeward-internal-tls \
  --from-file=tls.crt=web.crt --from-file=tls.key=web.key
kubectl -n bronzeward create configmap bronzeward-internal-ca --from-file=ca.crt=ca.crt
kubectl -n bronzeward create secret generic bronzeward-database --from-file=password=db-password
kubectl -n db get secret pg-ca -o jsonpath='{.data.ca\.crt}' | base64 -d >pg-ca.crt
cat ca.crt pg-ca.crt >bundle.crt
kubectl -n bronzeward create secret generic bronzeward-ca-bundle --from-file=ca.crt=bundle.crt
kubectl apply -f objects.yaml
kubectl -n bronzeward wait --for=create deployment/bronzeward --timeout=5m

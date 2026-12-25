kubectl -n db get secret pg-ca -o jsonpath='{.data.ca\.crt}' | base64 -d >pg-ca.crt
cat ca.crt pg-ca.crt >bundle.crt
kubectl -n bronzeward create secret generic bronzeward-ca-bundle --from-file=ca.crt=bundle.crt \
  --dry-run=client -o yaml | kubectl apply --server-side --force-conflicts -f -
kubectl -n bronzeward patch resourcesetinputprovider bronzeward --type=merge \
  -p '{"spec":{"defaultValues":{"stopped":false,"recoveryStart":true}}}'
kubectl -n bronzeward wait --for=create pod -l app.kubernetes.io/name=bronzeward --timeout=5m
kubectl -n bronzeward rollout status deployment/bronzeward --timeout=5m

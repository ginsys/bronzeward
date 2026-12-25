kubectl create namespace gateway
kubectl -n gateway create secret tls public-tls --cert=gateway.crt --key=gateway.key
kubectl apply -f gateway.yaml
kubectl label namespace bronzeward routes=public
kubectl -n gateway wait --for=condition=Programmed gateway/public --timeout=5m
kubectl -n bronzeward patch resourcesetinputprovider bronzeward --type=merge -p '{"spec":{"defaultValues":{
  "internalTLSCAConfigMap":"bronzeward-internal-ca",
  "exposure":{"type":"httproute","gateway":{"name":"public","namespace":"gateway","sectionName":"https"}}}}}'
kubectl -n bronzeward wait --for=create httproute/bronzeward --timeout=5m
kubectl -n bronzeward wait --for=create backendtlspolicy/bronzeward --timeout=5m

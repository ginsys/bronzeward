kubectl -n bronzeward patch resourcesetinputprovider bronzeward --type=merge \
  -p '{"spec":{"defaultValues":{"recoveryStart":false}}}'
kubectl -n bronzeward wait --for=jsonpath='{.spec.strategy.type}'=RollingUpdate deployment/bronzeward --timeout=5m
kubectl -n bronzeward rollout status deployment/bronzeward --timeout=5m
bronzewardctl recovery status
bronzewardctl recovery exit

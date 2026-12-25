kubectl apply --server-side -f https://github.com/cert-manager/cert-manager/releases/download/v1.22.0/cert-manager.yaml
kubectl -n cert-manager wait --for=condition=Available deployment --all --timeout=10m
kubectl apply --server-side -f https://github.com/cloudnative-pg/plugin-barman-cloud/releases/download/v0.16.0/manifest.yaml
kubectl -n cnpg-system wait --for=condition=Available deployment --all --timeout=10m
kubectl -n db create secret generic s3 --from-literal=key="$S3_KEY" --from-file=secret=s3-secret
kubectl apply --server-side -f objectstore.yaml
kubectl -n db patch cluster.postgresql.cnpg.io pg --type=merge -p '{"spec":{"plugins":[{
  "name":"barman-cloud.cloudnative-pg.io","isWALArchiver":true,
  "parameters":{"barmanObjectName":"bronzeward-backup"}}]}}'
sleep 20
kubectl -n db wait --for=condition=Ready cluster.postgresql.cnpg.io/pg --timeout=10m
kubectl -n db wait --for=condition=ContinuousArchiving cluster.postgresql.cnpg.io/pg --timeout=10m
kubectl apply -f scheduledbackup.yaml
kubectl -n db wait --for=create backup.postgresql.cnpg.io -l cnpg.io/scheduled-backup=bronzeward --timeout=2m
kubectl -n db wait --for=jsonpath='{.status.phase}'=completed backup.postgresql.cnpg.io \
  -l cnpg.io/scheduled-backup=bronzeward --timeout=10m

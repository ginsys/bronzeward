#!/usr/bin/env bash
# The install: the guide's prerequisites and three objects from the published release, then
# OpenBao set up by the release's setup.sh as the administrator. Control: not Ready before the setup.
set -euo pipefail
. "$(dirname "$0")/env.sh"
s=$W/secrets
. "$W/idp.env"
: "${project:?}" "${cli_client:?}" "${web_client:?}"

say "prerequisites"
k create namespace "$ns"
k apply -f "$W/clone/deploy/kubernetes/prerequisites/reconciler-rbac.yaml"
k -n "$ns" create secret generic bronzeward-internal-tls --from-file=tls.crt="$W/pki/web.crt" --from-file=tls.key="$W/pki/web.key"
k -n "$ns" create configmap bronzeward-internal-ca --from-file=ca.crt="$W/pki/ca.crt"
k -n "$ns" create secret generic bronzeward-database --from-file=password="$s/db-password"
k -n db get secret pg-ca -o json | jq -r '.data["ca.crt"]' | base64 -d >"$W/cnpg-ca.crt"
cat "$W/pki/ca.crt" "$W/cnpg-ca.crt" >"$W/bundle.crt"
k -n "$ns" create secret generic bronzeward-ca-bundle --from-file=ca.crt="$W/bundle.crt"

say "the three objects"
cat >"$W/objects.yaml" <<EOF
apiVersion: source.toolkit.fluxcd.io/v1
kind: OCIRepository
metadata: {name: bronzeward, namespace: bronzeward}
spec:
  interval: 10m
  url: oci://ghcr.io/ginsys/bronzeward/deploy
  ref: {tag: $tag}
  verify:
    provider: cosign
    matchOIDCIdentity:
      - issuer: '^https://token\.actions\.githubusercontent\.com\$'
        subject: '^https://github\.com/ginsys/bronzeward/\.github/workflows/release\.yml@refs/heads/main\$'
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata: {name: bronzeward-install, namespace: bronzeward}
spec:
  interval: 10m
  sourceRef: {kind: OCIRepository, name: bronzeward}
  path: ./install
  prune: true
  targetNamespace: bronzeward
  serviceAccountName: bronzeward-reconciler
---
apiVersion: fluxcd.controlplane.io/v1
kind: ResourceSetInputProvider
metadata: {name: bronzeward, namespace: bronzeward}
spec:
  type: Static
  defaultValues:
    hostname: $app_host
    internalTLSSecret: bronzeward-internal-tls
    caBundleSecret: bronzeward-ca-bundle
    database:
      host: pg-rw.db.svc
      passwordSecret: bronzeward-database
    secretStore:
      address: https://$bao_host:8200
    oidc:
      issuer: $issuer
      audience: "$project"
      cliClientId: "$cli_client"
      webClientId: "$web_client"
      scopes: urn:zitadel:iam:org:project:id:$project:aud
    roles:
      viewer:    [{group: bw-viewers,    installation: true}]
      author:    [{group: bw-authors,    installation: true}]
      publisher: [{group: bw-publishers, installation: true}]
      warden:    [{group: bw-approvers,  installation: true}]
      admin:     [{group: bw-recovery,   installation: true}]
EOF
k apply -f "$W/objects.yaml"
if ! k -n "$ns" wait --for=create deployment/bronzeward --timeout=300s; then
	k -n "$ns" get ocirepository,kustomization,resourceset,resourcesetinputprovider -o wide
	k -n "$ns" get resourceset bronzeward -o json | jq '.status.conditions'
	die "no Deployment within 5 minutes"
fi

say "control: not Ready before OpenBao is set up"
if k -n "$ns" wait --for=condition=Available deployment/bronzeward --timeout=90s; then
	die "Bronzeward is Available before the setup"
fi
k -n "$ns" get pods -o wide | tee "$ev/pods-before-setup.txt"
k -n "$ns" logs -l app.kubernetes.io/name=bronzeward -c server --tail=15 | tee "$ev/log-before-setup.txt"
before=$(k -n "$ns" get pods -l app.kubernetes.io/name=bronzeward -o jsonpath='{.items[*].metadata.uid}')

say "setup.sh from the release, as admin: dry run, then the run"
bao=$(mise which bao)
mkdir -p "$W/openbao-setup"
cp "$W/clone/deploy/kubernetes/options/openbao-setup/setup.sh" "$W/openbao-setup/"
for i in ingestion compiler metadata executor signer presence orphan-report; do
	cp "$W/clone/fixtures/openbao/policies/bw-$i.hcl" "$W/openbao-setup/"
done
setup() {
	env -u VAULT_TOKEN -u BAO_TOKEN -u VAULT_ADDR HOME="$s/bao-home" PATH="$(dirname "$bao"):/usr/bin:/bin" \
		BAO_ADDR="https://$bao_ip:8200" BAO_TLS_SERVER_NAME="$bao_host" BAO_CACERT="$W/pki/ca.crt" \
		BW_KUBERNETES_NAMESPACE=bronzeward BW_KUBERNETES_HOST=https://kubernetes.default.svc \
		sh "$W/openbao-setup/setup.sh" "$@"
}
setup --dry-run | tee "$ev/setup-dry-run.txt"
setup | tee "$ev/setup.txt"

say "Ready by itself"
k -n "$ns" wait --for=condition=Available deployment/bronzeward --timeout=300s
k -n "$ns" wait --for=condition=Ready resourceset/bronzeward --timeout=300s
[ "$before" = "$(k -n "$ns" get pods -l app.kubernetes.io/name=bronzeward -o jsonpath='{.items[*].metadata.uid}')" ] ||
	die "another pod than the one that waited"
k -n "$ns" get pods,ocirepository,kustomization,resourceset -o wide | tee "$ev/installed.txt"
k -n "$ns" get pods -l app.kubernetes.io/name=bronzeward -o jsonpath='{.items[*].status.containerStatuses[*].imageID}' | tr ' ' '\n' | tee "$ev/images.txt"
echo
k -n "$ns" logs -l app.kubernetes.io/name=bronzeward -c server --tail=30 | tee "$ev/log-ready.txt"
ok "installed from the published release; Ready only after the setup, the same pod"

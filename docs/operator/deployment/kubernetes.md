# Kubernetes: installing with a ResourceSet

A [Flux Operator](https://fluxoperator.dev/) ResourceSet installs Bronzeward from your parameters:
the Deployment, its configuration files, an optional PostgreSQL and OpenBao, and an optional route. The
design is in the [deployment specification](../../spec/kubernetes-deployment.md); every value you can set
is in the [parameters](kubernetes-parameters.md). Without Flux, use
[the plain manifests](kubernetes-database-and-openbao.md).

## What works today

**You cannot install Bronzeward this way yet.** The template is in the repository and its rendering is
tested. One run on a throwaway cluster installed it with an included database and OpenBao, from locally built
images and with no signature check
([record](../../design/research/20261224-slow-openbao-initialisation.md)). Upgrade, rollback, removal, the route
and the signed artifact are not tested
([ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612)), and two parts are missing:

- No release publishes container images
  ([ginsys/bronzeward#1609](https://github.com/ginsys/bronzeward/issues/1609)).
- No `oci://` artifact for the objects below to pull has been published. The release workflow builds,
  publishes and signs it, and no release has been made yet
  ([ginsys/bronzeward#1611](https://github.com/ginsys/bronzeward/issues/1611)).

The file `deploy/kubernetes/install/resourceset.yaml` is a template. A release fills in its version, image
digests, OpenBao script and policies with `scripts/release/fill-resourceset.py`. Applied unfilled, it
renders nothing and says so.

## Before you start

1. A namespace, here `bronzeward`. **The namespace is the trust boundary:** whoever can create pods or read
   Secrets in it can reach what Bronzeward can reach, and whoever writes the parameters administers it.
2. Flux's source-controller and kustomize-controller, from Flux 2.8 or later (an older source-controller
   cannot read the artifact's signature), and the Flux Operator (designed against 0.65.0).
3. As a cluster administrator, apply `deploy/kubernetes/prerequisites/reconciler-rbac.yaml`: the
   ServiceAccount `bronzeward-reconciler`, which Flux applies everything as and which is limited to this
   namespace and cannot read Secrets. With an included OpenBao also apply `openbao-token-review.yaml` from
   the same directory, the cluster-wide binding that lets it check pod tokens. In another namespace, change
   the namespace in the files; give the binding a name of its own for each installation, or it replaces the
   other one's.
4. Your PostgreSQL and OpenBao, or the [CloudNativePG](https://cloudnative-pg.io/) operator for an included
   database.
5. For a route: a Gateway with an HTTPS listener that admits this namespace, from an implementation that
   supports BackendTLSPolicy; or an Ingress controller that refuses plain HTTP and can connect to the pod
   with HTTPS and check its certificate.
6. The Secrets and the ConfigMap:

| Object, named by the parameter | Keys | When |
|---|---|---|
| Secret `internalTLSSecret` | `tls.crt`, `tls.key`; the certificate names `bronzeward.<namespace>.svc` | Always |
| ConfigMap `internalTLSCAConfigMap` | `ca.crt` | `exposure.type: httproute` |
| Secret `database.passwordSecret` | `password` | External database |
| Secret `secretStore.tlsSecret` | `tls.crt`, `tls.key`, `ca.crt`; names `bronzeward-openbao.<namespace>.svc` and `127.0.0.1` | Included OpenBao |
| Secret `secretStore.seal.keySecret` | `unseal.key`, 32 random bytes | `secretStore.seal.type: static` |
| Secret `secretStore.rootTokenSecret` | `token`, temporary | `secretStore.setup: job` |
| Secret `caBundleSecret` | `ca.crt` | A private authority, such as your identity provider's or database's |
| Secret `exposure.tlsSecret` | your public certificate | `exposure.type: ingress` |

No parameter holds a secret value: parameters are copied into object status and ConfigMaps.

With an external database and the default `database.sslMode: verify-full`, or with `require`, a private
authority goes into `caBundleSecret`: the deployment always gives the driver a root certificate file, so
`require` checks the authority too.

## The three objects you write

No release has been made yet, and no artifact has been published. The release workflow
publishes and signs it, and its `verify` block accepts that workflow on `main` only.

```yaml
apiVersion: source.toolkit.fluxcd.io/v1
kind: OCIRepository
metadata: {name: bronzeward, namespace: bronzeward}
spec:
  interval: 10m
  url: oci://ghcr.io/ginsys/bronzeward/deploy
  ref: {tag: v0.1.0-alpha.1}          # the version, only here
  verify:                             # without this block, nothing checks who published the artifact
    provider: cosign
    matchOIDCIdentity:
      - issuer: '^https://token\.actions\.githubusercontent\.com$'
        subject: '^https://github\.com/ginsys/bronzeward/\.github/workflows/release\.yml@refs/heads/main$'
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
    hostname: bronzeward.example.com
    internalTLSSecret: bronzeward-internal-tls
    internalTLSCAConfigMap: bronzeward-internal-ca
    database:
      host: postgres.db.svc
      passwordSecret: bronzeward-database
    secretStore:
      address: https://openbao.example.com:8200
    oidc:
      issuer: https://idp.example.com
      audience: "<project ID>"          # quote IDs: a bare number is refused
      cliClientId: "<CLI client ID>"
      webClientId: "<web client ID>"
    roles:
      viewer:    [{group: bw-viewers,    installation: true}]
      author:    [{group: bw-authors,    installation: true}]
      publisher: [{group: bw-publishers, installation: true}]
      warden:    [{group: bw-approvers,  installation: true}]
      admin:     [{group: bw-recovery,   installation: true}]
    exposure: {type: httproute, gateway: {name: public, namespace: gateways, sectionName: https}}
```

The names `bronzeward` are fixed; a second installation goes into another namespace.

To include the services, replace the two blocks with `database: {provisioning: in-cluster}` and
`secretStore: {provisioning: in-cluster, tlsSecret: bronzeward-openbao-tls}`. Each is created once and then
yours: a later release does not change it, and removing Bronzeward leaves it and its data.

A wrong or unknown parameter stops the whole installation and changes nothing. Read the reason with
`kubectl -n bronzeward get resourceset bronzeward`.

## Setting up OpenBao

The ResourceSet writes the ConfigMap `bronzeward-openbao-setup`: the script `setup.sh`, which reads your
names and namespace as its defaults, and one policy per identity with your key names.

### An included OpenBao

It starts empty and locked, and Bronzeward is not ready until you set it up. The ResourceSet has already
applied OpenBao and the ConfigMap: apply no manifest by hand. A script did these steps on a throwaway cluster,
without the static seal; the commands below were not typed as they stand.

Setting up later than Flux's timeouts is fine: apply nothing again. What each object reports meanwhile is in the
[specification](../../spec/kubernetes-deployment.md#while-openbao-is-not-set-up).

**With `secretStore.seal.type: static`**, create the key before you write the three objects, and name the
Secret in `secretStore.seal.keySecret`:

```sh
( mkdir -m 700 seal-key && cd ./seal-key &&
  ( umask 077; openssl rand 32 >unseal.key ) &&
  kubectl -n bronzeward create secret generic bronzeward-openbao-seal --from-file=unseal.key )
```

Keep a copy of `seal-key/unseal.key` outside the cluster, apart from every backup, then delete the
directory. Read [what this seal risks](kubernetes-database-and-openbao.md#unlocking-by-itself-the-static-seal).

**Initialise**, once the pod runs:

```sh
kubectl -n bronzeward wait --for=create pod/bronzeward-openbao-0 --timeout=5m
kubectl -n bronzeward wait --for=jsonpath='{.status.phase}'=Running pod/bronzeward-openbao-0 --timeout=5m
kubectl -n bronzeward exec -it bronzeward-openbao-0 -- sh
```

Inside the pod:

```sh
bao operator init -key-shares=1 -key-threshold=1   # store the unseal key and root token elsewhere
bao operator unseal                                # asks for the unseal key; again after every restart
```

With the static seal, initialise with `bao operator init -recovery-shares=1 -recovery-threshold=1` instead
and leave out `bao operator unseal`.

**Set it up** with `secretStore.setup: manual`, still inside the pod:

```sh
read -r -s BAO_TOKEN && export BAO_TOKEN           # paste the root token; it is written nowhere
```

Then, on its own:

```sh
sh /setup/setup.sh && bao token revoke -self && unset BAO_TOKEN
```

If the script fails, the token is kept: fix the cause and run that line again, or revoke the token.

**With `secretStore.setup: job`**, also set `secretStore.rootTokenSecret: bronzeward-openbao-root`, leave
the pod shell (`exit`) and store the root token. The Job revokes it, and anyone who can read Secrets or
create pods in the namespace can use it until then:

```sh
read -r -s T && printf %s "$T" |
  kubectl -n bronzeward create secret generic bronzeward-openbao-root --from-file=token=/dev/stdin; unset T
```

```sh
kubectl -n bronzeward wait --for=condition=complete job/bronzeward-openbao-setup --timeout=10m &&
  kubectl -n bronzeward delete secret bronzeward-openbao-root
```

Then set `setup: manual`, which removes the Job. If the Job did not succeed, read
`kubectl -n bronzeward logs job/bronzeward-openbao-setup`; delete the Job and Flux creates it again. If you
give up, revoke the root token by hand before you delete the Secret: deleting it revokes nothing.

### Your own OpenBao

Take the files from the ConfigMap and run the script against it, with `BAO_ADDR` and `BAO_CACERT` set.
These commands were not run:

```sh
mkdir bronzeward-openbao-setup && cd bronzeward-openbao-setup
for f in setup.sh bw-ingestion.hcl bw-compiler.hcl bw-metadata.hcl bw-executor.hcl bw-signer.hcl \
  bw-presence.hcl bw-orphan-report.hcl; do
  kubectl -n bronzeward get configmap bronzeward-openbao-setup -o "go-template={{index .data \"$f\"}}" >"$f"
done
read -r -s BAO_TOKEN && export BAO_TOKEN    # a root token made for this; it is written nowhere
```

Then, on its own:

```sh
BW_KUBERNETES_NAMESPACE=bronzeward sh setup.sh && bao token revoke -self && unset BAO_TOKEN
```

If the script fails, the token is kept: fix the cause and run that line again, or revoke the token.
The script does not configure how your OpenBao checks this cluster's tokens; see
[pod sign-in](../README.md#pod-sign-in).

## Changes afterwards

- A changed parameter of Bronzeward gives new pods. A change to an included database or OpenBao does not
  reach the existing object: those are yours after creation. A backup added later needs
  [one step of yours](kubernetes-parameters.md#adding-a-backup-later).
- Flux deletes what you switched off, such as `exposure.type: none` or the setup Job, only after the
  health checks pass, among them the application's and an included database's. While one fails, it stays.
  A change from one route type to another is not held back: the old route goes as the new one is applied.
- `stopped: true` stops the pods, the console with them, and waits for no database; Flux may first finish
  a health check that is running (not tested). The ResourceSet itself stays not ready while an included
  database is unhealthy.
- A changed Secret restarts nothing. After a new database password or authority:
  `kubectl -n bronzeward rollout restart deployment/bronzeward`.
- A longer `execution.maxTransportDeadline` can need a higher `talos.maxCertLifetime`, or the server
  refuses its configuration.
- Upgrade, stop, recovery and removal are described in the
  [specification](../../spec/kubernetes-deployment.md#7-operating-it). Their commands were not run.

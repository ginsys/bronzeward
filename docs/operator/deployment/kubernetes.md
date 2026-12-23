# Kubernetes: installing with a ResourceSet

A [Flux Operator](https://fluxoperator.dev/) ResourceSet installs Bronzeward from your parameters:
the Deployment, its configuration files, an optional PostgreSQL and OpenBao, and an optional route. The
design is in the [deployment specification](../../spec/kubernetes-deployment.md); every value you can set
is in the [parameters](kubernetes-parameters.md). Without Flux, use
[the plain manifests](kubernetes-database-and-openbao.md).

## What works today

**You cannot install Bronzeward this way yet.** The template is in the repository and its rendering is
tested, but nothing on this page was run on a cluster
([ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612)), and three parts are missing:

- No release publishes container images
  ([ginsys/bronzeward#1609](https://github.com/ginsys/bronzeward/issues/1609)).
- No release publishes or signs the `oci://` artifact the objects below pull
  ([ginsys/bronzeward#1611](https://github.com/ginsys/bronzeward/issues/1611)).
- Bronzeward has no health listener
  ([ginsys/bronzeward#1597](https://github.com/ginsys/bronzeward/issues/1597)). The Deployment's probes
  fail, so Kubernetes restarts the server container and the pod does not become ready.

The file `deploy/kubernetes/install/resourceset.yaml` is a template. A release fills in its version, image
digests, OpenBao script and policies with `scripts/release/fill-resourceset.py`. Applied unfilled, it
renders nothing and says so.

## Before you start

1. A namespace, here `bronzeward`. **The namespace is the trust boundary:** whoever can create pods or read
   Secrets in it can reach what Bronzeward can reach, and whoever writes the parameters administers it.
2. Flux's source-controller and kustomize-controller, and the Flux Operator (designed against 0.65.0).
3. As a cluster administrator, apply `deploy/kubernetes/prerequisites/`: the ServiceAccount
   `bronzeward-reconciler`, which Flux applies everything as and which is limited to this namespace and
   cannot read Secrets, and the binding that lets an included OpenBao check pod tokens. In another
   namespace, change the namespace in both files.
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

The artifact the first one pulls is not published or signed yet
([ginsys/bronzeward#1611](https://github.com/ginsys/bronzeward/issues/1611)).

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

**An included OpenBao** starts empty and locked. Bronzeward is not ready until it is set up. Follow
[Start, initialise and set up](kubernetes-database-and-openbao.md#start-initialise-and-set-up) with these
differences: the ResourceSet makes the ConfigMap, so do not make it; and with `secretStore.setup: job` set
the parameter back to `manual` afterwards, which removes the Job. With the static seal, create the key
first ([unlocking by itself](kubernetes-database-and-openbao.md#unlocking-by-itself-the-static-seal)).

**Your own OpenBao:** take the files from the ConfigMap and run the script against it, with `BAO_ADDR`,
`BAO_CACERT` and `BAO_TOKEN` set. These commands were not run:

```sh
mkdir bronzeward-openbao-setup && cd bronzeward-openbao-setup
for f in setup.sh bw-ingestion.hcl bw-compiler.hcl bw-metadata.hcl bw-executor.hcl bw-signer.hcl \
  bw-presence.hcl bw-orphan-report.hcl; do
  kubectl -n bronzeward get configmap bronzeward-openbao-setup -o "go-template={{index .data \"$f\"}}" >"$f"
done
BW_KUBERNETES_NAMESPACE=bronzeward sh setup.sh
```

The script does not configure how your OpenBao checks this cluster's tokens; see
[pod sign-in](../README.md#pod-sign-in).

## Changes afterwards

- A changed parameter gives new pods. A change to an included database or OpenBao does nothing: those
  objects are yours after creation.
- A changed Secret restarts nothing. After a new database password or authority:
  `kubectl -n bronzeward rollout restart deployment/bronzeward`.
- A longer `execution.maxTransportDeadline` can need a higher `talos.maxCertLifetime`, or the server
  refuses its configuration.
- Upgrade, stop, recovery and removal are described in the
  [specification](../../spec/kubernetes-deployment.md#7-operating-it). Their commands were not run.

# Kubernetes: installing with a ResourceSet

A [Flux Operator](https://fluxoperator.dev/) ResourceSet installs Bronzeward from your parameters:
the Deployment, its configuration files, an optional PostgreSQL and OpenBao, and an optional route. The
design is in the [deployment specification](../../spec/kubernetes-deployment.md); every value you can set
is in the [parameters](kubernetes-parameters.md). Without Flux, use
[the plain manifests](kubernetes-database-and-openbao.md).

## What works today

**It runs on one cluster in use, with one replica, and was updated there twice**
([how far that was tested](upgrade.md#update-without-a-stop)). A restore there, and more than one replica
there, are not tested. The images and the signed artifact are published and can be read without a login. On a throwaway cluster, `v0.1.0-alpha.1` was installed from the published artifact
with its signature checked, a PostgreSQL and an OpenBao the deployment does not own, an HTTPS route and
sign-in against Zitadel, and both services were restored from backups after their loss. The database was also
backed up to an object store and restored to a chosen time
([record](../../design/research/20261224-kube-shape-rehearsal.md)).

The template's rendering is tested. Another run on a throwaway cluster installed it with an included database
and OpenBao, from locally built images and with no signature check
([record](../../design/research/20261224-slow-openbao-initialisation.md)). Later runs covered two replicas, an
update to a locally built release and its rollback, removal, the included database's first start, and an apply
whose pod was deleted
([record](../../design/research/20261224-kube-shape-rehearsal.md#several-pods-an-update-and-a-rollback)). A further
run of `v0.1.0-alpha.1` covered two pods answering behind one Service, what the route adds, a long event stream
and a restart of the included OpenBao after removal
([record](../../design/research/20261224-kube-shape-rehearsal.md#two-pods-behind-one-service)). Two updates
between published releases ran on a cluster in use with one replica. One more, with two replicas, its way back and
the update again ran on a throwaway cluster
([record](../../design/research/20261224-kube-shape-rehearsal.md#the-update-between-two-published-releases)). On a
throwaway cluster, an included database and OpenBao lost their volumes and came back from their backups
([steps](kubernetes-database-and-openbao.md#restoring-both-included-parts)).

The file `deploy/kubernetes/install/resourceset.yaml` is a template. A release fills in its version, image
digests, OpenBao script and policies with `scripts/release/fill-resourceset.py`. Applied unfilled, it
renders nothing and says so.

## Before you start

In releases after `v0.1.0-alpha.1`, the pod needs **Kubernetes 1.30 or later**: both its containers wait
10 seconds before they stop, with a
[sleep hook](https://kubernetes.io/docs/concepts/containers/container-lifecycle-hooks/) that is on by default
[from 1.30](https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/).
The example below installs `v0.1.0-alpha.3`, which has the wait; `v0.1.0-alpha.1` has none. The install
below also needs a version that your Flux supports: [Flux 2.8](https://fluxcd.io/blog/2026/02/flux-v2.8.0/)
lists 1.33 to 1.35.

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
| Secret `secretStore.seal.credentialsSecret` | `VAULT_TRANSIT_SEAL_TOKEN`, another OpenBao's token | `secretStore.seal.type: transit` |
| Secret `secretStore.seal.caSecret` | `ca.crt` | `transit`, and the other OpenBao's authority is private |
| Secret `secretStore.rootTokenSecret` | `token`, temporary | `secretStore.setup: job` |
| Secret `caBundleSecret` | `ca.crt` | A private authority, such as your identity provider's or database's |
| Secret `exposure.tlsSecret` | your public certificate | `exposure.type: ingress` |

No parameter holds a secret value: parameters are copied into object status and ConfigMaps.

**The pod must reach the Talos machines.** The server connects to them on TCP port 50000, and on
another port where an endpoint you give or record names one. The deployment ships no network policy.
Where a network policy or a firewall limits what leaves the pod, allow those ports; while they are closed,
[connecting a cluster](../clients/connect-a-cluster.md) fails as if no machine answered.

With an external database and the default `database.sslMode: verify-full`, or with `require`, a private
authority goes into `caBundleSecret`: the deployment always gives the driver a root certificate file, so
`require` checks the authority too.

## The three objects you write

The release workflow publishes and signs the artifact of each release, and the `verify` block
below accepts that workflow on `main` only.

```yaml
apiVersion: source.toolkit.fluxcd.io/v1
kind: OCIRepository
metadata: {name: bronzeward, namespace: bronzeward}
spec:
  interval: 10m
  url: oci://ghcr.io/ginsys/bronzeward/deploy
  ref: {tag: v0.1.0-alpha.3}          # the version, only here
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
      scopes: "urn:zitadel:iam:org:project:id:<project ID>:aud"   # Zitadel: see the identity provider page
    roles:
      viewer:    [{group: bw-viewers,    installation: true}]
      author:    [{group: bw-authors,    installation: true}]
      publisher: [{group: bw-publishers, installation: true}]
      warden:    [{group: bw-approvers,  installation: true}]
      admin:     [{group: bw-recovery,   installation: true}]
    exposure: {type: httproute, gateway: {name: public, namespace: gateways, sectionName: https}}
```

The names `bronzeward` are fixed; a second installation goes into another namespace.

A `digest` in this `ref` pins only what this source gives: the installer under `install/`, and the
`prerequisites/` files if you take them from the same artifact. The installer names the server's and web's images
by digest, unless you set `images.server` or `images.web`. The manifests it applies come from a second OCIRepository that the ResourceSet makes, which follows the
release's **tag**: there the signature check is what protects you, and `source.verify: false` removes it. A
`digest` wins over the tag, so with one set, change it too when you upgrade or go back.

Set `oidc.maxTokenLifetime` to at least your provider's access token lifetime, or shorten that one:
Zitadel's default is 12 hours and Bronzeward's is 15 minutes. The server refuses a token that lives longer than
the limit; signing in again does not help. Releases after `v0.1.0-alpha.1` say so in both clients at the first
sign-in, with the two values. `v0.1.0-alpha.1` only refuses, without the reason: at a first sign-in its command
line's `login` succeeds and the next command is refused. A longer limit accepts longer-lived tokens, and a copied token works until it expires, plus 60 s of leeway.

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

**With `secretStore.seal.type: transit`**, read
[what you trade and do steps 1 to 3](kubernetes-database-and-openbao.md#unlocking-by-itself-another-openbao-the-transit-seal)
before you write the three objects.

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

With the static or the transit seal, initialise with
`bao operator init -recovery-shares=1 -recovery-threshold=1` instead and leave out `bao operator unseal`.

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

The same script sets it up, with your own login and no root token. You need the `bao` command line 2.6 and
the rights in [`operator-rights.hcl`](../../../deploy/kubernetes/options/openbao-setup/operator-rights.hcl).
A policy in the root namespace has to name the `bronzeward/` paths: a rule for `sys/*` does not reach into
a namespace.

Take the script and the policies from the release you install:

```sh
VERSION=vX.Y.Z-alpha.N    # the release you install
git clone --depth 1 --branch "$VERSION" https://github.com/ginsys/bronzeward/
mkdir openbao-setup
cp bronzeward/deploy/kubernetes/options/openbao-setup/setup.sh openbao-setup/
for i in ingestion compiler metadata executor signer presence orphan-report; do
  cp "bronzeward/fixtures/openbao/policies/bw-$i.hcl" openbao-setup/
done
```

Sign in as you normally do, look first, then run it:

```sh
export BAO_ADDR=https://openbao.example.com BAO_CACERT="$PWD/openbao-ca.crt"
bao login -no-print -method=oidc                           # or however you sign in; not run for this page
export BW_KUBERNETES_NAMESPACE=bronzeward
export BW_KUBERNETES_HOST=https://kubernetes.default.svc   # read below first
sh openbao-setup/setup.sh --dry-run                        # reads only; says what a run would change
```

Read what it says. When it ends in `setup: dry run: nothing was written` and you want those changes:

```sh
sh openbao-setup/setup.sh
```

The script uses the login `bao` stored; a `BAO_TOKEN` already set in your shell wins over it. Run by
hand it revokes nothing, so your login stays. Where a right is missing it stops at that call: add the
right and run it again.

**How OpenBao checks a pod's token.** With `BW_KUBERNETES_HOST` set, the script writes the auth mount's
configuration. For an OpenBao inside this cluster use `https://kubernetes.default.svc` and bind its
ServiceAccount to `system:auth-delegator`; no reviewer token is stored. Leave the variable unset for an
OpenBao outside the cluster, or for a mount you have configured already (writing replaces the whole
configuration), and see [OpenBao Kubernetes auth](https://openbao.org/docs/auth/kubernetes/).

If you changed `secretStore.namespace`, `auth.mount`, `auth.audience`, `keys`, `signer`, `presence` or
`report`, set `BW_BAO_NAMESPACE`, `BW_AUTH_MOUNT`, `BW_AUDIENCE`, `BW_KEY_*`, `BW_SIGNER`, `BW_PRESENCE`
or `BW_REPORT` to match. With other key names, change them in the `.hcl` files too, and the paths in the
rights with another namespace or mount.

## The first admin

Sign in, for example with [`bronzewardctl`](../clients/contexts.md). Roles come from the groups in `roles`.
Where no group maps to `admin`, or no `admin` can act, grant it in the server's pod. Otherwise somebody to whom
no group gives a role gets one from an admin. The refusal somebody gets with no role at all names their subject:

```sh
kubectl -n bronzeward exec deploy/bronzeward -c server -- \
  /bronzeward grant-admin -config /etc/bronzeward/bronzeward.yaml -subject '<their subject>' \
  -reason "first admin" -operator '<your subject>'
```

It grants `admin` for the whole installation; [the operator guide](../README.md#identities-and-roles) says
what else to know about it.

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
- An external database rebuilt after a loss can have a new authority, as a new CloudNativePG cluster does.
  Before you start Bronzeward for [recovery](../recovery.md), write the new database's CA certificate into
  `ca.crt` of `caBundleSecret`, and keep the other private authorities that are in it.
- A longer `execution.maxTransportDeadline` can need a higher `talos.maxCertLifetime`, or the server
  refuses its configuration.
- A pod lost while it sends an apply, before it recorded the node's answer: another pod takes the operation over
  and leaves it `unresolved`, without sending again. An `admin` settles it, no sooner than the attempt's transport
  deadline and then the settle floor after it (1 minute and 30 s by default, both configurable). Read
  [which two observations to use](../recovery.md#account-for-an-attempt-with-no-response), then run
  `bronzewardctl machine observations <machine>` and
  `bronzewardctl recovery account <operation> <attempt> --start <observation> --end <observation>`, with
  `--explanation <text>` where the machine's resource version moved between the two;
  `bronzewardctl operation show <operation>` names the attempt. Once it is accounted for, Bronzeward may send the
  apply again where the node still has the old configuration. A pod stopped in order waits for the answer
  first. It can exit before the node answers where the server's `execution.maxTransportDeadline` is now lower
  than the one the plan was made with ([Stopping a server](../recovery.md#stopping-a-server)).
- Upgrade, stop, recovery and removal are described in the
  [specification](../../spec/kubernetes-deployment.md#7-operating-it). Its commands were not run as written; the
  [rehearsal record](../../design/research/20261224-kube-shape-rehearsal.md#the-commands) shows what ran for stop and
  recovery, as evidence.

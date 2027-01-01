# Kubernetes deployment

Specification of a general-purpose Kubernetes deployment of Bronzeward
([ginsys/bronzeward#1595](https://github.com/ginsys/bronzeward/issues/1595)): plain manifests in a Flux OCI
artifact, deployed with parameters through a ResourceSet. It is a post-PoC design, not a PoC contract.

**Status: accepted by the owner on 23 December 2026. Partly built:** the manifests of §3 and §6, the
ResourceSet of §5, and the release workflow's publish and sign step of §4, which `v0.1.0-alpha.1` ran. On a
throwaway cluster
([ginsys/bronzeward#1617](https://github.com/ginsys/bronzeward/pull/1617),
[ginsys/bronzeward#1624](https://github.com/ginsys/bronzeward/pull/1624)) the database, OpenBao with setup by
hand and by the Job, the static seal, and Bronzeward with locally built images and without health probes were
run. The ResourceSet has installed an included database and OpenBao on a throwaway cluster, from locally built
images and an unsigned artifact, for the slow initialisation test
([record](../design/research/20261224-slow-openbao-initialisation.md)). Upgrade, rollback, removal and the route
ran later, with an external database and OpenBao
([record](../design/research/20261224-kube-shape-rehearsal.md)). The owner:
"Validate version 9 and start the build. Keep manual OpenBao unlocking as the default and static unlocking as the
second option. Include a test where manual OpenBao initialization takes longer than the Flux timeout and confirm
automatic recovery. Installation on kube remains a separate decision."

Code statements are read from `main` at commit 195ad3544; the cited files are unchanged at 741f3c640. "You" is
the operator who installs it.

Installing it on a particular cluster is a separate step with its own decision (§7, "The install on `kube`"). A
choice for one cluster is a parameter value, never a limit of the design. The
[current design](../design/Talos_Configuration_and_Machine_Management_Design.md) records what this specification
adds after the PoC (§7.7, §7.8). Its PoC limits (one instance, manual unsealing) stand until there is evidence.

**The first release of this deployment needs three changes to the program:**

| Change | Issue | State |
|---|---|---|
| Sign in to OpenBao with the pod's Kubernetes identity | [ginsys/bronzeward#1596](https://github.com/ginsys/bronzeward/issues/1596) | Built |
| Run several pods safely, with health endpoints | [ginsys/bronzeward#1597](https://github.com/ginsys/bronzeward/issues/1597) | Built; tested in CI, and two pods measured on a throwaway cluster |
| Update without a stop | [ginsys/bronzeward#1598](https://github.com/ginsys/bronzeward/issues/1598) | Built; tested in CI; a restart of the pods, and an update to a locally built release, measured on a throwaway cluster |

## 1. What you get

**Not run on a real cluster.** The images and the signed artifact are published and can be read without a
login. An install from the published artifact was rehearsed on throwaway clusters
([record](../design/research/20261224-kube-shape-rehearsal.md)); nobody has run it on a real
cluster. The licence is Apache-2.0
([ginsys/bronzeward#16](https://github.com/ginsys/bronzeward/issues/16)). This design is ready to build from.

The release workflow builds both container images of §3 from the release's archives
([ginsys/bronzeward#1609](https://github.com/ginsys/bronzeward/issues/1609)). This changes the release channel
decided in [ginsys/bronzeward#262](https://github.com/ginsys/bronzeward/issues/262), GitHub Releases only and
no container image: a deployment on Kubernetes needs images.

**The idea.** Each release publishes one Flux OCI artifact holding plain Kubernetes manifests and one
ResourceSet (the Flux Operator's templating object). You write your parameters once; the ResourceSet turns them
into the configuration file and the Flux objects that apply the manifests.

```text
your Git                               cluster
--------                               -------
OCIRepository (pins the version) ----> artifact bronzeward/deploy:<version>
Kustomization "install"  ------------> ./install   -> ResourceSet
ResourceSetInputProvider (parameters)      |
                                           v
                        OCIRepository bronzeward-<version>   (the source of everything below)
                        ConfigMaps (server file, client file, OpenBao setup)
                        Kustomization database  -> ./options/postgres-cloudnativepg   (only if in-cluster)
                        Kustomization app       -> ./base                              (after database)
                        Kustomization route     -> ./options/exposure-<type>          (after app, if chosen)
                        Kustomization vault     -> ./options/openbao                  (only if in-cluster)
                        Kustomization setup     -> ./options/openbao-setup            (only if setup: job)
```

No object waits for a person before it is applied: Bronzeward's Kustomization is not ordered after OpenBao,
which you initialise by hand. Bronzeward becomes ready once you have done that (§7).

**The version is written in one place,** the tag of your OCIRepository. The release writes its own tag into its
ResourceSet, which creates a second source pinned to that tag and applies everything else from it. So when you
change the tag, manifests move only after the new template has accepted your parameters, together with the new
configuration. A release tag that is itself moved is different: the second source follows it without waiting for
a new template to accept your parameters.

**Options and their support status** (design §7.7):

| Parameter value | Status in the Bronzeward design | What the deployment does |
|---|---|---|
| `database.type: postgresql`, `provisioning: external` (default) | Supported | Connects to your server |
| `database.type: postgresql`, `provisioning: in-cluster` | Supported database; CloudNativePG is an example the design names (§14.2), run here on throwaway clusters only | Creates a CloudNativePG cluster that you own |
| `database.type: sqlite` | Deferred until dispatch safety is evidenced | Refuses, with that reason |
| `database.type: mysql` or `mariadb` | Unsupported, no evidence | Refuses, with that reason |
| `secretStore.type: openbao`, `provisioning: external` (default) | Supported (KV v2 and Transit) | Connects to your server, which you set up |
| `secretStore.type: openbao`, `provisioning: in-cluster` | Supported provider; one node with integrated Raft is the topology with evidence; this deployment of it has run on throwaway clusters only | Runs one OpenBao that you initialise; you or a setup Job fill it |
| `secretStore.seal.type: shamir` (default, in-cluster) | Manual unseal, the design's decision (§7.8 item 4) | You unlock OpenBao after every restart |
| `secretStore.seal.type: static` | Auto-unseal is unmeasured and unsupported (§7.7); the owner chose to support it (D8) | OpenBao unlocks itself with a key in a Secret |
| `secretStore.seal.type: transit` | The same; built after the first release (D8) | OpenBao unlocks itself through another OpenBao |
| `secretStore.seal.type`: a cloud KMS name, `kmip` or `pkcs11` | The same; **planned, built after the first release** | Refuses, saying it is planned |
| `secretStore.type: age` | Local age store: not selected | Refuses, with that reason |
| `secretStore.type: sops` | Import and export only, not a provider | Refuses, with that reason |
| any other value, HashiCorp Vault included | Not evaluated | Refuses as unknown |
| `replicas: 1` (default) | Supported | One Bronzeward pod |
| `replicas` above 1 | Required of the first release (ginsys/bronzeward#1597). Several instances on one database are tested in CI; two pods behind one Service were measured on a throwaway cluster ([ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612)) | Runs that many pods |

A small installation that needs less than PostgreSQL and OpenBao is a recorded future option
([ginsys/bronzeward#1332](https://github.com/ginsys/bronzeward/issues/1332)); the `type` parameters are where it
would appear.

**The evidence today covers** one PostgreSQL server and, but for the rehearsal below, one OpenBao node (design §7.7;
`docs/operator/README.md:48-49`); that rehearsal also ran PostgreSQL 17.12. For Bronzeward it covers several
instances on one database, tested in CI (ginsys/bronzeward#1597), and two pods behind one Service, measured on a
throwaway cluster ([ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612)). A
[rehearsal](../design/research/20261224-kube-shape-rehearsal.md#controls) on an external three-node OpenBao deleted
its active pod once: another became active, and Bronzeward read as ready on the same pod after the failover (it was
not read during it). It also restored a snapshot. Database and OpenBao replicas are not part of this design.

## 2. What the code asks of a deployment

| Fact | Source | Consequence here |
|---|---|---|
| One YAML file, `-config`; unknown fields refused | `internal/config/config.go:307,317` | The ResourceSet renders the whole file; each setting is a named parameter. **One file per release**: an old program would refuse a new release's setting |
| The DSN is in that file, but the PostgreSQL driver also reads `PGPASSWORD`. `migrate` and `serve` both open it | `config.go:332`; `cmd/bronzeward/main.go:91-111`; `internal/database/database.go:20-24` | The file holds no password; both containers get the password and the certificates |
| OpenBao identities use token files, which are renewed, or the pod sign-in of §6 (compilation §1.1) | `internal/provider/token.go`, `signin.go` | The deployment uses the pod sign-in |
| `migrate` is the only way the schema changes; `serve` refuses a schema that is older than its own or no longer admits it | `cmd/bronzeward/main.go:91,175`; `docs/operator/deployment/upgrade.md` | A migrate step before the server; old and new run together (ginsys/bronzeward#1598) |
| Plain HTTP, no static files; `/livez` on the API listener and a health listener of its own, neither needing a token | `internal/server/server.go`; `hosting.md:6`; persistence-api §9.5 | A web server beside it that ends TLS; the pod's probes use the health listener |
| The console needs a web server that sends the headers of `web/headers.json` | `hosting.md:93-106` | A web container: the pinned Caddy image with the console files |
| The console and CLI accept only an `https` issuer (or `http` to loopback) | `hosting.md:137-139` | The deployment refuses an `http` issuer |

## 3. The plain manifests

`base/` holds no template text. It can be read, linted and applied by hand.

| Object | Content |
|---|---|
| ServiceAccount `bronzeward` | No Kubernetes API access; `automountServiceAccountToken: false`. It is the pod's identity towards OpenBao |
| Deployment `bronzeward` | `replicas` pods (default 1), `RollingUpdate` with `maxUnavailable: 0`, `maxSurge: 1`, preferred anti-affinity, non-root, read-only root filesystem |
| PodDisruptionBudget `bronzeward` | Only with `replicas` 2 or more, created by the ResourceSet: `maxUnavailable: 1` |
| volume `bao-token` | A projected ServiceAccount token for OpenBao's audience, 600 s, mounted in `server` only |
| init `prepare` | web image; builds the certificate bundle (§5.3) in a memory volume |
| init `migrate` | server image; `bronzeward migrate`; the same configuration file, `PGPASSWORD`, certificate variables and mounts as `server` |
| container `server` | server image; `serve`; the API on `127.0.0.1:8080` only; a health listener on 8082 (ginsys/bronzeward#1597); `PGPASSWORD`, `SSL_CERT_FILE`, `PGSSLROOTCERT` |
| container `web` | web image (Caddy and console files); **HTTPS on 8443** with your certificate; serves the client file from the ConfigMap; passes `/api/v1/*` and `/livez` to the server |
| Service `bronzeward` | port 443 to the web container only |

**Replacing a pod.** `server` and `web` sleep 10 seconds before they stop (`preStop`), because a gateway can
still send to a pod for a moment after its deletion. The sleep counts inside `terminationGracePeriodSeconds`,
which is the longest send to a machine plus 30 seconds: 20 of those 30 seconds remain. It needs Kubernetes 1.30.
Measured on one gateway (Cilium 1.20.5) with two replicas, by `rollout restart` and not by a release change.

**Images.** `bronzeward` (the static server binary) and `bronzeward-web` (the Caddy image pinned in
`packaging/versions.env`, the console's `dist/` files and the Caddy configuration). Each carries `LICENSE` and
`THIRD_PARTY_NOTICES.txt` (the program ships MPL-2.0 Talos modules). The artifact references both by digest.

**The web configuration differs from the reference one.** The reference `Caddyfile` obtains its own certificate
for the site name (`hosting.md`, "Caddy"). In the pod it listens on `:8443`, answers any host name and uses the
certificate from `internalTLSSecret`. Caddy does not notice a renewed certificate file by itself, so the web
container runs `caddy reload --force` on a timer
([Caddy](https://caddyserver.com/docs/command-line#caddy-reload) documents that it reloads loaded certificates).
`render-caddy.py --pod` renders this variant and `mise run hosting` tests it. The page headers name the identity
provider, so the web container needs `BW_ISSUER_ORIGIN` and `BW_PROVIDER_ORIGINS` (from `oidc.providerOrigins`,
§5) in its environment, as the reference configuration does. The timer is hourly unless `BW_RELOAD_SECONDS`
says otherwise.

### Health probes

| Probe | `server` | `web` |
|---|---|---|
| Liveness | Health listener, 8082: the process works, no database query | A static file over HTTPS on 8443: a server restart must not restart the web server |
| Readiness | Health listener, 8082: the database answers, its schema is one this program serves, and each identity has signed in to OpenBao once (§6) | `/livez` over HTTPS on 8443, so a broken web server or pass-through takes the pod out of the Service |

The separate health listener is needed because the API listens on loopback, where the kubelet cannot reach it.
Its contract is [persistence and API §9.5](persistence-api.md#95-the-health-listener).

### Several pods

The owner requires that Bronzeward can run one pod or several. The manifests are shaped for that: one configuration,
one ServiceAccount, a plain Deployment and Service. What the program does, tested with several instances on one
database in CI, and in part with two pods on a throwaway cluster (§1):

| Question | On `main` today | The first release needs |
|---|---|---|
| A pod starts while another is applying | It takes over only the applies of an instance whose registration has stayed lapsed, or that has none (`internal/api/instance.go`) | Built (ginsys/bronzeward#1597): each instance registers in the database and renews that |
| A pod dies | Its applies wait until another pod has seen its registration lapsed for its lease, or an admin takes over | The same registration |
| Drift checks | Every pod runs the loop, and each of its observation starts claims the machine in the database, so for the installation at most one such start of a machine is recorded per `execution.driftInterval` (`internal/api/drifter.go`, `internal/api/observe.go`) | Built (ginsys/bronzeward#1597) |
| Recovery reads | Every pod runs the loops; a recovery read is dropped, under the machine's lock, where another was recorded, or begun and left unfinished, within `execution.settleFloor` (`internal/api/observe.go`) | Built |
| Several pods migrating at once | A database lock applies each step once (`internal/migrate/migrate.go:150-152`) | Kept |
| Old and new versions together | `serve` admits a newer schema while the floor allows its program (`internal/migrate/migrate.go`), one release at a time | Built (ginsys/bronzeward#1598): migrations only add, and remove a release later; `migrate` records the oldest version admitted, ends older programs' database connections, and every new connection is checked |

Already fine today: the owner name of an instance is instance, process ID and a random token
(`internal/api/api.go:240`); publication, adoption, alerts, clean-up and event streams go through the database;
the server stops cleanly on a signal (`cmd/bronzeward/main.go:229`). A recovery start runs one pod only
(`recovery.md:223`): `recoveryStart: true` sets one pod and `Recreate`, whatever `replicas` says.

**To verify when building.** The pinned Caddy image as a non-root user with dropped capabilities; a port-only
site address with a loaded certificate answers every host name; readiness is true during a recovery start, or
the Service cannot deliver the recovery entry. During an update a browser can get the console page from a new
pod and one of its files from an old one: the test of ginsys/bronzeward#1598 has to cover the console.

**What another pod in the cluster can reach.** Ports 8443 and 8082 by pod address. Every API request needs a
token; the health paths need none and hold no data. A NetworkPolicy is yours.

## 4. The OCI artifact

**Content.**

```text
base/                              deployment.yaml  service.yaml  serviceaccount.yaml
options/postgres-cloudnativepg/    cluster.yaml
options/postgres-backup/           scheduledbackup.yaml  and a patch of the Cluster
options/openbao/                   statefulset.yaml  service.yaml  serviceaccount.yaml  config.yaml
options/openbao-setup/             job.yaml  serviceaccount.yaml
options/openbao-static-seal/       config.yaml  and a patch of the StatefulSet
options/openbao-transit-seal/      config.yaml  and a patch of the StatefulSet
options/exposure-httproute/        httproute.yaml  backendtlspolicy.yaml
options/exposure-ingress/          ingress.yaml
prerequisites/                     reconciler-rbac.yaml  openbao-token-review.yaml   (you apply these)
install/                           resourceset.yaml
```

Each directory also has its `kustomization.yaml`. In the repository this lives under `deploy/kubernetes/`.

**Name and version.** `oci://ghcr.io/ginsys/bronzeward/deploy`, tag equal to the release
(`v0.N.0-alpha.M`). One artifact per release, never a moving tag such as `latest`.

**Build.** The release workflow sets the image digests, writes the release tag and the OpenBao policies (from
`fixtures/openbao/policies`) into `install/resourceset.yaml`, runs `flux push artifact` with `--source`,
`--revision` and `--reproducible` ([Flux OCI artifacts](https://fluxcd.io/flux/cheatsheets/oci-artifacts/)) and
signs with cosign, keyless. The artifact and images are public on `ghcr.io/ginsys` (D4). Two builds of one commit
with the same images give one digest, so a rerun of the run's failed jobs pushes nothing where the tag already
holds that digest, and then signs it (a rerun of every job stops at the release's existing Git tag). A tag that
holds anything else is refused, never moved. The release is published only after its artifact is signed.

**Signature.** The expected identity is the release workflow: `.github/workflows/release.yml` signs in its own job,
and a real release runs from `main` only. A test (`internal/resourceset`) holds this block, the one of §5.1, the
template's and the operator page's equal and matching that identity, and a release verifies its own signature with
the page's patterns:

```yaml
verify:
  provider: cosign
  matchOIDCIdentity:
    - issuer: '^https://token\.actions\.githubusercontent\.com$'
      subject: '^https://github\.com/ginsys/bronzeward/\.github/workflows/release\.yml@refs/heads/main$'
```

A `digest` in your OCIRepository's `ref` covers only what you take from it, the installer and the prerequisites: the
ResourceSet's own OCIRepository follows the release's tag (§5.4), protected by the signature check. A `digest`
wins over the tag: where you set one, every change of the tag in §7 is a change of both.

**Why pin an exact tag.** An upgrade migrates the database, and goes one release at a time (`upgrade.md`).
A version range would take that step without you, and could skip a release.

## 5. The ResourceSet and its parameters

### 5.1 What you write

Before this:

1. The namespace. Flux's source-controller and kustomize-controller, and the Flux Operator.
2. `prerequisites/reconciler-rbac.yaml`: ServiceAccount `bronzeward-reconciler`, limited to this namespace and
   the object kinds of this design. Without it Flux applies as cluster administrator. With an included OpenBao
   also `openbao-token-review.yaml`, which lets OpenBao check pod tokens (a cluster-wide binding).
3. The Secrets and ConfigMap of §5.3. Your PostgreSQL and OpenBao if they are external; the CloudNativePG
   operator if the database is in-cluster.
4. For `httproute`: a Gateway with an HTTPS listener that admits this namespace and has a certificate for your
   host name, and **a Gateway implementation that supports BackendTLSPolicy**. For `ingress`: a controller that
   refuses or redirects plain HTTP and can connect to the pod with HTTPS and check its certificate.

**The namespace is the trust boundary.** Whoever can create pods or read Secrets in it can reach what Bronzeward
can reach, and whoever writes the parameters administers it. Give it to nothing else.

The example connects to existing services. To include them instead, replace the two blocks with
`database: {provisioning: in-cluster}` and
`secretStore: {provisioning: in-cluster, tlsSecret: bronzeward-openbao-tls}`, which unlocks by hand. For the
Secret key instead, add `seal: {type: static, keySecret: bronzeward-openbao-seal}` to it.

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
      address: https://openbao.vault.svc:8200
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

**The signature check is part of the example.** An installation without the `verify` block is unverified: Flux
applies whatever is under that tag. The install page says so. `source.verify` (default `true`) does the same for
the second source.

**Fixed names.** The OCIRepository and input provider are `bronzeward`; the generated objects start with
`bronzeward-`. A second installation goes in another namespace.

### 5.2 All parameters

| Name | Default | What it sets |
|---|---|---|
| `hostname` | required | Route host name and console address |
| `replicas` | `1` | Number of Bronzeward pods |
| `internalTLSSecret` | required | The pod's certificate: `tls.crt`, `tls.key`. It names `bronzeward.<namespace>.svc` |
| `internalTLSCAConfigMap` | required for `httproute` | ConfigMap with key `ca.crt`: the authority the gateway checks the pod against |
| `source.url`, `source.verify` | the published repository, `true` | Where the second source pulls from (a mirror) and whether it checks the signature |
| `database.type` | `postgresql` | See §6 |
| `database.provisioning` | `external` | `external` or `in-cluster` |
| `database.host`, `port`, `name`, `user` | host required; 5432, `bronzeward`, `bronzeward` | DSN. With `in-cluster` all four are set for you |
| `database.sslMode` | `verify-full` | `disable`, `require`, `verify-ca` or `verify-full` |
| `database.passwordSecret` | required when `external` | Secret with key `password` |
| `database.instances` | `1` | `in-cluster` only, at creation. Above 1 has no evidence here |
| `database.storage.size`, `class` | `10Gi`, cluster default | `in-cluster` only, at creation |
| `database.backup.objectStore`, `schedule` | none; both or neither | `in-cluster` only, at creation: an existing Barman ObjectStore and when to take a base backup |
| `secretStore.type` | `openbao` | See §6 |
| `secretStore.provisioning` | `external` | `external` or `in-cluster` |
| `secretStore.address` | required when `external` | `provider.address`; set for you in-cluster |
| `secretStore.auth.mount` | `kubernetes` | OpenBao's Kubernetes auth mount |
| `secretStore.auth.audience` | `bronzeward-openbao` | Audience of the pod's token, checked by each role |
| `secretStore.tlsSecret` | required when `in-cluster` | OpenBao's certificate: `tls.crt`, `tls.key`, `ca.crt` |
| `secretStore.seal.type` | `shamir` | `in-cluster` only, at creation: how OpenBao unlocks (§6) |
| `secretStore.seal.keySecret` | required for `static` | Secret with key `unseal.key`, 32 bytes |
| `secretStore.seal.settings` | required for `transit` | `transit`, KMS, `pkcs11`: attributes of OpenBao's `seal` block, from a list per seal. None may be a secret |
| `secretStore.seal.credentialsSecret` | required for `transit`; as your KMS needs | The variables the seal reads, taken into the OpenBao pod's environment |
| `secretStore.seal.caSecret` | none | `transit`: Secret whose `ca.crt` checks the other OpenBao |
| `secretStore.storage.size`, `class` | `10Gi`, cluster default | `in-cluster` only, at creation |
| `secretStore.setup` | `manual` | `manual` or `job`; `job` only with `in-cluster`, refused otherwise (§6) |
| `secretStore.rootTokenSecret` | required for `job` | Secret with key `token`, read by the setup Job only |
| `secretStore.namespace` | `bronzeward` | `provider.namespace`; `""` is the root namespace |
| `secretStore.plainHTTPHosts` | none | `provider.plainHTTPHosts`, for an external OpenBao over `http`. The pod's token then crosses the network in clear |
| `secretStore.keys.baseline`, `staging`, `digest`, `artifact` | `bw-baseline`, `bw-staging`, `bw-digest`, `bw-artifact` | The four Transit key names; the policies follow them. Choose before first use |
| `secretStore.signer`, `presence` | `true` | Use the signer and presence identities |
| `secretStore.report` | `false` | Use the orphan report's identity |
| `oidc.issuer`, `audience` | required | `auth.oidc`; `https` only |
| `oidc.cliClientId`, `webClientId` | required | The console's client file |
| `oidc.scopes` | none | Client file; Zitadel needs its project audience scope |
| `oidc.groupsClaim`, `displayClaim`, `maxTokenLifetime` | server defaults | `auth.oidc` |
| `oidc.providerOrigins` | the issuer's origin | Origins the console may call. Add the token and revocation endpoints' origins if the discovery document puts them elsewhere |
| `web.ingestWaitSeconds` | not set | The client file's optional member |
| `roles` | required | `auth.roles`, as in `examples/bronzeward.yaml` |
| `deniedSubjects` | none | `auth.deniedSubjects` |
| `execution` | `maxTransportDeadline: 5m` | The `execution` block |
| `talos.maxCertLifetime`, `handouts.maxLifetime` | server defaults | As named |
| `ingestion.heartbeat`, `lease`, `absoluteExpiry`, `sweep` | `5s`, `15s`, `10m`, `15s` | The `ingestion` block; `instance` is `bronzeward` |
| `exposure.type` | `none` | `none`, `httproute`, `ingress` |
| `exposure.gateway.name`, `namespace`, `sectionName` | required for `httproute` | The route's parent: the HTTPS listener, so the route cannot attach to a plain one |
| `exposure.ingressClassName`, `tlsSecret` | cluster default; required for `ingress` | The Ingress and its public certificate |
| `exposure.annotations` | none | For the Ingress: your controller's settings for HTTPS to the pod |
| `caBundleSecret` | none | Private CA certificates, key `ca.crt` |
| `stopped` | `false` | `true` runs no pod, for a restore or a release that needs a stop |
| `recoveryStart` | `false` | `true` adds `serve -recovery-start` |
| `images.server`, `images.web` | from the artifact | A registry mirror |
| `images.openbao`, `images.postgres` | from the artifact | A mirror or a version, used when the object is first created |
| `resources.server`, `resources.web` | none | CPU and memory; no sizing was measured |

### 5.3 Secrets and ConfigMap you create

| Object | Keys |
|---|---|
| `internalTLSSecret` | `tls.crt`, `tls.key` |
| `internalTLSCAConfigMap` (a ConfigMap, for `httproute`) | `ca.crt` |
| `database.passwordSecret` | `password` |
| `secretStore.tlsSecret` (in-cluster OpenBao) | `tls.crt`, `tls.key`, `ca.crt` |
| `secretStore.seal.keySecret` (in-cluster OpenBao, `static`) | `unseal.key` |
| `secretStore.seal.credentialsSecret` (`transit`, KMS, `pkcs11`) | the variable names, `VAULT_TRANSIT_SEAL_TOKEN` for `transit` |
| `secretStore.seal.caSecret` (optional) | `ca.crt` |
| `secretStore.rootTokenSecret` (setup Job only, temporary) | `token` |
| `caBundleSecret` (optional) | `ca.crt` |

A cert-manager `Certificate` writes `internalTLSSecret`. The ConfigMap holds the authority's
public certificate; you or trust-manager keep it current. It is a ConfigMap because BackendTLSPolicy guarantees
only that kind.

There is no OpenBao token Secret. No parameter carries a secret value: parameters are public, because they are
copied into object status and ConfigMaps. How the Secrets reach the cluster is yours.

**Private CAs.** The `prepare` init container joins the image's system certificates with every private CA that
applies: `caBundleSecret`, the in-cluster database's `bronzeward-db-ca`
([CloudNativePG TLS](https://cloudnative-pg.io/documentation/current/ssl_connections/)) and the in-cluster
OpenBao's `ca.crt`. Each of these volumes projects **only `ca.crt`**: the database CA Secret and the OpenBao
certificate Secret also hold private keys, which never reach the pod. `migrate` and `server` get the joined file
as `SSL_CERT_FILE`, which replaces the system's default file
([Go crypto/x509](https://pkg.go.dev/crypto/x509#SystemCertPool)), and as `PGSSLROOTCERT`. The web container
mounts `tls.crt` and `tls.key` of `internalTLSSecret`.

**What `database.sslMode` means here.** `PGSSLROOTCERT` is always set, and with a root certificate the driver
reads `require` as `verify-ca`: it checks the certificate authority too (pgx v5.11.0,
`pgconn/config.go:945-952`). A database behind a private authority therefore needs `caBundleSecret` with
`require` as well as with `verify-ca` and `verify-full`.

### 5.4 How the template works

An extract, to show the shape. It is illustrative and was not run.

```yaml
apiVersion: fluxcd.controlplane.io/v1
kind: ResourceSet
metadata: {name: bronzeward}
spec:
  serviceAccountName: bronzeward-reconciler
  inputsFrom:
    - {kind: ResourceSetInputProvider, name: bronzeward}
  wait: true                              # the steps are health-checked
  steps:
    - name: apply                         # everything; healthy before anything old is deleted
      timeout: 10m
      resourcesTemplate: |
        <<- $release := "v0.1.0-alpha.1" >>   # written by the release build
        <<- $db := inputs.database >>
        <<- $type := get $db "type" | default "postgresql" >>
        <<- if eq $type "sqlite" >>
        <<- fail "database.type sqlite: deferred until dispatch safety is evidenced (design 7.7)" >>
        <<- end >>
        ... the other refusals and checks, then $config and $client ...
        ---
        apiVersion: source.toolkit.fluxcd.io/v1
        kind: OCIRepository
        metadata: {name: bronzeward-<< $release >>, namespace: << inputs.provider.namespace >>}
        spec: {interval: 10m, url: << $url >>, ref: {tag: << $release >>}}   # plus verify unless source.verify is false
        ---
        apiVersion: v1
        kind: ConfigMap
        metadata: {name: bronzeward-config-<< $release >>, namespace: << inputs.provider.namespace >>}
        data:
          bronzeward.yaml: |
            << $config | nindent 12 >>
          bronzeward-client.json: |
            << $client | nindent 12 >>
        ---
        apiVersion: kustomize.toolkit.fluxcd.io/v1
        kind: Kustomization
        metadata: {name: bronzeward-app, namespace: << inputs.provider.namespace >>}
        spec:
          interval: 10m
          retryInterval: 2m             # on every generated Kustomization
          timeout: 9m
          sourceRef: {kind: OCIRepository, name: bronzeward-<< $release >>}
          serviceAccountName: bronzeward-reconciler
          dependsOn: [{name: bronzeward-database}]     # included database, and not stopped
          path: ./base
          prune: true
          wait: true                      # ready only when the rollout is complete
          targetNamespace: << inputs.provider.namespace >>
          patches:
            - target: {kind: Deployment, name: bronzeward}
              patch: |
                ...replicas, Secret names, arguments, environment, the volume
                bronzeward-config-<< $release >>, and the annotation
                bronzeward/config-checksum: << print $config $client $origins | sha256sum >>
    - name: settle                        # last: the marker ConfigMap bronzeward-release, nothing else
      resourcesTemplate: ...
```

**One configuration file per release.** The program refuses settings it does not know
(`internal/config/config.go:307,317`), so old and new pods must not share a file: an old pod that restarts during
an update would not start. The pods of release `X` mount `bronzeward-config-X`.

**The previous file stays until the update is complete.** It is no longer rendered, so the ResourceSet deletes
it. The operator health-checks its last step only **after** it has deleted what is stale
([resourceset_controller.go, v0.65.0](https://github.com/controlplaneio-fluxcd/flux-operator/blob/v0.65.0/internal/controller/resourceset_controller.go)),
so the template has two steps: `apply` holds everything and is checked before anything is deleted, and `settle`
holds only the marker ConfigMap. With `wait: true` on the ResourceSet and on `bronzeward-app`, healthy means the
Deployment has rolled out; an old pod may still be terminating. If the update fails, the old file stays. The
price: while a health check of `apply` fails, such as the application's or an included database's, the
ResourceSet deletes nothing, so an object you switched off stays until it recovers. A route changed from one type to another is not held back: `bronzeward-route` prunes
the old one itself. This is read from the source, not tested here (follow-up 5).

**What waits for a person.** The `vault` and `setup` Kustomizations have no `wait: true`. On a first install with an included OpenBao the ResourceSet stays not ready until you set OpenBao
up; everything is already applied, and it recovers by itself (§7, "While OpenBao is not set up").

**Refusal.** `fail` stops the build. The ResourceSet reports not ready with the message and applies nothing,
because every other object, the new source included, comes from it.

**Checks on your values.** Inputs have no schema, so the template does the checking, and a test covers each:

- An unknown key at any level fails (the built-in `id` and `provider` are skipped).
- A value whose empty or `false` form means something (`namespace: ""`, `signer: false`) is read with `hasKey`,
  not with a default.
- An issuer, audience or client ID that is not a string is refused.
- Host names and ports are checked; a database name or user outside letters, digits, `_`, `-` and `.` is
  refused; a URL holding a user or password is refused; an `http` issuer is refused; a missing
  `internalTLSSecret` is refused.
- A parameter of a choice not made is refused, so that nothing set is silently ignored;
  `secretStore.rootTokenSecret` may stay with `setup: manual` once the Job is done.

**Configuration changes** within a release update that release's file and change the checksum, and web
environment changes are in the patch, so the pods are replaced one at a time. **A changed Secret restarts nothing.** After changing the database
password or a CA: `kubectl -n bronzeward rollout restart deployment/bronzeward`. The install test checks that
Flux leaves that restart in place. A renewed pod certificate needs nothing: the web container reloads it.

**Versions designed against** (documentation read 23 December 2026): Flux Operator v0.65.0
(`fluxcd.controlplane.io/v1`, [ResourceSet](https://fluxoperator.dev/docs/crd/resourceset/)),
`source.toolkit.fluxcd.io/v1`, `kustomize.toolkit.fluxcd.io/v1`, `gateway.networking.k8s.io/v1` with
BackendTLSPolicy in the standard channel of Gateway API 1.4.0, `postgresql.cnpg.io/v1`, the CloudNativePG
[Barman Cloud plugin](https://github.com/cloudnative-pg/plugin-barman-cloud) and OpenBao 2.6.1.

## 6. Choosing the database and the secret store

The database and the secret store are chosen separately, so any of the four combinations works.

**Common to both in-cluster options: created once, then yours.** Each has its own Kustomization with
`prune: false`, and its objects carry `kustomize.toolkit.fluxcd.io/ssa: IfNotPresent`
([Flux](https://fluxcd.io/flux/components/kustomize/kustomizations/)). Flux creates them and never changes them:
a Bronzeward upgrade or rollback does not restart, upgrade or downgrade your database or OpenBao. You upgrade
them yourself; release notes name the versions tested. Removing Bronzeward leaves them and their data. Deleting
the namespace still deletes them. Switching between `external` and `in-cluster` moves no data.

**PostgreSQL, external (default).** You give host, names and a password Secret. Evidence is on 17.11 only. Its
backup is yours.

**PostgreSQL, in-cluster.** Requires the CloudNativePG operator. One `Cluster` `bronzeward-db`, a PostgreSQL 17
image, and `bootstrap.initdb` naming database and owner `bronzeward`. The server connects to
`bronzeward-db-rw.<namespace>.svc` with the password of `bronzeward-db-app`. With one instance,
`enablePDB: false`: a node drain stops the database for that time, where the default would block the drain.
Its Kustomization is ready only when the Cluster's `Ready` condition is `True` (`healthCheckExprs`): Flux counts a
Cluster with no status yet as ready, and the app would start before the database.

**Its backup.** None unless you name one. With `database.backup.objectStore` and `schedule` the Cluster archives
to that store through the Barman Cloud plugin and a `ScheduledBackup` takes base backups. That covers the
database only. A restore also needs an OpenBao backup taken no earlier (`upgrade.md`), which nothing here
takes.

**SQLite, MySQL, MariaDB.** The values exist and are refused with the reason in §1.

**OpenBao, external (default).** You set up the namespace, the `secret/` (KV v2) and `transit/` mounts, the four
keys, the policies, the Kubernetes auth method and its roles; the ConfigMap `bronzeward-openbao-setup` holds the
policies and the script that does it. OpenBao must be able to ask this cluster's API whether a pod token is
good: inside the cluster with its own ServiceAccount, outside it with a reviewer token and the API's address
and CA ([OpenBao Kubernetes auth](https://openbao.org/docs/auth/kubernetes/)). An audit device is yours, and so
is how it unseals: if by hand, Bronzeward cannot compile or apply after its restarts until that is done.

**OpenBao, in-cluster.**

| Part | Content |
|---|---|
| StatefulSet `bronzeward-openbao` | One pod, the image pinned in `fixtures/versions.env` (2.6.6), a persistent volume; `BAO_ADDR=https://127.0.0.1:8200` and `BAO_CACERT` set; readiness is `bao status`, so the pod is not ready while uninitialised or sealed. An `emptyDir` at `/tmp`, where a snapshot restore writes first: the rest of the root filesystem is read-only |
| Storage | Integrated Raft, one node, with a fixed node ID and `cluster_addr` on loopback |
| Listener | TLS only, with your certificate; it must name `bronzeward-openbao.<namespace>.svc` and `127.0.0.1`. The cluster port listens on loopback only. After a renewal, restart it or send it `SIGHUP` |
| Unseal | By hand, unless `seal.type` says otherwise (below) |
| Audit | A file device writing to standard output, declared in the configuration file, which is how 2.6.x adds one ([audit stanza](https://openbao.org/docs/configuration/audit/)). If it cannot write, OpenBao stops answering. No parameter: the object is yours after creation |
| ServiceAccount `bronzeward-openbao` | Checks pod tokens; the binding is the one you applied (§5.1) |
| Service | `bronzeward-openbao:8200`, inside the cluster only |

The configuration file, not run:

```hcl
storage "raft" {
  path    = "/openbao/data"
  node_id = "bronzeward-openbao-0"
}
listener "tcp" {
  address         = "0.0.0.0:8200"
  cluster_address = "127.0.0.1:8201"
  tls_cert_file   = "/tls/tls.crt"
  tls_key_file    = "/tls/tls.key"
}
api_addr     = "https://bronzeward-openbao.bronzeward.svc:8200"
cluster_addr = "https://127.0.0.1:8201"
audit "file" "stdout" {
  options {
    file_path = "/dev/stdout"
  }
}
```

With `seal.type: static`, OpenBao also reads a second file, `seal.hcl`, and the key mounted beside it:

```hcl
seal "static" {
  current_key_id = "1"
  current_key    = "file:///seal/unseal.key"
}
```

The ResourceSet writes your namespace into `api_addr`. The tests run OpenBao over plain HTTP in its root
namespace (`fixtures/README.md:323,665`). A [rehearsal](../design/research/20261224-kube-shape-rehearsal.md) ran
an external OpenBao with TLS and a `bronzeward` namespace.

**It starts empty** (§7). Initialising it is always by hand, once.

### Unsealing after a restart (D8)

OpenBao starts locked after every restart: node reboot, crash, or your upgrade. All four ways of unlocking are
values of `secretStore.seal.type`; the last column says which are built. **The default is by hand.**

| Value | Where the key is, and who can read it | After a restart | Built |
|---|---|---|---|
| `shamir` (**default**, "D") | With you. Nobody in the cluster can read it | Waits for you | First release |
| `static` (second choice, "A") | In a Secret you create. Read by whoever reads Secrets or creates pods in the namespace, by cluster administrators, and from etcd or a cluster backup that holds Secrets. The key plus a copy of OpenBao's data opens everything | Unattended | First release |
| `transit` ("B") | In another OpenBao; this one holds a token in a Secret; revocable, and audited where that server has an audit device | Unattended while the other is unsealed | After the first release |
| `awskms`, `azurekeyvault`, `gcpckms`, `alicloudkms`, `ocikms`, `ovhcloud`, `tcloudpublic`, `kmip`, `pkcs11` ("C") | In a cloud service or hardware module; a credential inside the cluster | Unattended | Later |

**By hand** means: until you run `bao operator unseal`, Bronzeward can neither compile nor apply. Managed
clusters keep running.

**With `static`,** keep a copy of the key outside the cluster, apart from every backup. Losing the key loses the
data, backups included. Exclude its Secret from any cluster backup that also copies the volume. OpenBao's own
page recommends this seal only where a trusted outside source supplies the key
([static seal](https://openbao.org/docs/configuration/seal/static/)).

**`transit`, KMS and `pkcs11`: a list per seal.** `seal.settings` becomes the `seal "<type>"` block and named
keys of `seal.credentialsSecret` become environment variables. The template takes only the attributes on the
seal's list, each a string matching a pattern, and refuses the rest: a credential, a setting that weakens the
connection, or a migration setting never reaches the configuration. The change that builds a seal writes its
list, names its variables and tests what it claims.

**`transit`.** `settings` takes `address` (`https` only, no path), `key_name`, `mount_path`, and optionally
`namespace` and `tls_server_name`. `token` and `tls_client_key` are refused as credentials; client certificates,
`tls_skip_verify`, `disable_renewal`, `disabled`, `purpose` and `key_id_prefix` are not taken. The template
writes `tls_ca_cert` itself: `/seal/ca.crt` with `seal.caSecret`, else the image's system certificates, because
without it OpenBao would check the other server with `BAO_CACERT`, this pod's own authority. The pod gets one
variable, `VAULT_TRANSIT_SEAL_TOKEN`, from the key of that name. Not `VAULT_TOKEN`: every `bao` command run in
the pod reads that one too.

```hcl
seal "transit" {
  address     = "https://openbao.example.com:8200"
  key_name    = "bronzeward-unseal"
  mount_path  = "transit"
  tls_ca_cert = "/etc/ssl/certs/ca-certificates.crt"
}
```

On the other OpenBao the token is orphan and periodic, with a policy that allows `update` on
`<mount>/encrypt/<key>`, `<mount>/decrypt/<key>` and `auth/token/renew-self`. OpenBao renews it while it runs
and logs no failed renewal; a token that runs out, because this OpenBao was stopped or cut off for longer than
it had left, is replaced by hand, with no data lost. Losing the other OpenBao's data or the key loses this
one's data, backups included.

| Seal | What you need |
|---|---|
| `transit` ([page](https://openbao.org/docs/configuration/seal/transit/)) | The settings and token above; `seal.caSecret` for a private CA; the other OpenBao reachable and unsealed at every restart, and not itself depending on this one |
| Cloud KMS, `kmip` ([pages](https://openbao.org/docs/configuration/seal/)) | The key in that service, its credentials in the credentials Secret, and network access to it |
| `pkcs11` ([page](https://openbao.org/docs/configuration/seal/pkcs11/)) | A key already made in the module; the vendor library in the pod; the PIN in the credentials Secret; an OpenBao build with HSM support or the plugin (`images.openbao`) |

**OpenBao 2.7.0 moves many of these seals out of the program into plugins,** `pkcs11` among them
([seal page](https://openbao.org/docs/configuration/seal/)). The pinned 2.6 release has them built in. An upgrade to
2.7.0 then needs a `plugin` block and the plugin file.

**The type is chosen once.** The OpenBao objects are created once, so changing the parameter later changes
nothing. Moving to another seal is OpenBao's seal migration, done by hand with OpenBao stopped for a time
([seal migration](https://openbao.org/docs/concepts/seal/#seal-migration)).

**Only `shamir` matches the PoC design.** It says manual unseal (§7.8 item 4) and that auto-unseal is
unmeasured and unsupported for the PoC (§7.7). The change that builds another seal records its evidence in the
design, with a test of restart and of restore. For `static`:
[static seal restart and restore](../design/research/20261223-openbao-static-seal.md). For `transit`:
[transit seal restart and restore](../design/research/20261226-openbao-transit-seal.md).

**If Bronzeward manages the cluster it runs on,** a reboot of the node with OpenBao stops applies while the node
is down. With an automatic seal it continues by itself afterwards; by hand it waits for you.

### How Bronzeward signs in (D6)

**No token is stored.** The pod gets a ServiceAccount token for OpenBao's audience, valid 600 s; the kubelet
renews it at 80% of that time
([Kubernetes](https://kubernetes.io/docs/tasks/configure-pod-container/configure-service-account/#serviceaccount-token-volume-projection)).
For each identity Bronzeward sends that token to OpenBao's Kubernetes auth method with the identity's role, and
gets an OpenBao token. When OpenBao refuses a call, it reads the pod token again, signs in again and repeats
the call once; a second refusal is reported as denied.

**Before the first sign-in the pod is not ready.** Bronzeward starts even when OpenBao is uninitialised, sealed
or unreachable. It stays not ready until every configured identity has signed in once, and retries without
exiting. After that first sign-in, a sealed or unreachable OpenBao does not change readiness: compile and apply
fail, the rest keeps working. Liveness never depends on OpenBao. A pod that **restarts** while OpenBao is sealed
waits for the unseal like a first start, so after a reboot of its node the console is back only when OpenBao is
unsealed.

**This is ginsys/bronzeward#1596.** Its specification also settles the configuration keys, how often sign-in is
retried, what you see when it fails, what happens to an apply in flight, and what installations outside
Kubernetes keep.

**One role per identity,** each bound to ServiceAccount `bronzeward` in this namespace and the audience, with that
identity's policy only, no default policy, and a token lifetime of one hour:

| Identity | Role and policy | Created |
|---|---|---|
| Ingestion, compiler, metadata, executor | `bw-ingestion`, `bw-compiler`, `bw-metadata`, `bw-executor` | Always |
| Signer, presence | `bw-signer`, `bw-presence` | Unless set to `false` |
| Orphan report | `bw-orphan-report` | Only with `report: true` |

**What this separates, and what it does not.** Each identity keeps its own token, policy and audit trail. Inside
the cluster they are one: whoever can run a pod as ServiceAccount `bronzeward` in this namespace can sign in as
any of them.

### Filling OpenBao (D5)

The ResourceSet renders the policies, with your key names, and one script, `setup.sh`, into the ConfigMap
`bronzeward-openbao-setup`, mounted in the OpenBao pod. The script creates the namespace, mounts, keys, auth
method and roles that are missing, rewrites the policies and roles, and removes those of an identity that is
switched off. It refuses an existing key that Bronzeward cannot use. Both routes run it. For the included
OpenBao it also points the auth method at `https://kubernetes.default.svc`, with no stored reviewer token. The
policies are the seven of the table above; the fixture's own `bw-metadata-only.hcl` is left out.

For an OpenBao of your own you run it by hand with your own login:
`deploy/kubernetes/options/openbao-setup/operator-rights.hcl` holds the rights it needs, no root token is
asked for and nothing is revoked. `--dry-run` reads and says what a run would create, rewrite or remove, and
writes nothing; it does not check that you hold the rights to write. By either route, a read that is
refused or gets no answer stops the script: it is never taken for something that is not there.

**A key name is chosen once.** Changing it later is a key rotation, not a parameter edit: data written under the
old key needs its grant kept (`fixtures/README.md:61` shows a rotation), and the script does not do that.

- **`manual` (default).** You run it (§7). No root token is ever stored in the cluster.
- **`job`.** Only for an OpenBao the deployment includes. A Job runs it for you. The price: your root token sits
  in a Kubernetes Secret until you delete it, usable by anyone who can read Secrets or create pods in the
  namespace.

| Setup Job | Rule |
|---|---|
| Input | The root token Secret you create, mounted as a file and passed as `BAO_TOKEN`; no `bao login`, so no token file is written |
| Image | The pinned OpenBao image. No other tool is needed |
| Kubernetes rights | None |
| Last step | It revokes the root token and checks that it is now refused. Only then does the Job succeed |
| OpenBao not yet initialised or unsealed | The Job waits, with no deadline, and does not fail: a failed Job would not run again by itself. Until the root token Secret exists, its pod does not start |
| Stopped half way | Delete the Job; Flux creates it again; the script repeats safely |
| Root token refused at the start | The Job fails and says so: setup already finished (set `setup: manual`), or the token is wrong |
| Later releases | Created once (`IfNotPresent`), so a new image digest does not collide with it |

**Setup is complete when the Job has succeeded, not when Bronzeward starts:** the pod can sign in as soon as the
roles exist. If the Job did not succeed, or you removed it, revoke the root token by hand (export it in the
OpenBao pod, then `bao token revoke -self`) before deleting the Secret. Deleting the Secret revokes nothing, and
a root token does not expire.

## 7. Operating it

The commands below show the steps and were not run as written. A script did the first install's set-up of an
included OpenBao, both ways, on a throwaway cluster
([record](../design/research/20261224-slow-openbao-initialisation.md)).

### First install

Set up the identity provider clients, your external services if any, and the Secrets and ConfigMap, then apply
your three objects. The init containers create the schema.

**With an included OpenBao** there is one more stop: Bronzeward cannot sign in until OpenBao is set up, and is
not ready until then (§6).

With `setup: manual` (and unsealing by hand, the default):

```sh
kubectl -n bronzeward exec -it bronzeward-openbao-0 -- sh
```

Inside the pod:

```sh
bao operator init -key-shares=1 -key-threshold=1   # store the unseal key and root token elsewhere
bao operator unseal                                # asks for the unseal key; again after every restart
```

Then, still in the pod:

```sh
read -r -s BAO_TOKEN && export BAO_TOKEN           # paste the root token; it is written nowhere
```

Then:

```sh
sh /setup/setup.sh && bao token revoke -self && unset BAO_TOKEN   # kept if the script fails
```

One key share is what the design's evidence covers (§7.8 item 4).

**With `seal.type: static`,** create the key before you apply your three objects:

```sh
( umask 077; openssl rand -out unseal.key 32 )
kubectl -n bronzeward create secret generic bronzeward-openbao-seal --from-file=unseal.key
# keep a copy of unseal.key outside the cluster, then delete the file
```

Then initialise with `bao operator init -recovery-shares=1 -recovery-threshold=1` and leave out
`bao operator unseal`. The recovery key cannot unseal.

With `setup: job`:

1. Initialise and unseal as above; do not paste the root token into the pod.
2. Create the Secret. If you are still in the pod, leave it first (`exit`): the commands from here run on your
   computer. This reads the token without showing it and stores no newline:

   ```sh
   read -r -s T && printf %s "$T" |
     kubectl -n bronzeward create secret generic bronzeward-openbao-root --from-file=token=/dev/stdin; unset T
   ```

3. Wait for success:
   `kubectl -n bronzeward wait --for=condition=complete job/bronzeward-openbao-setup --timeout=10m`
4. Delete `bronzeward-openbao-root` and set `setup: manual`, which removes the Job.

#### While OpenBao is not set up

Initialising by hand can take longer than Flux's timeouts. Nothing has to be applied again. Measured on a
throwaway cluster with an included database and OpenBao
([record](../design/research/20261224-slow-openbao-initialisation.md)), after more than 10 minutes:

| Object | Reports while waiting |
|---|---|
| Bronzeward pods | Running, not ready (`server`); no restarts while waiting |
| Deployment `bronzeward` | `Available` false; `ProgressDeadlineExceeded` |
| Kustomization `bronzeward-app` | Not ready, `HealthCheckFailed`: after its 9-minute health check, then renewed every 2 minutes with `failed early due to stalled resources` |
| Kustomization `bronzeward-route` | Not ready, `DependencyNotReady`: waits for `bronzeward-app` |
| ResourceSet `bronzeward` | `Ready` unknown, `Reconciliation in progress`. `ReconciliationFailed` only for a few seconds when a 10-minute attempt ends; the next starts at once |
| Kustomizations `bronzeward-install`, `bronzeward-vault`, `bronzeward-database`, `bronzeward-setup` | Ready: they do not wait for OpenBao |
| Pod `bronzeward-openbao-0` | Running, not ready |
| With `setup: job`: the Job and its pod | Job active; pod `ContainerCreating` with `FailedMount`, secret `bronzeward-openbao-root` not found, until you create it |

After you initialise, unseal and set up OpenBao, Bronzeward signs in on its next try and becomes ready, then the
Deployment, `bronzeward-app`, the route and the ResourceSet follow. The ResourceSet was ready 116 seconds after
the set-up by hand and 102 seconds after the root token Secret for the Job (one run each). After a hold of
hours it could take longer: by the source, the ResourceSet's pause after a failed attempt doubles up to 15
minutes. Not measured.

Then grant the first `admin` if no group maps to it:

```sh
kubectl -n bronzeward exec deploy/bronzeward -c server -- \
  /bronzeward grant-admin -config /etc/bronzeward/bronzeward.yaml -subject <subject> \
  -reason "first admin" -operator <your subject>
```

`token issue` and `orphans` run the same way.

### The install on `kube`

Step 3 starts small: `replicas: 1`, and your existing PostgreSQL and OpenBao where they are available
(`provisioning: external`). That is the starting choice there, not a limit of the design.

### Upgrade, without a stop

1. Back up PostgreSQL, then OpenBao (`upgrade.md`).
2. Change the OCIRepository tag, and any parameter the release notes name.

The ResourceSet checks your parameters first. Then a new pod starts, takes the database lock and migrates;
others wait. It becomes ready and takes traffic, then an old pod stops, until all are new. If the new pod
cannot start, migrate or sign in to OpenBao (while it is sealed, for instance), the old pods keep serving. An upgrade goes one release at a time; skipping one needs a
stop. Each release has its own configuration file (§5.4), so an old pod that restarts during the update still
starts, even when the new release added a setting. The old file is deleted once the update is complete.
ginsys/bronzeward#1598 also stops an old program from using a database that moved too far: a minimum version,
checked on every connection.

### A confirmed stop

A restore, a skipped release and a release that needs a new database need the service stopped, and setting the
parameter is not proof. Set `stopped: true`, then:

```sh
kubectl -n bronzeward get deployment bronzeward -o jsonpath='{.spec.replicas}'      # 0
kubectl -n bronzeward wait --for=delete pod -l app.kubernetes.io/name=bronzeward --timeout=5m
kubectl -n bronzeward get pods -l app.kubernetes.io/name=bronzeward                 # none
date -u +%Y-%m-%dT%H:%M:%SZ                                                          # record it
```

A pod on a node that stops answering is not stopped. Force-deleting its record proves nothing; the stop is not
established until the process is (`docs/operator/recovery.md`).

**Never change the tag and `stopped` in one change:** the old template may read it first and start the old
release. Change the tag while stopped, wait until `kubectl -n bronzeward get resourceset bronzeward` is ready
and `kubectl -n bronzeward get kustomization bronzeward-app -o jsonpath='{.spec.sourceRef.name}'` shows the new
version, then set `stopped: false`. With an unhealthy included database the ResourceSet does not become
ready; the Kustomization's source is then the check.

### A release that needs a new database

A build made before the first published release can change the schema in place; its `migrate` then refuses the old
database, and nothing converts it (`upgrade.md`, "Upgrade the server"). No published release, pre-release or not,
does this ([persistence and API §11](persistence-api.md#11-migrations) rule 6). The release notes must say so. **The contents are lost to the new release:** clusters
are onboarded again.

1. Stop, confirm and back up.
2. Keep the old database. External: give the new release a new, empty database (`database.name`). In-cluster,
   through `kubectl exec` into the database pod with `psql`:
   `ALTER DATABASE bronzeward RENAME TO bronzeward_old;` then
   `CREATE DATABASE bronzeward OWNER bronzeward;`
3. Change the tag, wait as above, start, and grant the first `admin` again.
4. Keep the old database and its backups until you decide to retire them.

### Rollback and recovery after a restore

To go back one release, set the previous tag and remove parameters only the newer release knows. The previous
release's `migrate` changes nothing on the newer schema ([persistence and API §11](persistence-api.md#11-migrations)
rule 9), so no restore is needed; this ran once on a throwaway cluster, from a locally built release
([record](../design/research/20261224-kube-shape-rehearsal.md#several-pods-an-update-and-a-rollback)). Going back
further means restoring backups. Every restore ends in the full recovery procedure of `docs/operator/recovery.md`:

1. Stop and confirm; record the time. Restore matched backups (the same unseal or seal key opens the OpenBao
   backup; by hand, unseal it). Add revoked subjects to `deniedSubjects`, but not the admin who will do the
   recovery. For a rollback, set the older tag, remove parameters only the newer release knows, and wait until
   it is rendered.
2. Set `recoveryStart: true` and `stopped: false`: exactly one pod starts.
3. An admin records the recovery entry. Record the erased revocations again and rotate automation tokens
   (`token rotate`).
4. The server releases each machine that passes its checks, and ends recovery mode once all are released.
5. Set `recoveryStart: false`. The pods restart normally, also where recovery mode has already ended.
6. A machine that stays closed is accounted, marked and released by hand
   ([recovery](../operator/recovery.md#6-by-hand-a-machine-that-stays-closed)). Where there is no machine, or
   the person who entered was revoked or denied, [exit by hand](../operator/recovery.md#7-exit-by-hand).

Where an included database and OpenBao both lost their volumes,
[restoring both included parts](../operator/deployment/kubernetes-database-and-openbao.md#restoring-both-included-parts)
gives every step for an installation made with Flux.

### Removing

Deleting your three objects removes the application, the route and the setup Job. An included database and
OpenBao and their data stay. Your Secrets, ConfigMap and the prerequisite bindings stay; delete them by hand.

**OpenBao must still start after removal.** Everything it needs stays:

| What OpenBao needs | Belongs to | On removal |
|---|---|---|
| StatefulSet, Service, ServiceAccount, configuration ConfigMap `bronzeward-openbao-config` | Kustomization `vault` (`prune: false`) | Stays |
| ConfigMap `bronzeward-openbao-setup` (script and policies), mounted in its pod | The ResourceSet, which would delete it | **Stays**: it carries `fluxcd.controlplane.io/prune: disabled` ([ResourceSet](https://fluxoperator.dev/docs/crd/resourceset/)), and the mount is `optional: true` |
| Volume claim | The StatefulSet | Stays |
| TLS Secret, seal key or seal credentials Secret, token-review binding | You | Stay |

The test removes the installation and then restarts OpenBao and the database. By hand, OpenBao then waits for
`bao operator unseal`, as after any restart. It ran once on a throwaway cluster, and the unsealed OpenBao held
the same marker secret, secret versions and key versions
([record](../design/research/20261224-kube-shape-rehearsal.md#the-included-openbao-after-removal)).

| Kustomization | `prune` |
|---|---|
| install, app, setup, route | `true` |
| database, vault | `false` |

### Network

**The hop from the gateway to the pod is encrypted, and that is required.** Bearer tokens, a cluster's first key
(its CA private key) and handed-out talosconfig and kubeconfig files cross it. TLS ends at your gateway for the
public side and again in the web container; the server itself listens only inside the pod.

| `exposure.type` | How the hop is encrypted |
|---|---|
| `httproute` | A `BackendTLSPolicy` on the Service: the gateway connects with TLS and checks the certificate against `internalTLSCAConfigMap` for `bronzeward.<namespace>.svc`. **Check that the policy is accepted before first use:** a gateway that ignores it sends requests in clear to the TLS port; they fail, but their content has crossed the network |
| `ingress` | Your controller's HTTPS-to-backend and certificate-check settings, in `exposure.annotations`. Some controllers do not check by default |
| `none` | The Service serves HTTPS on 443; you connect to it, or put your own proxy in front that connects with TLS. The console and CLI need a certificate they trust for the name they use |

The pod connects out to PostgreSQL, OpenBao, the identity provider and every managed Talos node's API; an
included OpenBao also to the Kubernetes API. That reachability, and any NetworkPolicy, is yours. Two parameters
can turn encryption off on those connections: `secretStore.plainHTTPHosts` and `database.sslMode: disable`.
Neither is a default.

The route must add no cookie, CORS header or authentication of its own (`hosting.md:106`), and set no total
request timeout, which would cut the event stream. After installing, check that the route is accepted and that
plain `http://` on the host name serves nothing.

## 8. What stays yours, and what is not claimed

You run, secure and back up PostgreSQL and OpenBao; keep the seal or unseal key apart from the backups; and take
the OpenBao backup no earlier than the database backup (design §7.7, "Operator responsibilities").

**Included does not mean managed.** An included database or OpenBao is created once and not changed after that.
You back it up and upgrade it.

**No production readiness is claimed.** Bronzeward is a proof of concept with pre-releases only. Several
instances are tested on one database in CI, and two pods on a throwaway cluster, not on a real one:
ginsys/bronzeward#1597 and ginsys/bronzeward#1598 bring tests, not a production claim. Failover and pooling of the database and OpenBao are unsupported, and unmeasured but for the one OpenBao failover of §1.

## 9. Alternatives considered

| Alternative | Why not |
|---|---|
| Helm chart | Puts templating inside the manifests; the request is plain manifests with parameters in a ResourceSet |
| One artifact per option | Multiplies releases and tests; four combinations already exist |
| A setup Job that also initialises OpenBao | It would hold the root token and the recovery key in the cluster |
| Kustomize overlays without a ResourceSet | No parameters; you would edit manifests |
| ResourceSet renders every manifest | The artifact would no longer hold plain manifests |
| Kustomize components in one Kustomization | Flux marks components alpha; a Kustomization per option also lets the database keep `prune: false` |
| Generated Kustomizations use your OCIRepository | They would apply a new release before its template had accepted your parameters |
| A `version` parameter for the second source | Two places for the version. The tag written by the release build has one |
| Included database and OpenBao follow every release | An upgrade would restart OpenBao, and a rollback would downgrade both on newer data |
| One configuration file shared by all releases | An old pod restarting during an update refuses the new release's settings |
| The per-release file inside a generated Kustomization | Flux removes old objects before it checks health ([kustomize-controller](https://github.com/fluxcd/kustomize-controller/blob/main/internal/controller/kustomization_controller.go): apply, prune, health check) |
| Keeping every old file with `prune: disabled` | They pile up; the two steps of §5.4 remove them at the right moment |
| The static seal as default | The owner chose manual as the default (D8) |
| First release with `Recreate`, rolling later | The owner requires uninterrupted upgrades in the first implementation |
| Readiness that follows OpenBao's state | One sealed OpenBao would take every pod, and the console, out of the Service |
| Start without waiting for the first sign-in | A pod that can do nothing would report ready, and an update would replace working pods with it |
| A NetworkPolicy for the gateway hop | It limits who connects and encrypts nothing |
| TLS in the server instead of the web container | Two TLS endpoints and product work; the web container already serves everything |
| A service mesh | A whole component for one hop |
| Fixed OpenBao tokens in a Secret | A stored credential that expires after 32 days by default and is replaced by hand |
| OpenBao's JWT auth with the cluster as identity provider | No reviewer binding, but its tokens cannot be revoked early ([OpenBao](https://openbao.org/docs/auth/kubernetes/)) |
| One role for all identities | Loses the separate policy of each identity |

## 10. Follow-up issues and documentation

**Items 1 to 8 are needed for the first release; item 9 comes after.** Items 6 to 8 were filed with the design;
the others are filed from this section. Each item that changes what an operator does carries its documentation
page in the same pull request.

**The slow initialisation test** (the owner's condition, in items 2, 3 and 5): hold OpenBao uninitialised for
longer than every Flux timeout (the `bronzeward-app` Kustomization's 9 minutes and the ResourceSet step's 10),
then initialise, unseal and set it up. The deployment recovers on its own, with no apply and no reconcile
command, and the test records what each object reports while it waits, as in §7.

1. Build and publish the `bronzeward` and `bronzeward-web` images in the release, each with `LICENSE` and the
   notices, the web image with the TLS configuration and certificate reload.
2. Add the `deploy/kubernetes/` manifests, the included database and OpenBao, the setup script and Job, with a
   CI check that each directory builds and validates, and tests of a stopped-half-way setup and of the setup by
   hand. Unsealing by hand first, then `static`; with `static`, test restart and restore with the key and
   record its evidence and custody in the design. The slow initialisation test with the setup Job and by hand. Page: database
   and OpenBao.
3. Add the ResourceSet, with rendering tests: every supported combination loads in `config.Load`; every
   unsupported value, unknown key and refused value of §5.4 fails; four non-default key names reach the
   policies; the policies equal the fixtures with default names. The slow initialisation test for the retry and
   readiness of the generated objects. Pages: install and parameters.
4. Publish and sign the artifact, with the signing job in `.github/workflows/release.yml` itself, and check that
   the published example verifies it.
5. Test on a disposable cluster: install, parameter change, upgrade under load, new database, rollback,
   recovery, removal followed by a restart of OpenBao, and the route's own test (TLS at the gateway and to the
   pod, what the route must not add). **Restart an old pod in the middle of an update:** hold the new pods unready,
   delete an old pod, check that its replacement starts on the old configuration file; finish the update and check
   that the old file is gone. **The slow initialisation test**, end to end. Page: upgrade and recovery.
6. [ginsys/bronzeward#1596](https://github.com/ginsys/bronzeward/issues/1596): sign in to OpenBao with the pod
   identity, sign in again when refused, and stay not ready until the first sign-in, retrying without exiting
   (§6). Page: sign-in.
7. [ginsys/bronzeward#1597](https://github.com/ginsys/bronzeward/issues/1597): several replicas, liveness and
   readiness endpoints **on a listener the kubelet can reach while the API is on loopback** (added to its scope),
   and a test with two live instances.
8. [ginsys/bronzeward#1598](https://github.com/ginsys/bronzeward/issues/1598): upgrades without a stop,
   including the console during an update, the minimum-version check, and whether one release back needs a
   restore.
9. The `transit`, KMS and `pkcs11` seals: the pass-through settings, per-seal documentation, the 2.7.0 plugins,
   and a test of restart and restore for each seal it claims. `transit` is built; the others are not. Page:
   database and OpenBao.

**Pages.** They live in `docs/operator/deployment/`, beside `hosting.md` and `upgrade.md`, and the Pages
workflow publishes them at `https://ginsys.github.io/bronzeward/`. `nav` in `mkdocs.yml` lists each page,
and the strict build in CI checks the links and that no page is left out. `docs/operator/README.md`, `hosting.md` and
`upgrade.md` link to them.

| Page | Holds |
|---|---|
| `kubernetes.md` | Install with the ResourceSet: prerequisites, first install, removal, network |
| `kubernetes-parameters.md` | Every parameter; a test keeps it equal to the template |
| `kubernetes-database-and-openbao.md` | The in-cluster and external paths for both, and unsealing |
| `kubernetes-openbao-sign-in.md` | Pod identity: roles, setup by hand and by Job, an external OpenBao |
| `kubernetes-upgrade-and-recovery.md` | Upgrade, new database, rollback, recovery on Kubernetes |

Optional and not planned: rolling upgrades of the included database and OpenBao.

## 11. Decisions

The owner's answers, 23 December 2026, quoted as typed.

| Id | Decision | Options | Recommended | Answer |
|---|---|---|---|---|
| D1 | What may the deployment create for database and vault? | A: nothing, connect only. B: optionally a CloudNativePG database; vault external. C: B plus an in-cluster OpenBao | B | **C.** "C both db as vault deployment is optionally included, or connects to an existing installation" (07:27 CET) |
| D2 | When does the database migrate on upgrade? | A: at every start. B: only when a second parameter names the version. C: a Job you run | A, with an exact version tag | **A.** "A + this must work in multi replica setups too (bronzeward must be able to scale either way)" (07:34 CET), and "db migrations and rollingupgrades are not unusual and are a knonw pattern, so you will have to solve that" (07:44 CET) |
| D3 | How is it reached, and where does TLS end? | A: Service only. B: `none`, `httproute` or `ingress`, TLS at your gateway. C: TLS in the pod's web server | B | **B** (07:28 CET), **plus TLS to the pod:** "I recommend requiring encryption for that connection." (08:17 CET) |
| D4 | Where is the artifact published, and is it signed? | A: `ghcr.io/ginsys`, public, signed. B: private, signed. C: unsigned | A | **A** (07:28 CET). The licence is Apache-2.0 |
| D5 | Who creates the contents of an in-cluster OpenBao? | A: you, by hand. B: a bootstrap Job that reads the root token from a Secret | A | "A for the kube install / B setup job is an option when bronzeward setup also installs openbao itself" (07:32 CET) |
| D6 | How does Bronzeward authenticate to OpenBao? | A: long-lived tokens, rotated by hand. B: a CronJob renews them. C: Bronzeward renews its own | C | **C** (07:31 CET), **then replaced:** "bw vault login: design deployment to use kubernetes pod identity" (08:00 CET) |
| D7 | Is more than one replica allowed? | A: refused until it works. B: accepted, marked unsupported | A | **B** (07:44 CET), **then made part of the first release:** "I would make safe scaling, proper health checks and uninterrupted upgrades part of the initial implementation acceptance criteria." (08:17 CET) |
| D8 | How does the included OpenBao unseal after a restart? | A: static key in a Secret. B: another OpenBao. C: cloud KMS or hardware. D: by hand | A by default, D selectable | **All of them, by hand as default:** "support all options, start with D as default and A as second option" (08:44 CET) |

On documentation (08:03 CET): "bw deployment on kubernetes should be documented on the docs site too of
course". The validation of the whole design (08:57 CET) is quoted at the top.

## 12. Shared with Shelly Manager

Both applications deploy the same way, so that one way of working covers both
([ginsys/shelly-manager#951](https://github.com/ginsys/shelly-manager/issues/951)). The list was agreed with the
Shelly Manager design on 23 December.

**The same in both:**

| Subject | Convention |
|---|---|
| Artifact | `oci://ghcr.io/ginsys/<app>/deploy`, tag = the release, public, signed; the signer pattern names only the release workflow; the example has the check on |
| Settings per release | One object per release, made by the ResourceSet in a step it health-checks before a last, trivial one, so the old object goes only when the update is complete |
| Layout | `base/`, `options/<option>/`, `prerequisites/`, `install/resourceset.yaml`, under `deploy/kubernetes/`; template text only in `install/` |
| What you write | Three objects named `<app>` (the Kustomization `<app>-install`) |
| Version | The release writes its tag into the ResourceSet, which makes the second source; one Kustomization per option, ordered source, database, application, route; no object's apply waits on a person |
| Rights | ServiceAccount `<app>-reconciler` from `prerequisites/reconciler-rbac.yaml` |
| Parameter names | `hostname`, `replicas`, `stopped`, `source.url`, `source.verify`, `database.*`, `exposure.*` with `gateway.sectionName` and `annotations`, `caBundleSecret`, `images.<name>`, `resources.<container>`; a parameter naming a Secret ends in `Secret` |
| Secrets | No parameter holds a secret value; only `ca.crt` is mounted from a Secret that also holds a private key |
| Refusals | Unknown keys refused; a checksum on the pods replaces them on a configuration change; a changed Secret needs `rollout restart` |
| Included services | `prune: false`, created once; one database instance by default with `enablePDB: false` |
| Stop and upgrade | Never tag and `stopped` in one change; migration at pod start under a lock; instances register in the database; `maxSurge: 1`, `maxUnavailable: 0`; a minimum version checked before an older server may use a changed database |
| Probes | Liveness without the database; readiness with the database and its schema version |
| Several pods | With 2 or more, a disruption budget and preferred anti-affinity |
| Gateway to pod | `internalTLSSecret` (`tls.crt`, `tls.key`) and `internalTLSCAConfigMap`, BackendTLSPolicy; required whenever a route is used; each design says how a renewed certificate is loaded |
| Database backup | `database.backup.objectStore` and `schedule` |
| Docs pages | `kubernetes.md`, `kubernetes-parameters.md`, `kubernetes-upgrade-and-recovery.md`, plus a page per subject only one application has |

**Different, with the reason:**

| Difference | Reason: the application |
|---|---|
| With `exposure.type: none` TLS to the pod is still required in Bronzeward, optional in Shelly Manager | Cluster private keys and tokens cross that connection in Bronzeward |
| A renewed certificate: Bronzeward's web container reloads Caddy on a timer; Shelly Manager's server reads the file again | Different web servers |
| Shelly Manager has SQLite and MySQL, a volume, a Wi-Fi agent and discovery settings | Bronzeward supports none of them |
| Bronzeward has a secret store, OIDC, roles, a separate web container and `recoveryStart` | Shelly Manager serves its own page and has one admin key |
| Bronzeward takes a database user and a password Secret; Shelly Manager also a whole connection text for MySQL | How each program reads its credentials |
| Bronzeward migrates in an init container; Shelly Manager inside the server start | Bronzeward has a separate `migrate` command |
| Shelly Manager has `metrics.keySecret` | Bronzeward has no metrics address, so no counterpart |
| Bronzeward is also not ready until it has first signed in to OpenBao | Shelly Manager has no secret store |

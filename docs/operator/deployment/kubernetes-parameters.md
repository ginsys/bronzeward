# Kubernetes: parameters

The values of ResourceSetInputProvider `bronzeward` under `spec.defaultValues`
([installing](kubernetes.md)). A dot is a level: `database.host` is `host` under `database`.

The template refuses an unknown name, a value of the wrong type, and a value outside the characters a
name, address or key may have. Give a parameter a value or leave it out. It also refuses a parameter of a
choice you did not make, such as `database.storage.size` with an external database;
`secretStore.rootTokenSecret` may stay once the setup Job is done. The server checks the rest of its
settings when it starts.

## The installation

| Name | Default | What it sets |
|---|---|---|
| `hostname` | required | Route host name and console address |
| `replicas` | `1` | Number of Bronzeward pods. Several instances on one database are tested in CI; two pods behind the Service were measured on a throwaway cluster ([ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612)) |
| `stopped` | `false` | `true` runs no pod, for a restore or a release that needs a stop |
| `recoveryStart` | `false` | `true` runs one pod with `serve -recovery-start` |
| `internalTLSSecret` | required | The pod's certificate |
| `internalTLSCAConfigMap` | required for `httproute` | The authority the gateway checks the pod against. Leave it out otherwise |
| `caBundleSecret` | none | Private CA certificates the pod trusts |
| `resources.server` | none | `requests` and `limits` of the server container. No sizing was measured |
| `resources.web` | none | The same for the web container |
| `source.url` | `oci://ghcr.io/ginsys/bronzeward/deploy` | Where the manifests of the release are pulled from, such as a mirror |
| `source.verify` | `true` | Whether their signature is checked |
| `images.server` | from the release | A registry mirror |
| `images.web` | from the release | A registry mirror |
| `images.postgres` | from the release | A mirror or a version, used when the database is first created |
| `images.openbao` | from the release | A mirror or a version, used when OpenBao is first created |

## The database

| Name | Default | What it sets |
|---|---|---|
| `database.type` | `postgresql` | Only PostgreSQL is supported; `sqlite`, `mysql` and `mariadb` are refused |
| `database.provisioning` | `external` | `external`, or `in-cluster` for a CloudNativePG `Cluster` |
| `database.host` | required when `external` | A host name or IP address, without a port |
| `database.port` | `5432` | The port |
| `database.name` | `bronzeward` | The database. With `in-cluster`, host, port, name and user are set for you: leave them out |
| `database.user` | `bronzeward` | The user |
| `database.passwordSecret` | required when `external` | Secret with the password |
| `database.sslMode` | `verify-full` | `disable`, `require`, `verify-ca` or `verify-full`. With `require` the authority is checked too |
| `database.instances` | `1` | `in-cluster` only, at creation. Two, on one node, were [tried once](../../design/research/20261224-kube-shape-rehearsal.md#two-database-pods). No parameter sets synchronous replication |
| `database.storage.size` | `10Gi` | `in-cluster` only, at creation |
| `database.storage.class` | cluster default | `in-cluster` only, at creation |
| `database.backup.objectStore` | none | `in-cluster` only, at creation: an existing Barman ObjectStore. Give it with a schedule |
| `database.backup.schedule` | none | When a base backup is taken, seconds first, as `"0 0 2 * * *"` |

### Adding a backup later

Set both parameters before the database is first created. Added later, they create the `ScheduledBackup`,
but Flux leaves your existing `Cluster` without the plugin, so the backups fail. Add the plugin yourself
(this command was not run):

```sh
kubectl -n bronzeward patch cluster.postgresql.cnpg.io/bronzeward-db --type merge -p \
  '{"spec":{"plugins":[{"name":"barman-cloud.cloudnative-pg.io","isWALArchiver":true,"parameters":{"barmanObjectName":"<your ObjectStore>"}}]}}'
```

Flux creates the schedule and the plugin once. Changing or clearing the two parameters afterwards changes
neither, and removing Bronzeward leaves both: edit `scheduledbackup.postgresql.cnpg.io/bronzeward-db` and
the `Cluster` yourself.

## The secret store

| Name | Default | What it sets |
|---|---|---|
| `secretStore.type` | `openbao` | Only OpenBao |
| `secretStore.provisioning` | `external` | `external`, or `in-cluster` for one OpenBao pod |
| `secretStore.address` | required when `external` | `provider.address`. With `in-cluster` it is set for you |
| `secretStore.namespace` | `bronzeward` | The OpenBao namespace; `""` is the root namespace |
| `secretStore.plainHTTPHosts` | none | Hosts an external OpenBao is reached on over `http`. The pod's token then crosses the network in clear |
| `secretStore.auth.mount` | `kubernetes` | OpenBao's Kubernetes auth mount |
| `secretStore.auth.audience` | `bronzeward-openbao` | Audience of the pod's token, checked by each role |
| `secretStore.keys.baseline` | `bw-baseline` | Transit key names; the policies follow them. Four different names, chosen before first use |
| `secretStore.keys.staging` | `bw-staging` | |
| `secretStore.keys.digest` | `bw-digest` | |
| `secretStore.keys.artifact` | `bw-artifact` | |
| `secretStore.signer` | `true` | Use the signer identity |
| `secretStore.presence` | `true` | Use the presence identity |
| `secretStore.report` | `false` | Use the orphan report's identity |
| `secretStore.tlsSecret` | required when `in-cluster` | OpenBao's certificate. OpenBao keeps the Secret it was created with, so renew inside that Secret: another name changes only the callers' side (what Bronzeward trusts and, with `setup: job`, the Secret a newly created setup Job mounts), not what OpenBao serves, so their connection fails when they trust no authority of that certificate |
| `secretStore.storage.size` | `10Gi` | `in-cluster` only, at creation |
| `secretStore.storage.class` | cluster default | `in-cluster` only, at creation |
| `secretStore.seal.type` | `shamir` | `in-cluster` only, at creation: `shamir` (you unlock), `static` (a key in a Secret) or `transit` ([another OpenBao](kubernetes-database-and-openbao.md#unlocking-by-itself-another-openbao-the-transit-seal)). The other seals are [ginsys/bronzeward#1613](https://github.com/ginsys/bronzeward/issues/1613) |
| `secretStore.seal.keySecret` | required for `static` | Secret with the unseal key |
| `secretStore.seal.settings` | required for `transit` | `address` (HTTPS), `key_name`, `mount_path`; optional `namespace`, `tls_server_name`. No other name is taken |
| `secretStore.seal.credentialsSecret` | required for `transit` | Secret with the token under `VAULT_TRANSIT_SEAL_TOKEN` |
| `secretStore.seal.caSecret` | none | `transit`: Secret whose `ca.crt` checks the other OpenBao; without it, the image's public authorities |
| `secretStore.setup` | `manual` | `manual`, or `job` (`in-cluster` only) |
| `secretStore.rootTokenSecret` | required for `job` | Secret with the root token, which the Job revokes |

## People

| Name | Default | What it sets |
|---|---|---|
| `oidc.issuer` | required | The identity provider, `https` only |
| `oidc.audience` | required | `auth.oidc.audience`. Quote a number |
| `oidc.cliClientId` | required | The command line's client |
| `oidc.webClientId` | required | The console's client |
| `oidc.scopes` | none | Extra scopes, separated by spaces; Zitadel needs its project audience scope |
| `oidc.providerOrigins` | the issuer's origin | Origins the console may call, separated by single spaces: add the token and revocation endpoints' origins if they differ |
| `oidc.groupsClaim` | server default | `auth.oidc.groupsClaim` |
| `oidc.displayClaim` | server default | `auth.oidc.displayClaim` |
| `oidc.maxTokenLifetime` | server default | `auth.oidc.maxTokenLifetime` |
| `web.ingestWaitSeconds` | not set | How long the console waits for an ingestion |
| `roles.viewer` | none | Groups with the role, as `auth.roles` in [`examples/bronzeward.yaml`](../../../examples/bronzeward.yaml). At least one role is needed. A name takes no line break |
| `roles.author` | none | |
| `roles.publisher` | none | |
| `roles.warden` | none | |
| `roles.admin` | none | |
| `deniedSubjects` | none | `auth.deniedSubjects` |

## Limits and timers

| Name | Default | What it sets |
|---|---|---|
| `execution.maxTransportDeadline` | `5m` | Whole hours, minutes and seconds, as `90s` or `1h30m`. The pod's termination grace period is this plus 30 seconds |
| `execution.settleFloor` | server default | `execution.settleFloor` |
| `execution.driftInterval` | server default | `execution.driftInterval`. A shorter value takes effect for a machine once the time already claimed for it has passed |
| `execution.planDefaults.expiry` | server default | `execution.planDefaults.expiry` |
| `execution.planDefaults.maxObservationAge` | server default | `execution.planDefaults.maxObservationAge` |
| `execution.planDefaults.checkValidity` | server default | `execution.planDefaults.checkValidity` |
| `execution.planDefaults.transportDeadline` | server default | `execution.planDefaults.transportDeadline` |
| `execution.planDefaults.verificationDeadline` | server default | `execution.planDefaults.verificationDeadline` |
| `execution.planDefaults.maxAttempts` | server default | `execution.planDefaults.maxAttempts` |
| `talos.maxCertLifetime` | server default | `talos.maxCertLifetime` |
| `handouts.maxLifetime` | server default | `handouts.maxLifetime` |
| `ingestion.heartbeat` | `5s` | `ingestion.heartbeat` |
| `ingestion.lease` | `15s` | `ingestion.lease` |
| `ingestion.absoluteExpiry` | `10m` | `ingestion.absoluteExpiry` |
| `ingestion.sweep` | `15s` | `ingestion.sweep` |

## The route

| Name | Default | What it sets |
|---|---|---|
| `exposure.type` | `none` | `none`, `httproute` or `ingress` |
| `exposure.gateway.name` | required for `httproute` | The Gateway |
| `exposure.gateway.namespace` | required for `httproute` | Its namespace |
| `exposure.gateway.sectionName` | required for `httproute` | Its HTTPS listener, so the route cannot attach to a plain one |
| `exposure.ingressClassName` | cluster default | The Ingress class |
| `exposure.tlsSecret` | required for `ingress` | The public certificate |
| `exposure.annotations` | none | For the Ingress: your controller's settings for HTTPS to the pod |

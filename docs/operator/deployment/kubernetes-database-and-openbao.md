# Kubernetes: the database and OpenBao

The manifests in [`deploy/kubernetes/`](../../../deploy/kubernetes/) run Bronzeward on a cluster, with an
optional PostgreSQL and an optional OpenBao beside it. The design is in the
[deployment specification](../../spec/kubernetes-deployment.md). Without Flux you apply each directory
with `kubectl apply -k`, except `options/postgres-backup`, which you add to the database's (below).

**Not everything runs yet.** The database and OpenBao parts work today. Bronzeward itself does not: no
release is published, so there are no images to pull
([ginsys/bronzeward#1609](https://github.com/ginsys/bronzeward/issues/1609)), and it has no health listener
([ginsys/bronzeward#1597](https://github.com/ginsys/bronzeward/issues/1597)). The `base/` manifests
describe the finished shape, with image tags `unset` that cannot be pulled.

The commands use the namespace `bronzeward`. In another one, change it in
`prerequisites/openbao-token-review.yaml`, in `options/openbao/config.yaml` (`api_addr`) and in the
commands.

If your identity provider, or another service Bronzeward calls, has a private authority, create the Secret
`bronzeward-ca-bundle` with its certificate under `ca.crt`. Bronzeward reads the authorities when its pod
starts: after you add or change one, run `kubectl -n bronzeward rollout restart deployment/bronzeward`.

## The database

Use your own PostgreSQL, or let the [CloudNativePG](https://cloudnative-pg.io/) operator, which you
install, run one.

**Your own.** Create the Secret `bronzeward-database` with the password under the key `password`, and name
the server in `database.dsn` of `bronzeward.yaml`, without the password. For a private authority, create the
Secret `bronzeward-db-ca` with its certificate under `ca.crt`.

**CloudNativePG.**

```sh
kubectl -n bronzeward apply -k deploy/kubernetes/options/postgres-cloudnativepg
kubectl -n bronzeward wait --for=condition=Ready cluster/bronzeward-db --timeout=10m
```

It makes one PostgreSQL 17 instance with a 10 GiB volume and the database and user `bronzeward`. In
`database.dsn` use the host `bronzeward-db-rw.<namespace>.svc` and `sslmode=verify-full`. The operator
makes the password Secret, `bronzeward-db-app`, and the authority's, `bronzeward-db-ca`. The Deployment
reads `bronzeward-database`, so point it at the operator's Secret with a patch in your own kustomization:

```yaml
patches:
  - target: {kind: Deployment, name: bronzeward}
    patch: |
      apiVersion: apps/v1
      kind: Deployment
      metadata: {name: bronzeward}
      spec:
        template:
          spec:
            initContainers:
              - name: prepare
              - name: migrate
                env:
                  - name: PGPASSWORD
                    valueFrom: {secretKeyRef: {name: bronzeward-db-app, key: password}}
            containers:
              - name: server
                env:
                  - name: PGPASSWORD
                    valueFrom: {secretKeyRef: {name: bronzeward-db-app, key: password}}
```

Keep `prepare` in any patch of the init containers, first: kustomize moves the containers a patch names to
the front, and `migrate` fails when it runs before `prepare`.

There is one instance and no disruption budget: draining its node stops the database for that time.
**Deleting the Cluster deletes its volume and every record.**

**Backup.** `options/postgres-backup` adds a daily backup through the
[Barman Cloud plugin](https://github.com/cloudnative-pg/plugin-barman-cloud). Install the plugin, create an
`ObjectStore` named `bronzeward-backup`, and apply your own kustomization that names both:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - <path to>/deploy/kubernetes/options/postgres-cloudnativepg
components:
  - <path to>/deploy/kubernetes/options/postgres-backup
```

This backs up the database only. A restore also needs an OpenBao backup taken no earlier
([upgrade and rollback](upgrade.md)).

## OpenBao

`options/openbao` is one OpenBao with a 10 GiB volume, reachable inside the cluster only. You unseal it by
hand, after the first start and after every restart.

### Before you apply it

1. A TLS certificate that names `bronzeward-openbao.<namespace>.svc` and `127.0.0.1`:

   ```sh
   kubectl -n bronzeward create secret generic bronzeward-openbao-tls \
     --from-file=tls.crt --from-file=tls.key --from-file=ca.crt
   ```

2. The setup script and the seven policies, from the same checkout as the manifests:

   ```sh
   p=fixtures/openbao/policies
   kubectl -n bronzeward create configmap bronzeward-openbao-setup \
     --from-file=deploy/kubernetes/options/openbao-setup/setup.sh \
     --from-file=$p/bw-ingestion.hcl --from-file=$p/bw-compiler.hcl --from-file=$p/bw-metadata.hcl \
     --from-file=$p/bw-executor.hcl --from-file=$p/bw-signer.hcl --from-file=$p/bw-presence.hcl \
     --from-file=$p/bw-orphan-report.hcl
   ```

3. As a cluster administrator, the right for OpenBao to check pod tokens (a cluster-wide binding):

   ```sh
   kubectl apply -k deploy/kubernetes/prerequisites
   ```

### Start, initialise and set up

```sh
kubectl -n bronzeward apply -k deploy/kubernetes/options/openbao
kubectl -n bronzeward wait --for=create pod/bronzeward-openbao-0 --timeout=5m
kubectl -n bronzeward wait --for=jsonpath='{.status.phase}'=Running pod/bronzeward-openbao-0 --timeout=5m
kubectl -n bronzeward exec -it bronzeward-openbao-0 -- sh
```

Inside the pod:

```sh
bao operator init -key-shares=1 -key-threshold=1   # store the unseal key and root token elsewhere
bao operator unseal                                # asks for the unseal key
```

The pod is not ready until it is unsealed. Initialising can wait as long as you need. Then fill it, in one
of two ways.

**By hand** (no root token is stored in the cluster), still inside the pod:

```sh
read -r -s BAO_TOKEN && export BAO_TOKEN           # paste the root token; it is written nowhere
```

Then, on its own:

```sh
sh /setup/setup.sh && bao token revoke -self && unset BAO_TOKEN
```

If `setup.sh` fails, the token is kept: fix the cause and run that line again. To give up instead, run
`bao token revoke -self`.

**With the setup Job.** The root token sits in a Secret until you delete it, and anyone who can read
Secrets or create pods in the namespace can use it. This reads the token without showing it and stores no
newline:

```sh
read -r -s T && printf %s "$T" |
  kubectl -n bronzeward create secret generic bronzeward-openbao-root --from-file=token=/dev/stdin; unset T
```

Then run the Job. These commands stop at the first that fails, so the Secret and the Job go only after this
run has succeeded:

```sh
kubectl -n bronzeward delete job bronzeward-openbao-setup --ignore-not-found &&
  kubectl -n bronzeward apply -k deploy/kubernetes/options/openbao-setup &&
  kubectl -n bronzeward wait --for=condition=complete job/bronzeward-openbao-setup --timeout=10m &&
  kubectl -n bronzeward delete secret bronzeward-openbao-root &&
  kubectl -n bronzeward delete -k deploy/kubernetes/options/openbao-setup
```

The Job waits, without a deadline, while OpenBao is uninitialised or sealed. Its last step revokes the root
token and checks that it is refused. If the `wait` fails or times out, read
`kubectl -n bronzeward logs job/bronzeward-openbao-setup`.

- **Stopped half way:** run the second block again. The script creates what is missing and rewrites the
  policies and roles.
- **It fails with "the token is refused":** the setup already finished and revoked the token, or the token
  is wrong.
- **It did not succeed and you give up:** revoke the root token by hand before you delete the Secret.
  Deleting the Secret revokes nothing, and a root token does not expire.

The script reads `BW_BAO_NAMESPACE`, the key names, `BW_SIGNER`, `BW_PRESENCE` and `BW_REPORT`; the
comment at its top lists them. Set them before `sh /setup/setup.sh`, or in the Job's `env`. It removes the
role and policy of an identity that is switched off. The policies name the four keys, so other key names
need policies of your own. A key name is chosen once, and an existing key that is derived or cannot encrypt
is refused.

**Signing Bronzeward in.** In `bronzeward.yaml`, point `provider.address` at port 8200 of
`bronzeward-openbao.<namespace>.svc`, over HTTPS, and set `provider.kubernetesAuth` as in
[pod sign-in](../README.md#pod-sign-in), with no `*TokenFile` key. The setup makes the roles `bw-ingestion`,
`bw-compiler`, `bw-metadata`, `bw-executor`, `bw-signer` and `bw-presence`, so name `orphanReport` only if
you ran it with `BW_REPORT=true`.

### A new root token

Running the script again, for new policies for example, needs a root token. After the last one is revoked,
OpenBao 2.6 gives none until you allow it in its configuration, because `bao operator generate-root` itself
asks for a token.

1. Add `disable_unauthed_generate_root_endpoints = false` to the `listener "tcp"` block, restart the pod and
   unseal it. While this is set, anyone who reaches port 8200 can start or cancel a generation; finishing one
   needs the unseal key.

   ```sh
   kubectl -n bronzeward edit configmap bronzeward-openbao-config
   ```

   Once the editor has saved:

   ```sh
   kubectl -n bronzeward delete pod bronzeward-openbao-0
   kubectl -n bronzeward wait --for=create pod/bronzeward-openbao-0 --timeout=5m
   kubectl -n bronzeward wait --for=jsonpath='{.status.phase}'=Running pod/bronzeward-openbao-0 --timeout=5m
   kubectl -n bronzeward exec -it bronzeward-openbao-0 -- sh
   ```

   Inside the pod:

   ```sh
   bao operator unseal
   ```

2. Still inside the pod, start a generation, then give it the unseal key:

   ```sh
   bao write -f sys/generate-root/attempt            # note otp and nonce
   ```

   Then, asking for both:

   ```sh
   read -r -p 'nonce: ' N &&
     read -r -s -p 'unseal key: ' K &&
     printf %s "$K" | bao write sys/generate-root/update "nonce=$N" key=-; unset K
   ```

3. On your computer, decode the `encoded_token` with the `otp`. Together they are the root token, so the
   command asks for both without showing them, then prints the token:

   ```sh
   python3 -c 'import base64,getpass; e=getpass.getpass("encoded_token: "); o=getpass.getpass("otp: "); print(bytes(a^b for a,b in zip(base64.b64decode(e+"="*(-len(e)%4)),o.encode())).decode())'
   ```

4. Remove the line from the configuration, delete the pod and unseal it again. Revoke the new token when you
   are done with it.

### Backup and removal

The volume holds every secret. Back it up with a Raft snapshot and keep the unseal key outside the
cluster; a restore of these manifests has not been tested yet. The command needs a root token (above), or
one of your own that may read `sys/storage/raft/snapshot`. It replaces `openbao.snap` only when the new
snapshot arrived whole:

```sh
read -r -s T && printf '%s\n' "$T" | kubectl -n bronzeward exec -i bronzeward-openbao-0 -- sh -c \
  'read -r BAO_TOKEN && export BAO_TOKEN && bao operator raft snapshot save /openbao/data/backup.snap >&2 &&
   cat /openbao/data/backup.snap && rm /openbao/data/backup.snap' >openbao.snap.new &&
  gzip -t openbao.snap.new && mv openbao.snap.new openbao.snap; unset T
```

`kubectl -n bronzeward delete -k deploy/kubernetes/options/openbao` leaves the volume claim
`data-bronzeward-openbao-0`.
OpenBao starts without the `bronzeward-openbao-setup` ConfigMap, so you can delete that once it is set up.

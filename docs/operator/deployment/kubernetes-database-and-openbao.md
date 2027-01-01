# Kubernetes: the database and OpenBao

The manifests in [`deploy/kubernetes/`](../../../deploy/kubernetes/) run Bronzeward on a cluster, with an
optional PostgreSQL and an optional OpenBao beside it. The design is in the
[deployment specification](../../spec/kubernetes-deployment.md). Without Flux you apply each directory
with `kubectl apply -k`, except the components (`options/postgres-backup` and the two `openbao-*-seal`
directories), which you add in a kustomization of your own (below). With the Flux Operator, one
[ResourceSet](kubernetes.md) applies them from your parameters.

**Not everything runs yet.** The database and OpenBao parts work today. Bronzeward itself does not run
from these files as they are: the `base/` manifests describe the finished shape, with image tags `unset`
that cannot be pulled. A release publishes the images and names them in its `images.txt`.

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
([upgrade and rollback](upgrade.md)). To restore this backup and an OpenBao snapshot, see
[restoring both included parts](#restoring-both-included-parts).

## OpenBao

`options/openbao` is one OpenBao with a 10 GiB volume, reachable inside the cluster only. As it comes, you
unseal it by hand, after the first start and after every restart. It can instead unlock itself, with
[a key in a Secret](#unlocking-by-itself-the-static-seal) or through
[another OpenBao](#unlocking-by-itself-another-openbao-the-transit-seal). Choose before the first start.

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

### Unlocking by itself: the static seal

Optional. OpenBao then unlocks itself after every restart, with a key in a Secret. Whoever reads Secrets,
creates pods in the namespace or may `exec` into the OpenBao pod can read that key, as can cluster
administrators and whoever holds etcd or a cluster backup with Secrets in it. The key and a copy of OpenBao's data open everything, and losing the key
loses the data, backups included. OpenBao recommends this seal only where a trusted outside source supplies
the key ([static seal](https://openbao.org/docs/configuration/seal/static/)). Decide before the first start:
changing later is OpenBao's [seal migration](https://openbao.org/docs/concepts/seal/#seal-migration).

Make the key, 32 random bytes, and its Secret, in a new directory that only you can enter:

```sh
( mkdir -m 700 seal-key && cd ./seal-key &&
  ( umask 077; openssl rand 32 >unseal.key ) &&
  kubectl -n bronzeward create secret generic bronzeward-openbao-seal --from-file=unseal.key )
```

The commands stop when `seal-key` is already there, so they never write over an earlier key. Keep a copy of
`seal-key/unseal.key` outside the cluster, apart from every backup, then delete the directory. If the
command failed because the Secret already exists, the new file is not the key in use: delete it. Leave this
Secret out of any cluster backup that also copies the volume.

Then apply your own kustomization in place of `options/openbao` below:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - <path to>/deploy/kubernetes/options/openbao
components:
  - <path to>/deploy/kubernetes/options/openbao-static-seal
```

Initialise with `bao operator init -recovery-shares=1 -recovery-threshold=1` and leave out
`bao operator unseal`, here and after every restart. The command gives a recovery key and a root token; store
both outside the cluster. The recovery key cannot unseal. A new root token needs it.

### Unlocking by itself: another OpenBao (the transit seal)

Optional, for who already runs an OpenBao elsewhere. A key in that OpenBao's Transit engine then unlocks this
one, and the cluster holds a token that you can revoke, not the key. Before you choose it, know what you
trade:

- **The other OpenBao must be running, unlocked and reachable at every restart.** Until it is, this one stays
  down and Bronzeward can neither compile nor apply.
- **Two OpenBao servers that unlock each other never start again after both stop.** The other one must not
  depend on this one, directly or through anything it needs.
- **Lose the other OpenBao's data or that key and this one's data is gone,** every snapshot included. The
  recovery key does not bring it back. Never delete the key or raise its `min_decryption_version`.
- **The token stays alive only while this OpenBao runs and renews it.** Stopped for longer than the token has
  left, or cut off from the other one for that long, it needs a new token. The time left is often much less
  than the period, and OpenBao logs no failed renewal: [check it](#the-tokens-life) before a long stop.
- Whoever reads Secrets, creates pods in the namespace or may `exec` into the OpenBao pod can read the token.
  With a copy of this OpenBao's data and a network path to the other one, it opens everything until you
  revoke it.

Changing later is OpenBao's [seal migration](https://openbao.org/docs/concepts/seal/#seal-migration).

**1. On the other OpenBao,** signed in as an administrator, make the key and a policy that may use it and
renew its own token, nothing else. One key and policy for each installation: a second one takes other names,
here, in step 2 and in `key_name`.

```sh
bao secrets enable transit          # if it is not enabled yet
bao write -f transit/keys/bronzeward-unseal
bao policy write bronzeward-unseal - <<'EOF'
path "transit/encrypt/bronzeward-unseal" { capabilities = ["update"] }
path "transit/decrypt/bronzeward-unseal" { capabilities = ["update"] }
path "auth/token/renew-self" { capabilities = ["update"] }
EOF
```

**2. The token, into its Secret,** on a computer where both `bao` (signed in to the other OpenBao) and
`kubectl` work. An orphan token outlives the sign-in that made it, and a periodic one can be renewed without
end. The token is not shown; **write down the accessor** that is printed, which names the token without
giving it. Where no accessor is printed, the write was not confirmed: run the commands again before you
restart any pod. Running them again is safe.

```sh
( set +x    # no tracing: it would print the token
  J=$(bao token create -orphan -no-default-policy -policy=bronzeward-unseal -period=768h -format=json) &&
  T=$(printf %s "$J" | python3 -c 'import json,sys; print(json.load(sys.stdin)["auth"]["client_token"])') &&
  A=$(printf %s "$J" | python3 -c 'import json,sys; print(json.load(sys.stdin)["auth"]["accessor"])') &&
  printf %s "$T" |
  kubectl -n bronzeward create secret generic bronzeward-openbao-transit \
    --from-file=VAULT_TRANSIT_SEAL_TOKEN=/dev/stdin --dry-run=client -o yaml |
  kubectl -n bronzeward apply --server-side -f - &&
  echo "accessor: $A" )
```

The same commands replace the token later. With the ResourceSet, give the Secret the name you put in
`secretStore.seal.credentialsSecret`; with the manifests here the name is `bronzeward-openbao-transit`.

Where the other OpenBao's certificate comes from a private authority, its certificate goes into a second
Secret:

```sh
kubectl -n bronzeward create secret generic bronzeward-openbao-transit-ca --from-file=ca.crt=other-ca.crt
```

**3. Tell this OpenBao where the other one is.** With the [ResourceSet](kubernetes.md), these parameters,
with `caSecret` only for a private authority:

```yaml
secretStore:
  provisioning: in-cluster
  tlsSecret: bronzeward-openbao-tls
  seal:
    type: transit
    settings: {address: https://openbao.example.com:8200, key_name: bronzeward-unseal, mount_path: transit}
    credentialsSecret: bronzeward-openbao-transit
    caSecret: bronzeward-openbao-transit-ca
```

`settings` also takes `namespace` and `tls_server_name`, and nothing else; `address` must be HTTPS. With the
ResourceSet, this needs a release after `v0.1.0-alpha.1`.

With the manifests here, your own kustomization in place of `options/openbao` below. Without a private
authority, leave the second patch out and keep `tls_ca_cert` as
`/etc/ssl/certs/ca-certificates.crt`, the image's public authorities:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - <path to>/deploy/kubernetes/options/openbao
components:
  - <path to>/deploy/kubernetes/options/openbao-transit-seal
patches:
  - patch: |
      apiVersion: v1
      kind: ConfigMap
      metadata: {name: bronzeward-openbao-seal-config}
      data:
        seal.hcl: |
          seal "transit" {
            address     = "https://openbao.example.com:8200"
            key_name    = "bronzeward-unseal"
            mount_path  = "transit"
            tls_ca_cert = "/seal/ca.crt"
          }
  - patch: |
      apiVersion: apps/v1
      kind: StatefulSet
      metadata: {name: bronzeward-openbao}
      spec:
        template:
          spec:
            volumes:
              - name: seal
                projected:
                  sources:
                    - configMap: {name: bronzeward-openbao-seal-config}
                    - secret: {name: bronzeward-openbao-transit-ca, items: [{key: ca.crt, path: ca.crt}]}
```

**4. Initialise** as for the static seal: `bao operator init -recovery-shares=1 -recovery-threshold=1`, and no
`bao operator unseal`, here or after a restart. Keep the recovery key and the root token outside the cluster.
Then check the token once, below.

#### The token's life

On the other OpenBao, with the accessor you wrote down:

```sh
bao token lookup -accessor <accessor>
```

A healthy answer has these three lines, among others:

```text
creation_ttl         768h
last_renewal_time    1798247057
ttl                  767h59m47s
```

- `ttl` is how long this OpenBao can now be stopped, or cut off from the other one, and still start.
- `creation_ttl` is what the other server granted: less than `768h` where its mount allows less.
- `last_renewal_time` is there from this OpenBao's first start on.

One look cannot show that renewal goes on: a token whose renewal has just stopped looks healthy until its
`ttl` runs down. Look now and then: when `ttl` is low, make a new token, below; it costs one restart, so first
see that this OpenBao can reach the other one. `invalid accessor` means the token is gone.

A token that is gone while this OpenBao runs does not stop it; its log then says
`failed to encrypt seal health test value` within about ten minutes, and the next restart fails.

**A new token,** before or after that restart: run step 2 again, which replaces the Secret's token in place,
then `kubectl -n bronzeward delete pod bronzeward-openbao-0`, and write down the new accessor. Nothing else
is lost. Where the old token may have leaked, revoke it on the other OpenBao with
`bao token revoke -accessor <old accessor>`, **after** the new Secret is in place and the pod is ready again:
revoked first, this OpenBao cannot restart until the new one is there. It goes into the Secret this OpenBao
was installed with: a later change of `credentialsSecret` does not reach it.

While the token is refused, or the other OpenBao is sealed or unreachable at a start, the pod restarts again
and again, and `kubectl -n bronzeward logs bronzeward-openbao-0` says why: `permission denied` is the token,
`Vault is sealed` or a connection error is the other OpenBao. Once the cause is gone, the next restart
unlocks it, within about five minutes. A key other than the one this data was sealed with, which the token
may use, is different: the pod stays running, sealed and not ready, and the log says
`failed to decrypt keys from storage`.

**Changing `address` or `key_name`,** to repair either or because the other OpenBao moved: its configuration,
ConfigMap `bronzeward-openbao-seal-config`, is created once. With the ResourceSet, or where Flux applies your
own kustomization, a changed parameter or file does not reach it: edit the ConfigMap, and correct the
parameters or the file too, for the next installation.

```sh
kubectl -n bronzeward edit configmap bronzeward-openbao-seal-config
kubectl -n bronzeward get configmap bronzeward-openbao-seal-config -o jsonpath='{.data.seal\.hcl}'
```

When that shows the new value, and not before:

```sh
kubectl -n bronzeward delete pod bronzeward-openbao-0
```

With `kubectl apply -k`, change your kustomization, apply it again and delete the pod.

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
Secrets or create pods in the namespace can use it. Leave the pod shell first (`exit`): these commands run on
your computer. This reads the token without showing it and stores no newline:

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
  Deleting the Secret revokes nothing.

The script reads `BW_BAO_NAMESPACE`, the key names, `BW_SIGNER`, `BW_PRESENCE` and `BW_REPORT`; the
comment at its top lists them. Set them before `sh /setup/setup.sh`, or in the Job's `env`. It removes the
role and policy of an identity that is switched off. The policies name the four keys, so other key names
need policies of your own. A key name is chosen once, and an existing key that is derived or cannot encrypt
is refused.

**Signing Bronzeward in.** In `bronzeward.yaml`, point `provider.address` at port 8200 of
`bronzeward-openbao.<namespace>.svc`, over HTTPS, and set `provider.kubernetesAuth` as in
[pod sign-in](../README.md#pod-sign-in), with no `*TokenFile` key. The setup makes the roles `bw-ingestion`,
`bw-compiler`, `bw-metadata`, `bw-executor`, `bw-signer` and `bw-presence`, so name `orphanReport` only if
you ran it with `BW_REPORT=true`, and leave `signer` or `presence` out if you ran it with `BW_SIGNER` or
`BW_PRESENCE` set to `false`.

### A new root token

Running the script again, for new policies for example, needs a root token. After the last one is revoked,
OpenBao 2.6 gives none until you allow it in its configuration, because `bao operator generate-root` itself
asks for a token.

With the static or the transit seal, leave out `bao operator unseal` below, and give the recovery key where a
step asks for the unseal key.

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

The volume holds every secret. Back it up with a Raft snapshot and keep the key that opens it outside the
cluster: the unseal key, with the static seal `unseal.key` and the recovery key, or with the transit seal the
recovery key, and keep the other OpenBao's key in that one's own backup. The command needs a root
token (above), or one of your own that may read `sys/storage/raft/snapshot` and `auth/token/lookup-self`. Make
your own with `-orphan`, or it ends when the token that made it is revoked. The command
replaces `openbao.snap` only when the new snapshot arrived whole. Note that token's accessor, which
`bao read -field=accessor auth/token/lookup-self` prints in a pod shell signed in with it: after a restore
it names the token to revoke again.

`openbao.snap.time` keeps the time read before the snapshot, which a restore of the database goes back to. The
block prints `snapshot saved` once it has kept both; without that line, run it again before you count on either
file. The restore run read the time apart; this form ran only against stand-ins for `kubectl` and `date`.

```sh
read -r -s T && date -u '+%Y-%m-%d %H:%M:%S+00:00' >openbao.snap.time.new &&
  printf '%s\n' "$T" | kubectl -n bronzeward exec -i bronzeward-openbao-0 -- sh -c \
  'read -r BAO_TOKEN && export BAO_TOKEN && bao operator raft snapshot save /openbao/data/backup.snap >&2 &&
   cat /openbao/data/backup.snap && rm /openbao/data/backup.snap' >openbao.snap.new &&
  gzip -t openbao.snap.new && mv openbao.snap.new openbao.snap &&
  mv openbao.snap.time.new openbao.snap.time && echo "snapshot saved"; unset T
```

**Restore.** Tested with the static and the transit seal, not by hand unsealing. It needs an OpenBao with an
empty volume and the same seal: a new namespace or cluster, or this one after you delete the StatefulSet and
then its claim `data-bronzeward-openbao-0`, **which destroys what the volume holds**. With the transit seal
that is the same key in the other OpenBao and a token for it (a new token will do). With the static seal it is
the same `bronzeward-openbao-seal` Secret; where the Secret is gone, create it from your saved copy, never
from a new key:

```sh
kubectl -n bronzeward create secret generic bronzeward-openbao-seal --from-file=unseal.key
```

Apply OpenBao as above, then initialise it; the root token it gives serves only for the restore. Copy the
snapshot in and enter the pod:

```sh
kubectl -n bronzeward exec -i bronzeward-openbao-0 -- sh -c 'cat >/openbao/data/restore.snap' <openbao.snap &&
  kubectl -n bronzeward exec -it bronzeward-openbao-0 -- sh
```

Inside the pod:

```sh
read -r -s BAO_TOKEN && export BAO_TOKEN           # paste the new root token
```

Then, on its own:

```sh
bao operator raft snapshot restore -force /openbao/data/restore.snap &&
  rm /openbao/data/restore.snap && unset BAO_TOKEN
```

The restore can still be going on when the command returns. After a minute, check `bao status` in the pod: it
must say `Sealed false`. With a wrong seal key the restore command succeeds too, and OpenBao stays sealed.

The restored OpenBao unlocks itself and is as it was when the snapshot was taken, with the old recovery key;
the setup does not run again. The root token you just got is gone, and **a token present in the snapshot and
revoked afterward can work again** while its lifetime lasts (the root tokens of this page have no end), the
one that took the snapshot included. Revoke it again: `bao token revoke -self` signed in with it, or, with a new root token,
`bao token revoke -accessor <accessor>`. If you did not note the accessor,
`bao list auth/token/accessors` lists them and `bao token lookup -accessor <accessor>` shows each token's
policies and creation time.

`kubectl -n bronzeward delete -k deploy/kubernetes/options/openbao` leaves the volume claim
`data-bronzeward-openbao-0`.
OpenBao starts without the `bronzeward-openbao-setup` ConfigMap, so you can delete that once it is set up.

## Restoring both included parts

These steps are for an installation the [ResourceSet](kubernetes.md) made, with the database backup above. They
were [run once](../../design/research/20261224-kube-shape-rehearsal.md#restoring-both-included-parts): release
`v0.1.0-alpha.4`, the static seal, one database instance, on the cluster that had lost both volumes. A new
Kubernetes cluster, and an installation without Flux, were not tried. Where the run did not take a line, the
step says so.

You need the `flux` command line, the backups in the `ObjectStore` with its credentials, an
[OpenBao snapshot](#backup-and-removal) with the time noted before it, and the Secret that
`secretStore.seal.keySecret` names (`bronzeward-openbao-seal` in the run) or your saved `unseal.key`. Where
that Secret is gone, create it from the saved key under that name, before step 5.

### What a loss looks like

With both volumes gone and Flux running:

- OpenBao's StatefulSet makes a new, empty volume at once. The pod is not ready, because nothing initialised it.
- CloudNativePG makes no new volume. The `Cluster` says
  `Cluster is unrecoverable and needs manual intervention`, and Flux leaves it as it is.

**Where the `Cluster` is deleted and nothing else is done, Flux makes an empty database**, and the next start of
a Bronzeward pod makes a new installation in it. That database reads as healthy, so tell it from yours by
what it holds:

```sh
kubectl -n bronzeward get cluster.postgresql.cnpg.io/bronzeward-db -o jsonpath='{.metadata.creationTimestamp}'
kubectl -n bronzeward exec bronzeward-db-1 -c postgres -- psql -d bronzeward -Atc \
  'select (select count(*) from cluster), (select count(*) from machine), (select count(*) from release)'
kubectl -n bronzeward logs bronzeward-db-1 -c plugin-barman-cloud | grep 'Expected empty archive'
```

An empty one is newer than your loss, answers `0|0|0`, and cannot archive: the plugin finds your old log where
it would write, and refuses with `Expected empty archive`. It also has another system identifier than the
`systemid=` in your backups' `backup.info` files:

```sh
kubectl -n bronzeward exec bronzeward-db-1 -c postgres -- psql -Atc 'select system_identifier from pg_control_system()'
```

The run compared `systemid` between backups in the store; it did not run this query. Take the same steps below.
What was done in the empty installation is lost with it, so take out first what you need of it.

### The steps

Where your parameters are kept in Git, make each change to them in steps 1, 7, 8 and 9 there: Git can take back
a patch of the live object.

1. **Stop Bronzeward** and note the time, which the recovery entry asks for. Set `stopped: true` in your
   parameters and wait until the pods are gone, which can take several minutes:

   ```sh
   kubectl -n bronzeward patch resourcesetinputprovider bronzeward --type merge -p \
     '{"spec":{"defaultValues":{"stopped":true}}}'
   kubectl -n bronzeward wait --for=jsonpath='{.spec.replicas}'=0 deployment/bronzeward --timeout=10m
   kubectl -n bronzeward wait --for=delete pod -l app.kubernetes.io/name=bronzeward --timeout=10m
   ```

   The first wait holds until the change has reached the Deployment; the run waited for the pods only.

2. **Keep Flux's hands off** the two parts. A `kubectl patch` of `spec.suspend` does not do this: the
   ResourceSet takes it back at its next run.

   ```sh
   flux -n bronzeward suspend kustomization bronzeward-database
   flux -n bronzeward suspend kustomization bronzeward-vault
   ```

3. **Check what you can restore, save the `Cluster`, then delete it**, which destroys what its volume holds and
   cannot be undone. Do this only where the `Cluster` says `Cluster is unrecoverable and needs manual
   intervention`, or where it is the empty database of [the section above](#what-a-loss-looks-like). **Where
   your database still runs, do not take these steps.**

   First look in the store for a base backup that finished before the time you noted before the snapshot: under
   the `destinationPath` of the `ObjectStore` that the `Cluster` names under `spec.plugins`, a `<old name>/base/<time>/backup.info` that says `status=DONE`, with
   an `end_time` before your time (it is written in UTC, `+00:00`). `<old name>` is where the lost `Cluster`
   wrote: `bronzeward-db`, or, after an earlier restore, the `serverName` that restore gave it. Where there is
   no such backup, delete nothing. It does not show that the log reaches your time: where it does not, the
   database of step 4 does not start, and the store stays as it is. The run read these files only after it had
   deleted its `Cluster`.

   ```sh
   kubectl -n bronzeward get cluster.postgresql.cnpg.io/bronzeward-db -o yaml >lost-cluster.yaml &&
     kubectl -n bronzeward delete cluster.postgresql.cnpg.io/bronzeward-db
   ```

4. **Restore the database** with a `Cluster` of the same name that starts from the backup:

   ```yaml
   apiVersion: postgresql.cnpg.io/v1
   kind: Cluster
   metadata:
     name: bronzeward-db
     namespace: bronzeward
     annotations: {kustomize.toolkit.fluxcd.io/ssa: IfNotPresent}
   spec:
     instances: 1
     enablePDB: false
     imageName: <spec.imageName in lost-cluster.yaml>
     storage: <spec.storage in lost-cluster.yaml, such as {size: 10Gi, storageClass: fast}>
     bootstrap:
       recovery:
         source: backup
         database: bronzeward
         owner: bronzeward
         recoveryTarget: {targetTime: "<the time noted before the snapshot, such as 2027-01-01 12:00:00+00:00>"}
     externalClusters:
       - name: backup
         plugin:
           name: barman-cloud.cloudnative-pg.io
           parameters: {barmanObjectName: <the ObjectStore of the lost Cluster>, serverName: <old name>}
     plugins:
       - name: barman-cloud.cloudnative-pg.io
         isWALArchiver: true
         parameters: {barmanObjectName: <the ObjectStore of the lost Cluster>, serverName: <new name>}
   ```

   ```sh
   kubectl apply -f <that file>
   kubectl -n bronzeward wait --for=condition=Ready cluster.postgresql.cnpg.io/bronzeward-db --timeout=10m
   ```

   The `ObjectStore` of the lost `Cluster` is the `barmanObjectName` under `spec.plugins` in
   `lost-cluster.yaml`: your `database.backup.objectStore` may have been changed since. Where Flux had already
   made an empty `Cluster`, its `spec.plugins` names the current parameter: if you changed that, take the
   `ObjectStore` that holds your backups, here and in step 3. Take `imageName` and
   `storage` from there too: the volume must hold what the lost one held. Take
   `instances`, and whatever else you added to its `spec`, from there too. The run saved the image name only,
   and had one instance and 10 GiB, and set no storage class: its claim got `local-path`.

   `database` and `owner` make the operator's new `bronzeward-db-app` Secret fit the restored database. The two
   `serverName` values are places in the store: `<old name>` of step 3, and a `<new name>` that nothing ever
   wrote to (`bronzeward-db-2` in the run). This `Cluster` writes there from now on, **your next restore reads
   it**, and the old place stays as it is.

   PostgreSQL does not start where the log ends before your time, or nothing was committed or rolled back after
   it. Delete this `Cluster` then, give an earlier time and apply again, and in step 7 count from that time (not
   run).

   Then check that it is yours: the counts of [what a loss looks like](#what-a-loss-looks-like) are not
   `0|0|0`.

5. **Restore OpenBao** from the snapshot, **only where it lost its volume**. Run `bao status` in its pod.
   `Initialized false` is a new, empty volume: go on. `Initialized true` means the volume holds data: where that
   is your OpenBao, sealed or not, keep it, unseal it and go to step 6. Keep its StatefulSet, which Flux will
   not make again while suspended. The run removed the volume and did not read `bao status` first.

   With the same seal Secret, run `bao operator init -recovery-shares=1 -recovery-threshold=1` in the pod, keep
   the root token for this step only, and restore the snapshot as under
   [backup and removal](#backup-and-removal). After a minute, check that `bao status` says `Sealed false` and
   that the token that took the snapshot works again; where you no longer hold it, that the root token you just
   got no longer works.

   Where it stays `Sealed true`, read the pod's log. With a wrong key it said `stored unseal keys are
   supported, but none were found` and `no recovery key found`. Then correct the Secret, remove the volume,
   which holds only what this step made, and do this step again:

   ```sh
   kubectl -n bronzeward delete pvc data-bronzeward-openbao-0 --wait=false
   kubectl -n bronzeward delete pod bronzeward-openbao-0
   ```

   Revoke again the token that took the snapshot, and every other token you revoked after it was taken, as
   described there.

6. **Give the two parts back to Flux.** It leaves the restored `Cluster` and OpenBao as they are.

   ```sh
   flux -n bronzeward resume kustomization bronzeward-database
   flux -n bronzeward resume kustomization bronzeward-vault
   ```

7. **Keep out everybody you removed after the time you restored to, before Bronzeward starts.** The restore gave
   them back their grants and tokens, and a removed admin who can still sign in could record the recovery entry
   before you. [Step 1 of restoring from a backup](../recovery.md#1-stop-every-instance-then-restore) says who
   belongs on the list, which here is the parameter `deniedSubjects`:

   ```sh
   kubectl -n bronzeward patch resourcesetinputprovider bronzeward --type merge -p \
     '{"spec":{"defaultValues":{"deniedSubjects":[{"iss":"<issuer>","sub":"<subject>"}]}}}'
   ```

   The patch replaces the whole list, so keep in it whom it already names; a service identity is
   `{"identity":"<idn_...>","name":"<its name>"}`. Where your own `admin` role was granted after that time, run
   [`grant-admin`](kubernetes.md#the-first-admin) in the pod of step 8, before you record the entry. The run
   took neither, for nobody had been removed.

8. **Start in recovery mode**, then record the entry and watch each machine, as in
   [restoring from a backup](../recovery.md#3-record-the-entry):

   ```sh
   kubectl -n bronzeward patch resourcesetinputprovider bronzeward --type merge -p \
     '{"spec":{"defaultValues":{"stopped":false,"recoveryStart":true}}}'
   ```

9. **Start normally**, as in [step 5 of that page](../recovery.md#5-restart-normally), also where recovery
   mode has already ended:

   ```sh
   kubectl -n bronzeward patch resourcesetinputprovider bronzeward --type merge -p \
     '{"spec":{"defaultValues":{"recoveryStart":false}}}'
   ```

   A machine that stays closed is released [by hand](../recovery.md#6-by-hand-a-machine-that-stays-closed).
   Where there is no machine, or the person who entered was revoked or denied,
   [exit by hand](../recovery.md#7-exit-by-hand).

10. **Take a base backup now.** Until there is one, the new place holds only log, and nothing can be restored
    from it; the schedule's next run can be a day away.

    ```yaml
    apiVersion: postgresql.cnpg.io/v1
    kind: Backup
    metadata: {name: bronzeward-db-after-restore, namespace: bronzeward}
    spec:
      cluster: {name: bronzeward-db}
      method: plugin
      pluginConfiguration: {name: barman-cloud.cloudnative-pg.io}
    ```

    Give it a name no `Backup` has, the same in the manifest and in the wait, apply it, and wait for it. The
    second command must then print `True`:

    ```sh
    kubectl -n bronzeward wait --for=jsonpath='{.status.phase}'=completed \
      backup.postgresql.cnpg.io/bronzeward-db-after-restore --timeout=10m
    kubectl -n bronzeward get cluster.postgresql.cnpg.io/bronzeward-db \
      -o jsonpath='{.status.conditions[?(@.type=="ContinuousArchiving")].status}'
    ```

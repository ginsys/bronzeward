# Initialising OpenBao after every Flux timeout

24 December 2026. Record for [ginsys/bronzeward#1610](https://github.com/ginsys/bronzeward/issues/1610) and
[ginsys/bronzeward#1606](https://github.com/ginsys/bronzeward/issues/1606). The
[deployment specification](../../spec/kubernetes-deployment.md) §10 asks for it: hold OpenBao uninitialised for
longer than every Flux timeout, then set it up, and the deployment recovers with no apply and no reconcile
command. It was the owner's condition for accepting the design.

## Outcome

Both installations became ready by themselves, about two minutes after their set-up, which came 22 minutes after
the apply. One set OpenBao up by hand, the other with the setup Job.

| Installation | Set-up | ResourceSet ready after it |
| :--- | :--- | :--- |
| `bronzeward` | `setup: manual` | 134 s |
| `bronzeward-job` | `setup: job` | 127 s |

The times are from [`ready.tsv`](evidence/20261224-slow-openbao-init/ready.tsv), the first sample that showed
the object ready, counted from the set-up command of each installation. `run.log` says 137 s and 129 s: when the
script, polling every 10 seconds, read it.

## The shape that ran

Included PostgreSQL (CloudNativePG 1.31.0) and included OpenBao with manual unsealing, `exposure.type:
httproute`, `source.verify: false`, a local plain-HTTP registry, images built from the branch by the release's own
tasks, and a deployment artifact the script staged and pushed itself, unsigned and without the release's licence
annotation. Two installations in two namespaces of one throwaway Talos 1.14.7
cluster in Docker (one control plane, one worker), Kubernetes 1.36.2, Flux 2.10.2, Flux Operator 0.65.0.
Gateway API 1.4.0 definitions without a gateway controller. Every key, certificate and password was made by the
run. Exact versions and image digests: [`versions.txt`](evidence/20261224-slow-openbao-init/versions.txt).

It is not the shape of an install with an external OpenBao or PostgreSQL.

## The hold

The set-up started only after all three had happened in both namespaces: the 9-minute health check of
`bronzeward-app` failed, the ResourceSet's 10-minute step failed, and the Deployment passed its progress
deadline. What each object reported is the table in the specification, §7, "While OpenBao is not set up".
[`states.tsv`](evidence/20261224-slow-openbao-init/states.tsv) holds each distinct status with when it was first
seen, until when, and how often.

- The ResourceSet tried three times. It reported `ReconciliationFailed` for about 2 seconds at 603 s and at
  1205 s after the apply, and started again at once. The third attempt was running at the set-up and succeeded.
- With `setup: job` the Job's pod stayed `ContainerCreating` with `FailedMount` until the root token Secret
  existed. The Job completed 46 s after the Secret was made.

## Nothing else was done

- The API server's audit log holds no write by the administrator, anywhere in the cluster, from each set-up to
  ready, except the script's own set-up commands: `writes-bronzeward.tsv` and `writes-bronzeward-job.tsv`. The
  controllers' writes are not counted, nor any other user's.
- No Flux object carried a reconcile request.
- The Bronzeward and OpenBao pods were the same, with the same restart counts, at the start of the hold, at the
  set-up and when ready: [`restarts.txt`](evidence/20261224-slow-openbao-init/restarts.txt).
- Control: after recovery, one `flux reconcile` and one `kubectl rollout restart` were made on purpose. The same
  checks reported both writes, the request and the new pod:
  [`writes-control.tsv`](evidence/20261224-slow-openbao-init/writes-control.tsv).

## Found: the database reports ready too early

In both installations `migrate` had restarted twice before the hold began. The Kustomization
`bronzeward-database` reported `Ready` 4 to 5 seconds after the apply; the PostgreSQL pod was ready at 43 and
45 seconds. `migrate` succeeded on its third start, at about 51 to 54 seconds. The cause is **not proven**: the
logs of the failed starts were gone when the script asked, so it is read from the times alone. It healed by
itself and nothing was changed here. It is noted on
[ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612#issuecomment-8032112662).

## Reproduce

```sh
bash scripts/test/slow-init-cluster.sh WORK    # WORK: a new, empty directory on disk
```

[The script](../../../scripts/test/slow-init-cluster.sh) builds the images, creates the cluster, runs the test
and removes both. This run took 32 minutes. It is not a CI job: it needs a privileged cluster.

The files in [`evidence/20261224-slow-openbao-init/`](evidence/20261224-slow-openbao-init/) are the run's own,
with `SHA256SUMS`; paths on the machine read `WORK` and `REPO`. The script's last step scans them for every
secret value of the run and for local names, and passed. `run.log` ends before that step's result. The two
`migrate-*.log` files hold only the message that the earlier container's log was not available. The times in
`run.log` and the other files are UTC.

An earlier run the same day failed on two faults in the test's own checks; nothing from it is used here.

## Limits

- One run, one timing per installation.
- A hold of hours was not run. By the source, the ResourceSet's pause after a failed attempt doubles up to 15
  minutes, so recovery after a long hold could take that much longer. Not measured.
- **Not tested:** upgrade, rollback, removal, the route through a gateway, the signed artifact
  ([ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612)), the static seal through the
  ResourceSet, an external OpenBao or PostgreSQL, OpenBao sealed again while Bronzeward runs, and sign-in by a
  person.
- No person typed the commands: the script fed them to the pod, unsealed with `bao write sys/unseal` and asked
  `init` for JSON.

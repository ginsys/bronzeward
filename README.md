# Bronzeward

Bronzeward keeps the configuration of your Talos Linux machines under change control. You bring in what your cluster runs today, edit it in shared pieces, and each machine's change is approved before it is sent. When a machine no longer matches what was applied, Bronzeward tells you, and you choose to keep that change or undo it.

## What it does

- **Import** a running cluster from its `os:admin` talosconfig. Reading changes nothing on your machines. Secrets are replaced by references and their values are stored in OpenBao; you mark any secret it did not recognise.
- **Edit** shared pieces of configuration (fragments and profiles), and use them on several clusters.
- **Publish** a release: the configuration Bronzeward builds and checks for each machine imported in your draft or already running a release. No configuration is sent.
- **Approve and apply.** A person approves a machine's change and starts it, or a rule written in advance approves changes to worker machines. A change is applied without a reboot.
- **Watch for drift**: a machine that no longer matches what was applied. Freeze it, keep the change in a new release, or go back to the release you wanted.

You work in a web console or with the `bronzewardctl` command. People sign in through your identity provider; scripts use tokens.

## What you need

- Talos 1.14 clusters that the server can reach on each node's Talos API (tested with 1.14.7).
- PostgreSQL and OpenBao, which you run and back up.
- An OpenID Connect identity provider. Zitadel is the one tested.

## Limits today

- Releases are pre-releases. [Download](https://github.com/ginsys/bronzeward/releases) one and [verify it](docs/operator/clients/install.md#verify-a-release), or build it from source.
- It manages clusters that already run. It does not install, upgrade or reset machines.
- It applies only changes that need no reboot, one machine per plan.
- Applying to a control plane machine is not covered by the acceptance tests.
- One PostgreSQL and one OpenBao. Other setups of them are not tested.
- Several Bronzeward servers can share one database, and an update without a stop is the normal way from the first release on. Both are tested in CI only.
- Installing on Kubernetes is not ready.
- It is not claimed to be ready for production.

## Start

1. Try it on a throwaway test cluster in Docker: the [walkthrough](docs/operator/walkthrough.md).
2. Run it with your own services: [server setup](docs/operator/README.md).
3. Use it: the quick starts for the [command line](docs/operator/clients/quick-start-cli.md) and the [web](docs/operator/clients/quick-start-web.md).

Licensed under [Apache 2.0](LICENSE).

Sending a change from outside? Read [Before you open a pull request](CONTRIBUTING.md#before-you-open-a-pull-request) first. Working on Bronzeward: [Contributing](CONTRIBUTING.md), [Architecture](ARCHITECTURE.md), [specification index](docs/spec/README.md).

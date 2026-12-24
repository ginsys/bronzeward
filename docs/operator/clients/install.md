# Install the clients

This page says how to get the command-line client `bronzewardctl` and the web files the browser
client is served from. Read it first: every other page of the client guide assumes the client is
installed. (Words such as "context" are explained in [the word list](terms.md).)

Releases are pre-releases, published on
[GitHub Releases](https://github.com/ginsys/bronzeward/releases). This page says what a release
carries, how to check what you downloaded, and how to build the same archives from a checkout.
Nothing here says that a release is ready for production or supported.

Your administrator needs the server too. This page covers the client and shows where the other
two are described.

## What a release carries

A release is one set of seven archives, a list of its container images and a checksum file. The
archive names come from `scripts/release/check-build.sh` (lines 18-22), which checks every build
against this list.
`<version>` is the tag without its leading `v`.

| File | What it is | Who needs it |
|---|---|---|
| `bronzewardctl_<version>_linux_amd64.tar.gz`, `..._linux_arm64.tar.gz` | the command-line client for Linux | an operator on Linux |
| `bronzewardctl_<version>_darwin_amd64.tar.gz`, `..._darwin_arm64.tar.gz` | the command-line client for macOS | an operator on a Mac |
| `bronzeward_<version>_linux_amd64.tar.gz`, `..._linux_arm64.tar.gz` | the server | the administrator |
| `bronzeward-web_<version>.tar.gz` | the web files, a ready web server configuration and an example client configuration | the administrator ([hosting](../deployment/hosting.md)) |
| `images.txt` | the two [container images](../deployment/hosting.md#container-images) of the release, by digest | whoever deploys on containers |
| `SHA256SUMS` | one checksum for each file of the release: the files above and the bill of materials files below | everyone who verifies |

Each client and server archive also holds `LICENSE` and `THIRD_PARTY_NOTICES.txt`.
The release workflow (`.github/workflows/release.yml`) builds the archives with the shared Go build
workflow of ginsys/.github (`build-go.yml`) and adds a software bill of materials file for each
archive (`<archive>.spdx.json`) in `.github/workflows/release-sbom.yml`. The shared publish
workflow of ginsys/.github (`publish-github.yml`) adds a signature bundle for `SHA256SUMS`
(`SHA256SUMS.sigstore.json`) and a build attestation (a signed statement of how the file was built)
for each file `SHA256SUMS` lists. It publishes them as a pre-release that is never marked as the
latest release.

## Build the same archives today

You can build every archive from a checkout of this repository. The result has the same names
and the same checks as a release, with a version you choose. Use a version that cannot be mistaken
for a release, such as `v0.0.0-dev`.

You need the tools the repository pins in `mise.toml` (run `mise trust` once in a fresh checkout,
because mise refuses an untrusted `mise.toml`, then `mise install`), and `python3`,
`tar` and `curl` from your system. The build writes `dist/` and `build/`, which Git ignores. It builds
every platform, so it takes a while.

**What the output blocks on this page are.** A block that shows output shows its shape, read from
the source and the checks the repository runs. This page does not claim that a run printed it.
A block marked to run is run by the `doc-blocks` job of the `CI` workflow on every pull request
(`scripts/release/run-doc-blocks.sh`): the first two on the host, the others in a clean container.
The job fails when one of them exits with an error. It does not compare any output with the
blocks shown on this page.

```bash {.bw-run .bw-host}
BW_VERSION=v0.0.0-dev mise run package
```

The command ends with the list of archives in `dist/`. Next, check each archive against its
checksum. `sha256sum --check` reads `SHA256SUMS` and says `OK` or `FAILED` for every file. The
parentheses keep your shell in the directory you started in.

```bash {.bw-run .bw-host}
( cd dist && sha256sum --check --strict SHA256SUMS )
```

```text
bronzeward-web_0.0.0-dev.tar.gz: OK
bronzeward_0.0.0-dev_linux_amd64.tar.gz: OK
bronzeward_0.0.0-dev_linux_arm64.tar.gz: OK
bronzewardctl_0.0.0-dev_darwin_amd64.tar.gz: OK
bronzewardctl_0.0.0-dev_darwin_arm64.tar.gz: OK
bronzewardctl_0.0.0-dev_linux_amd64.tar.gz: OK
bronzewardctl_0.0.0-dev_linux_arm64.tar.gz: OK
```

A checksum proves that the file you hold is the file the checksum list names. It does not prove who
made the list. For a release, the signature in the next section proves that. A build you made
yourself needs no signature: you made it.

## Verify a release

Run these in an empty directory, in this order. They check the Linux amd64 client of
`v0.1.0-alpha.1`; change `V` and `F` for another release or file. Step 5 is only for a client
archive for your own platform. You need `curl`, `sha256sum`, `cosign` (these
commands were run with 3.1.7) and a signed-in `gh`.

1. Download the archive, `SHA256SUMS` and its signature bundle:

   ```bash
   V=0.1.0-alpha.1
   F=bronzewardctl_${V}_linux_amd64.tar.gz
   for f in "$F" SHA256SUMS SHA256SUMS.sigstore.json; do
     curl -fsSLO "https://github.com/ginsys/bronzeward/releases/download/v$V/$f"
   done
   ```

2. Check the signature of `SHA256SUMS`. `cosign` answers `Verified OK`.

   ```bash
   cosign verify-blob --bundle SHA256SUMS.sigstore.json \
     --certificate-identity-regexp '^https://github\.com/ginsys/\.github/\.github/workflows/publish-github\.yml@[0-9a-f]{40}$' \
     --certificate-oidc-issuer-regexp '^https://token\.actions\.githubusercontent\.com$' \
     --certificate-github-workflow-repository ginsys/bronzeward \
     --certificate-github-workflow-ref refs/heads/main SHA256SUMS
   ```

   The signer is the shared publish workflow of ginsys/.github, which other repositories can call
   too. The two `--certificate-github-workflow-...` options tie the signature to Bronzeward: they
   require that a run of this repository on `main` called it. Keep both. The identity ends in the
   commit of the shared workflow, `dc021bb4fc862447e0810d095dd28ece7507ad8e` for
   `v0.1.0-alpha.1`. It changes when this repository moves its pin, so the command accepts any
   commit.

3. Check the archive against `SHA256SUMS`. You downloaded one archive, so check only its line.
   The `[ *]` accepts both markers the file may use before the name, and `${F//./\\.}` makes each dot
   of the name match only a dot. If the file has no line for the archive, the command fails at `grep`,
   because some `sha256sum` programs accept an empty list.

   ```bash
   line=$(grep -E "^[0-9a-f]{64} [ *]${F//./\\.}$" SHA256SUMS) &&
     printf '%s\n' "$line" | sha256sum --check --strict -
   ```

4. Check the build attestation of the archive. The command ends with exit status 0. Without
   `--signer-workflow`, `gh` refuses it, because the signer is not a workflow of this repository.

   ```bash
   gh attestation verify "$F" --repo ginsys/bronzeward \
     --signer-workflow ginsys/.github/.github/workflows/publish-github.yml
   ```

5. Unpack the client and run it:

   ```bash
   tar -xzf "$F" bronzewardctl
   ./bronzewardctl version
   ```

   With no server configured yet, it prints its own version and ends with exit status 1. That is
   the expected result:

   ```text
   Client  bronzewardctl v0.1.0-alpha.1, needs API revision 44 or later
   Server  unknown
   bronzewardctl: no context selected: add one with bronzewardctl context add
   ```

If step 2, 3 or 4 fails, do not use the archive. If you cannot run `cosign`, you can still use the
checksum check. Then you trust whoever gave you `SHA256SUMS`.

## Install the command-line client

Unpack the archive for your system and put `bronzewardctl` on your `PATH`. This puts it in
`~/.local/bin`. Check that this directory is on your `PATH` (`echo "$PATH"`); if it is not, add it
to your shell's start-up file.

```bash {.bw-run}
mkdir -p ~/.local/bin
tar -xzf dist/bronzewardctl_0.0.0-dev_linux_amd64.tar.gz -C dist bronzewardctl
install -m 0755 dist/bronzewardctl ~/.local/bin/bronzewardctl
```

Use the archive for your system and version. The archive also holds `LICENSE` and
`THIRD_PARTY_NOTICES.txt`; read them before you use the client.

Check that it starts. At this point you have no context, which is the server your client talks to
([contexts](contexts.md) explains them). So the command prints the client's part and then stops
with exit status 1, which the [reference](cli-reference.md#global-flags-and-exit-codes) lists as
"refused or failed". That is the expected result here.

```bash
bronzewardctl version
```

```text
Client  bronzewardctl v0.0.0-dev, needs API revision 44 or later
Server  unknown
bronzewardctl: no context selected: add one with bronzewardctl context add
```

`bronzewardctl context list` also works with no server and exits 0. It prints a header and no rows.

```bash {.bw-run}
bronzewardctl context list
```

```text
CURRENT  NAME  SERVER  CREDENTIAL
```

## Next

- Your administrator hosts the web files and the server: [hosting](../deployment/hosting.md),
  [identity provider](../deployment/identity-provider.md) and [upgrade](../deployment/upgrade.md).
- To reach a server: [contexts and TLS trust](contexts.md).
- A first read from the command line: [quick start for the command line](quick-start-cli.md).
- A first read in a browser: [quick start for the web](quick-start-web.md).

# Contributing

## Before you open a pull request

- Pick an issue that is open and that nobody works on. For anything bigger than a small repair, ask in the issue first.
- Keep one pull request open at a time.
- With [mise](https://mise.jdx.dev/) installed, run `mise trust` and then `mise run go` (about 10 minutes the first time), or `mise run docs` for a change to documentation only (it needs Python 3.9 or newer with PyYAML 6). Give the result in the pull request. If you cannot run it, say why.
- Neither needs PostgreSQL, OpenBao or Docker; our checks run the rest.
- Add one file in `changelog.d/` ([format](changelog.d/README.md)). A check fails without it; we lift the check for a change that needs no entry.
- By opening a pull request you state that you may give us this work under the project's licence, Apache-2.0 ([LICENSE](LICENSE)).

## Changes written with AI

You may use AI tools. We use them too. We ask three things:

1. Name the tool, and say what you checked yourself.
2. Make sure that you understand the change. We ask one question about it, and we expect an answer in your own words.
3. Do not send changes to the build, CI, dependencies, logins or permissions. Open an issue instead. We write such a change ourselves and give you credit for the idea.

We ask the same when a change looks automated and does not say so. If we get no answer in 14 days, we close the pull request. Reply on it when you have time, and we open it again.

## How we review

A maintainer reads every change from outside: first its security, then whether it fits the design, is correct and tested, keeps existing users working, and can be maintained by us. The checks start only after a maintainer allows them. A new push needs a new look. We may ask for changes, or make the repair ourselves with credit to you.

---

The rest of this page is how we work ourselves.

Work from a GitHub issue with an explicit objective, scope, exclusions, deliverables, acceptance criteria and verification method. Accept responsibility before assigning yourself. Refine incomplete work before implementation; an issue's existence is not implementation readiness.

## Authority

| Information | Authority |
| --- | --- |
| Work scope, acceptance criteria, ownership and completion | GitHub issue |
| Blocking relationships | Native GitHub dependencies |
| Delivery grouping and completion criteria | GitHub milestone |
| Architecture and product constraints | [Current main design](https://github.com/ginsys/bronzeward/blob/main/docs/design/Talos_Configuration_and_Machine_Management_Design.md) |
| Detailed PoC contracts | [Specification index and reserved contract locations](docs/spec/README.md), produced during [milestone 02](https://github.com/ginsys/bronzeward/milestone/2) |
| Code layout and package boundaries on `main` | [ARCHITECTURE.md](ARCHITECTURE.md) |
| Reproducible experimental evidence | Repository research documents and prototypes |
| Historical discussion | [Historical report](docs/design/research/20260906-design-discussion-and-peer-review.md) |

Do not maintain parallel status checklists in repository documents or chat. Issue acceptance criteria belong in the issue; native dependencies alone define blockers. Body links explain design references and outcomes rather than duplicating a dependency checklist. Permanent decisions must not exist only in chat. Accepted design changes update the relevant authoritative document in the same change as their implementation.

The working design is not an implementation specification or proof of passing experiments. Keep observed evidence, proposed behavior and unsupported behavior distinct. The first PoC selects one database/provider profile after investigation. Do not assume every investigated option is supported.

## Delivery terminology

| Design terminology | GitHub delivery grouping |
| --- | --- |
| Phase 0: evidence before implementation contracts (§18.1) | [01 - Feasibility evidence](https://github.com/ginsys/bronzeward/milestone/1) |
| “milestone-1 specification” (§18.1) | [02 - PoC specification](https://github.com/ginsys/bronzeward/milestone/2) |
| Phase 1 / “first milestone”: configuration control (§18.2) | [03 - Working configuration-control PoC](https://github.com/ginsys/bronzeward/milestone/3) |
| Operator clients for the Phase 1 scope (§11.3); not a design phase | [04 - Operator experience: CLI and web UI](https://github.com/ginsys/bronzeward/milestone/4) |

The [design's configuration-control scope](docs/design/Talos_Configuration_and_Machine_Management_Design.md#182-phase-1---configuration-control-on-an-existing-cluster) owns acceptance and exclusions. GitHub milestone numbers do not renumber the design phases.

## Triage and labels

Use the work-item form. Select investigation, decision, specification, implementation or validation; during triage apply exactly one corresponding `type/investigation`, `type/decision`, `type/specification`, `type/implementation` or `type/validation` label. A form dropdown does not dynamically apply a label.

During triage, require investigations to describe alternatives and the decision their evidence enables. That field is optional at submission so other work types can omit it; incomplete investigations need refinement before work starts. Outcome links are optional and describe enabled decisions or artifacts, never a second blocker list. Form-generated headings may use `###` while seeded bodies use `##`; section names and meaning are the contract, not heading depth.

The label set is managed from [ginsys/.github](https://github.com/ginsys/.github) (`standards/labels.json`); its daily audit reports drift and a manual apply deletes labels it does not know. Issue open/closed state is authoritative for completion. Use `status/in-progress` when accepted work is underway and `status/needs-review` when it awaits review; these two labels are mutually exclusive. Use `status/needs-refinement` while implementation detail or acceptance verification remains incomplete. It may coexist with either workflow label. Add one or more `area/` labels during triage for the design component or repository concern the work touches; a new `area/` value is created live to unblock triage and back-filled into the label registry in the same unit of work.

Refine or subdivide incomplete implementation and acceptance issues with concrete contracts and checks before removing refinement labels. Preserve native dependencies and acceptance coverage when subdividing. Stable `bronzeward-key` markers identify seeded issues and must not be changed or duplicated. Preserve human edits.

Bronzeward is licensed under the [Apache License 2.0](LICENSE), and contributions are under the same licence.

## Evidence and closure

Investigations compare alternatives and identify the decision their evidence enables. Record exact tool versions, synthetic inputs, reproduction commands, expected/observed outcomes, failure cases, limitations and recommendations in landed research documents and minimal prototypes. A negative finding can close an investigation; resulting decisions and remediation remain separately tracked. A review cannot declare a required safety property feasible without supporting evidence.

Implementation follows finalized contracts and includes meaningful verification of applicable success, rejection, interruption and recovery behavior. Update code and related documentation together. Closure requires every specified acceptance criterion, the required evidence and landed artifacts, assessed by the owner or designated reviewer. An open draft PR or a local passing check alone is not closure evidence.

The [PoC compatibility investigation](https://github.com/ginsys/bronzeward/issues/5) defers Upgrade/LifecycleClient execution testing; full design experiment E3 is not claimed complete. The [specification review](https://github.com/ginsys/bronzeward/issues/20) disposed of it: the transition tests are deferred to the machine-lifecycle phase as a named acceptance item ([design §18.3](docs/design/Talos_Configuration_and_Machine_Management_Design.md#183-phase-2---machine-lifecycle)), and the [review report](docs/design/research/20260927-poc-specification-review.md#8-e3-disposition) records the disposition. PoC compatibility evidence does not complete E3.

## Change and review workflow

1. Prepare a scoped change on a feature branch; preserve unrelated work and keep the default branch unchanged.
2. Run the [documentation checks](#documentation-checks) and any checks required by the issue, then review the actual diff against the current design/specification. Record exact checks and limitations.
3. Open a draft PR stating the problem, scope, linked issues, validation evidence and outstanding limitations. Include related documentation in the same PR; a PR that changes what the map, flows, rules or boundaries in [ARCHITECTURE.md](ARCHITECTURE.md) say updates that file in the same PR.
4. Have the owner or designated reviewer assess correctness, scope, safety, evidence and documentation. Record findings and resolve them or explicitly record an accepted disposition.
5. Complete required evidence before seeking readiness or merge authorization. The owner may merge their own PR after review. Agents require explicit authorization to change PR readiness, merge or change branch protection.

Every PR runs the `CI` workflow (all of it unless the diff holds release files only, see below: documentation checks, the [documentation site](#documentation-site) build, `actionlint`, the Go build, vet, format and test checks, `go-db` (the root module's tests against PostgreSQL and OpenBao service containers; among them the client journey pages' command blocks marked `{.bw-run .bw-db}`, each run from its page against a test server with a Talos stand-in and the source-built client, and the task fails when a marked block has no record of running), `previous-release` (the previous release's database tests on the next release's schema, `scripts/ci/previous-release.sh`: the previous release is the highest release tag, and this tree until there is one; `internal/migrate`'s tests are left out; then each release's command line against the other's server), `previous-release-web` (each release's web console against the other release's server, in Chrome: the sign-in, the machine list and one saved fragment, `scripts/ci/previous-release-web.sh`), `idp` (the sign-in self-test against the test identity provider), `browser-auth` (the signed-in browser cases, one job per browser: Chrome, Edge, Firefox and Firefox ESR), the web step check (`web/e2e/doc-steps.test.ts`, run with the unit tests of the `web` job: each numbered web step of the operator pages has a browser case tagged with its step, and each tag names a step; it reads the case sources, not a run, so a case that a browser skips at run time passes it), conventional-commit subjects, action pins, and the packaging check: the release archives built twice by `mise run package` and compared, each build's binaries checked for this commit and version, and the web tarball served through its rendered Caddy configuration and through the web container's variant of it, the two container images built from each of those builds with the same digests and checked restricted, never pushed (`images`, `mise run images`), and the operator pages' blocks marked to run (`doc-blocks`: a fresh build at `v0.0.0-dev` installed in a clean container, the pages' commands run against a disposable server by `scripts/release/run-doc-blocks.sh`; the build's web files are served over TLS under a private certificate authority, so that a context is added from `bronzeward-client.json` and signs in with the device flow, which the fixture issuer approves by itself; in container blocks the pages' `https://bronzeward.example.com` is replaced by that host's address), and the CLI cases on the packaged binaries (`packaged-cli`: the conformance cases TLS-01, TLS-02, COMP-01 and COMP-02 and the version cases of `internal/clitest`, run by `scripts/release/run-packaged-cli.sh` on the linux/amd64 `bronzewardctl` and `bronzeward` of the `package` job's archives, with a wrong expected version planted to fail), and the web cases on the packaged bundle (`packaged-web`: TLS-02 and TLS-03's read case, the footer case and a page's reload for a missing file in Chrome and Firefox, with the page served by the pinned Caddy image from the bundle's own Caddyfile and the test host as the API stand-in, by `scripts/release/run-packaged-web.sh`; the web footer's server version, COMP and TLS-03's write case are not run on it); aggregated as the `checks` context; `packaged-darwin` is not in it, see below) and an advisory Claude review (`PR Review`). Every PR needs a completed hosted review from a recognised producer. The recognised producers are Codex (`chatgpt-codex-connector`), Copilot (`copilot-pull-request-reviewer`) and the advisory `PR Review` job (`github-actions`). A producer that did not run is recorded as not run, never as a review without findings. Review threads must be resolved before merge. Merges are rebase-only through the merge queue: after review, the owner runs `gh pr merge --auto` and the queue lands the PR once `checks` and `PR Review` report on the merged result. Do not claim CI success without an actual run result. Review and merge are separate actions.

A pull request whose whole diff is `VERSION`, `CHANGELOG.md` and `changelog.d/<name>.md` files runs less, and so does its merge queue entry: the release pull request, and any pull request that changes only fragments. Of the `CI` jobs above, only the documentation checks, the site build, `actionlint`, the action pins, the commit subjects (on the pull request, as always) and `checks` still run; the others are skipped, because they read none of these files ([ginsys/bronzeward#1611](https://github.com/ginsys/bronzeward/issues/1611): a release waits 50 minutes for its own pull request). `PR Review` is not part of the skip. The `scope` job decides from the diff alone (`scripts/ci/release-scope.sh`), never from a title, a branch name or an author; where it cannot read the diff, and on a push to `main` or a manual run, it skips nothing. A change that makes one of the skipped jobs read one of these files takes that job out of the skip in the same pull request: remove its `if:` in `ci.yml` and its name from `SCOPED` in the `checks` job. A job that needs `package`'s archives has no `if:` of its own: it leaves the skip only when `package`'s `if:` goes, which takes `package` and every job behind it out, so all their names leave `SCOPED` (`needs-check-test.sh` fails while the two differ).

The `packaged-darwin` job is outside the required checks. It runs the `darwin/arm64` archive of the `package` job on a macOS runner (`scripts/release/run-packaged-darwin.sh`): the archive against `SHA256SUMS`, the install, `version` with the server gone, and a sign-in to a loopback test double (`scripts/release/stub-idp.py`) kept in, read back from and removed from the macOS Keychain, with a wrong expected version planted to fail. It runs no workflow against a live server: the server is Linux only and the runner has no Docker. No job on a macOS runner starts by itself ([ginsys/bronzeward#1607](https://github.com/ginsys/bronzeward/issues/1607)): `packaged-darwin` runs only on a manual run of the `CI` workflow, and the `Keychain` (`keychain.yml`) and `Safari` (`safari.yml`) workflows only on a manual run of their own. A job that did not run is recorded as not run, never as a pass.

Each change adds one file in `changelog.d/` (name `<issue>-<slug>.md`; the format is in its README) instead of editing `CHANGELOG.md`. A release is made only by running the `Release` workflow (`.github/workflows/release.yml`) on `main`, which runs the shared release workflows of ginsys/.github; never push a tag by hand. `VERSION` holds the next version to cut (`v0.N.0-alpha.M`, `-beta.M` or `-rc.M`; `M` may be 0). A real run turns the `changelog.d/` files into the `CHANGELOG.md` section in a release pull request, waits for it to merge, tags the merged commit, builds and checks the archives with the shared Go build workflow, writes their SBOMs, pushes the container images, publishes `deploy/kubernetes/` as a signed OCI artifact (`scripts/release/artifact.sh`; a dry run rehearses it against a registry on the runner), and publishes a pre-release with `SHA256SUMS` signed and each file attested. Its `dry_run`, the default, makes every check, builds and checks the archives, keeps them as a workflow artifact and changes nothing; the `Release dry run` workflow does the same on a pull request that touches the release files. Its `stop` job refuses a real run while the repository has no `LICENSE` or `VERSION` is not a pre-release of that form. A real run also needs the owner's once-per-repository setup: the App `ginsys-release-bot` installed on this repository, the environment `release` (restricted to `main`, holding `RELEASE_APP_ID` and `RELEASE_APP_PRIVATE_KEY`) and auto-merge allowed; without it the shared release job fails when it mints the App token. The `Changelog fragment` check fails a pull request that adds no fragment, unless its branch starts with `dependabot/`, `renovate/` or `release/` or it carries the label `no-changelog` (a change that needs no entry: CI, tests, documentation only).

## Documentation checks

With Python 3.9 or newer and PyYAML 6 installed in your Python environment, run from the repository root:

```sh
python3 scripts/verify-docs.py
git diff --check
git diff --cached --check
```

With [mise](https://mise.jdx.dev/) installed and `origin/main` fetched, `mise run verify` runs everything the `CI` workflow runs except `go-db`, `previous-release`, `previous-release-web` and `idp`, which need running services, and the packaging jobs (with `BW_VERSION=v0.0.0-dev` exported for both, `mise run package`, then `mise run package:check` on a committed checkout; then `mise run hosting`, which needs Docker; and `mise run doc-blocks`, which builds again and needs Docker): the documentation check, the documentation site build, `actionlint` and `shellcheck`, the commit-lint fixture tests, the whole-tree whitespace check, the conventional-commit check on this branch's commits, the [Go checks](#go-code) and the action-pin check (which clones go-kure/.github into the gitignored `upstream/`). `go-db` needs a database and an OpenBao: run `mise run dev-db` and `mise run dev-bao`, then `mise run go-db`.

The verifier reads repository files as UTF-8 and reports file locations relative to the repository root. It checks root guidance and Markdown under `docs/spec/` and `docs/operator/`: inline relative links and anchors, local equivalents of this repository's `blob/main` document links, balanced fenced blocks and trailing whitespace. It also checks issue-form YAML, field names/types/requiredness, disabled blank issues and the CLAUDE delegation.

It also runs the example and credential scan ([ginsys/bronzeward#262](https://github.com/ginsys/bronzeward/issues/262) P12). Every text file under `docs/`, the Caddy configuration rendered from `web/headers.json` and the `packaging/*.example.*` files must hold no PEM private-key block, JWT-shaped string, `bwt_` automation token, `client_secret` value or home-directory path (`/home/<name>/`, `/Users/<name>/`, a Windows `Users` directory in any case, its backslashes escaped or not); a match may run over lines. Write a workstation path as `/home/<user>/`. Host names are checked only in what an operator copies: code under `docs/operator/` (fenced blocks at any indentation, those in a list item or a blockquote included; inline code, also over the lines of one paragraph; and every line indented four or more spaces past the margin, or past the content of the innermost list item still open, which is treated as indented code even where Markdown would not; a line or fence marker indented less than an item's content closes that item, a list item whose marker is followed by five or more spaces starts with indented code, and a tab counts as four spaces), the rendered Caddy configuration and the example files. There, a URL's whole host, a mail domain, a dotted `name:port` or bracketed IPv6 `[address]:port` and an IPv4 address must be `example.invalid`, `example.com` or `localhost` (or a subdomain of one) or `127.0.0.1`. The exceptions are the project's own public addresses, URLs starting `https://github.com/ginsys/bronzeward/`, `oci://ghcr.io/ginsys/bronzeward/` or, as the signer's regular expressions write them, `https://github\.com/ginsys/bronzeward/` and `https://token\.actions\.githubusercontent\.com$`; and the fixture's synthetic values, which are listed in `SYNTHETIC_HOSTS` and matched by exact value, and a host written as a placeholder (`$NAME`, `${NAME}`, `{$NAME}`). A single-label `name:port` such as `db:5432` is not checked: it names no host reachable outside its own network, and a pattern for it would need an allowlist against YAML keys, durations and times ([ginsys/bronzeward#414](https://github.com/ginsys/bronzeward/issues/414)). Prose links are references, not deployment values, and are not host-checked. Images are not scanned, so take screenshots only on the fixture, after the page's text passes. The scan guards against an accidental leak, not against text written to evade it. It reads Markdown line by line rather than with a CommonMark parser, so that `python3 scripts/verify-docs.py` needs no Markdown parser dependency ([ginsys/bronzeward#419](https://github.com/ginsys/bronzeward/issues/419)). It runs before the link checks, and a refusal names the pattern and the line, never the matched text; a link check does not quote a destination that matches a credential or home-path pattern. `scripts/test/verify-docs-scan-test.py` (run by `mise run docs`) plants one sentinel per pattern and code form in a copy of the tree and checks that each one fails without being quoted.

Link checks cover inline links without titles or spaces in their destinations. Titled and reference-style links are skipped and need manual review. Trailing whitespace is rejected, including Markdown's two-space hard line breaks; use a paragraph break instead. The verifier does not fetch external links, verify live tracker state, fully lint Markdown or validate design semantics. Review changed external references and the actual diff separately; for a committed PR, also run `git diff --check <base-commit>...HEAD` using its actual base commit.

## Documentation site

The documentation is published at <https://ginsys.github.io/bronzeward/>, rebuilt from `main` by the `Pages` workflow on every push. It is a [MkDocs Material](https://squidfunk.github.io/mkdocs-material/) site over `docs/`, configured in `mkdocs.yml` with the toolchain pinned in `requirements-site.txt`. With mise and Python 3.10 or newer (the tasks install the toolchain into the gitignored `.venv-site/`):

```sh
mise run site        # strict build into site/, as CI runs it
mise run site:serve  # live preview at http://127.0.0.1:8000
```

Write documentation for GitHub, as before. On the site:

- `nav` in `mkdocs.yml` lists every page: a new page needs a line there, or the strict build fails. Page titles come from each file's first heading; a label in `nav` replaces that title in the menu and the browser tab, not the heading on the page.
- An experiment page always goes under History. A dated report goes under "Research in use" while a specification, an operator page or an open issue rests on it, unless it was written to build or accept the proof of concept; every other dated report goes under History. The site puts a note on each page under History that it is a historical record; the file itself is not changed.
- `docs-map.yaml` also publishes Markdown from outside `docs/` (this file, the README as the home page, [ARCHITECTURE.md](ARCHITECTURE.md), every experiment README and the fixtures README). A new experiment README is picked up by its glob, and still needs its line in `nav`.
- `scripts/site/hooks.py` points links at the published copy: a link to a file under `docs/` or to a mounted file, relative or through `blob/main`, becomes a site link, and any other repository file (code, evidence, a directory) becomes its GitHub URL on `main`. Links in code blocks and inline code are left as written. Anchors keep GitHub's form, including the `-1`, `-2` suffixes of repeated headings, and `mermaid` fences render as diagrams. `scripts/test/site-hooks-test.py` covers the rewriting and the historical note, and runs before each build.
- The build runs with `--strict`: a link to a missing page or anchor fails it, and the CI `site` job reports that on the PR.

## Go code

The implementation is the root Go module (`cmd/`, `internal/`); the Go version comes from `mise.toml`. Its `go.mod` ignores `experiments/`, whose modules are Phase-0 evidence and are checked separately, and the generated `site/`, which `mise run verify` rebuilds while the Go checks run. From the repository root:

```sh
mise run go                                        # the generated-types check, then format, go.mod tidiness, build, vet and test checks (per module, as mise.toml lists them); database tests skip
mise run generate                                  # regenerate internal/client/apitypes from api/openapi.yaml with the pinned oapi-codegen; commit the result with the description change
mise run dev-db                                    # a disposable development PostgreSQL on 127.0.0.1:11432
mise run dev-bao                                   # a disposable dev-mode OpenBao on http://127.0.0.1:11200, root token bw-dev-root-token
mise run dev-down                                  # stop dev-db, dev-bao and dev-idp, which removes them and their data (shared by every worktree on the host; with BW_DEV_INSTANCE, only that instance's)
mise run go-db                                     # the root module's tests against PostgreSQL and OpenBao (BW_TEST_PG_DSN and BW_TEST_BAO_ADDR/BW_TEST_BAO_TOKEN, else dev-db's and dev-bao's, those of BW_DEV_INSTANCE when set); a missing service fails
mise run dev-idp && mise run go-idp                # the sign-in self-test against a Zitadel test provider and dev-db's database (fixtures/README.md); mise run dev-idp-down removes the provider
BW_DEV_INSTANCE=mine mise run dev-db               # instance "mine" of the same services, beside the default ones: see "Several instances on one host" below
mise run build                                     # bin/bronzeward and the fixture issuer bin/oidc-fixture (bin/ is gitignored)
mise run dev                                       # dev-db, dev-bao and build, then migrate, the fixture issuer and serve, as the lines below do by hand, until Ctrl-C
go run ./cmd/bronzeward migrate -config examples/bronzeward.yaml   # apply the embedded migrations and record the installation; run with the server stopped
go run ./cmd/bronzeward serve -config examples/bronzeward.yaml     # the server on 127.0.0.1:8080; try curl -i http://127.0.0.1:8080/livez
go run ./cmd/bronzeward token issue -config examples/bronzeward.yaml -name ci -roles author,publisher -responsible h-all -operator h-all   # prints the token once
go run ./cmd/bronzeward token list -config examples/bronzeward.yaml      # rotate and revoke: see go run ./cmd/bronzeward token
go run ./cmd/bronzeward grant-admin -config examples/bronzeward.yaml -subject h-all -reason dev -operator h-all   # a stored installation-wide admin grant
go run ./fixtures/oidc keygen -out <file>                                # the fixture issuer's key: a synthetic secret, never committed
go run ./fixtures/oidc serve -key <file> -issuer http://127.0.0.1:5556  # the issuer examples/bronzeward.yaml names
go run ./fixtures/oidc mint -key <file> -issuer http://127.0.0.1:5556 -human h-author [-defect expired]
curl -s -H "Authorization: Bearer $(go run ./fixtures/oidc mint -key <file> -issuer http://127.0.0.1:5556 -human h-viewer)" http://127.0.0.1:8080/api/v1/acts
```

### Several instances on one host

`dev-db`, `dev-bao` and `dev-idp` start one fixed set of containers per host, and `dev-down` stops it for every worktree. Two full `go-db` runs on one `dev-db` can fail with "too many clients already". To give each person, agent or worktree its own disposable services, set `BW_DEV_INSTANCE=<name>` (1 to 16 characters of `a-z` and `0-9`, not `pg` or `groups`) on every `mise run` of the tasks `dev-db`, `dev-bao`, `dev-idp`, `go-db`, `go-idp`, `browser-auth`, `dev-down` and `dev-idp-down`. Unset or empty, the default instance's names, ports and commands apply. One `go-db` case, the token mount maximum, retunes the whole OpenBao, so it runs only with a named instance or in CI, and `go-db` says so when it leaves it out.

| | default | `BW_DEV_INSTANCE=<name>` |
|---|---|---|
| PostgreSQL | `bw-dev-pg` on 127.0.0.1:11432 | `bw-dev-pg-<name>` on 127.0.0.1:12000+slot |
| OpenBao | `bw-dev-bao` on 127.0.0.1:11200 | `bw-dev-bao-<name>` on 127.0.0.1:13000+slot |
| Identity provider | `bw-dev-idp`, `-pg`, `-groups` on http://localhost:11080 | `bw-dev-idp-<name>`, `bw-dev-idp-pg-<name>`, `bw-dev-idp-groups-<name>` on http://localhost:14000+slot |
| Provider state | `.dev/idp/` | `.dev/idp-<name>/` |

The default instance's ports are fixed in the 11000 block, which no slot reaches. The slot is `cksum(name) mod 1000` (POSIX `cksum`), so a name gives the same ports on every host. Every port is below 32768, outside the Linux ephemeral range. A default instance started before ginsys/bronzeward#464 still publishes 55433, 58201 and 58280: run `mise run dev-down` and `mise run dev-idp-down`, then start it again. Two names on the same slot share their ports: the second start fails with "port is already allocated", so pick another name. `scripts/dev/instance.sh` holds the whole scheme.

```sh
export BW_DEV_INSTANCE=alice                     # or prefix each command; the second terminal uses another name
mise run dev-db && mise run dev-bao && mise run go-db
BW_DEV_INSTANCE=bob mise run dev-db && BW_DEV_INSTANCE=bob mise run dev-bao && BW_DEV_INSTANCE=bob mise run go-db   # at the same time
BW_DEV_INSTANCE=alice mise run dev-down          # stops alice's containers only; bob's and the default ones keep running
```

`go-db` and `go-idp` use the instance's addresses unless `BW_TEST_PG_DSN` or `BW_TEST_BAO_ADDR` is set. Each instance still needs memory for its PostgreSQL, OpenBao and, for `dev-idp`, Zitadel with its own PostgreSQL. `mise run dev` is for the default instance only and refuses when `BW_DEV_INSTANCE` is set, because `examples/bronzeward.yaml` names the default `dev-db` and `dev-bao`. `mise run browser` needs no database, OpenBao or provider, and the browser tests' own fixed ports (including `browser-auth`'s) are not part of the instance. The fixture scenarios (`fixtures/scenarios/s*`) and `scripts/test/s2-publication-evidence-test.sh` still use the default instance's addresses, whatever `BW_DEV_INSTANCE` says.

Publication reads every covered node through the executor before compilation and
retains the observation on each release machine. An offline node or unreadable
identity/version blocks publication, including first adoption; a prior observation
cannot substitute. The compiler receives no Talos credentials. See
[persistence and API §6.1.1](docs/spec/persistence-api.md#611-publication-observations)
for commit checks, interruption and evidence limits.

`examples/bronzeward.yaml` is the development configuration, matching `mise run dev-db`. A deployment writes its own. `mise run dev` keeps the issuer's synthetic key in the gitignored `.dev/oidc.key` and prints a `mint` line that uses it. The server refuses to start unless the database holds its migrations, unedited, and admits its schema version (run `migrate` first). The schema froze with `v0.1.0-alpha.1`, the first published release: a schema change adds a migration in `internal/migrate/migrations/` and never edits, renames or removes a released one, not even a comment (the header of `0001_schema.sql` still calls itself unreleased for that reason), and `scripts/release/schema.sh` refuses such a change. A database migrated from another version of a migration is refused; in development, recreate it (`mise run dev-down`, then `mise run dev-db`) ([persistence-api.md §11](docs/spec/persistence-api.md#11-migrations) rule 6). It listens on plain http: clients reach the API over HTTPS terminated in front of the server, and the hop behind that is the deployment's choice ([persistence-api.md §9.1](docs/spec/persistence-api.md#91-conventions)). Every request but `GET /livez` authenticates. `GET /api/v1/acts`, `POST /api/v1/identity-revocations`, stored role grants (`POST` and `GET` on `/api/v1/grants`, with its items, and `POST /api/v1/grants/{id}/revocations`; [persistence and API §10.6](docs/spec/persistence-api.md#106-stored-grants)), standing approval rules (`POST` and `GET` on `/api/v1/approval-rules`, with its items, and `POST /api/v1/approval-rules/{id}/revocations`; plan creation approves a plan that fits a rule, [persistence and API §10.3.3](docs/spec/persistence-api.md#1033-standing-approval-rules)), inventory (`POST` and `GET` on `/api/v1/clusters` and `/api/v1/machines`, with their items, a machine's Talos endpoint replacement, `POST /api/v1/machines/{id}/talos-endpoints`, and its recorded observations, `GET /api/v1/machines/{id}/observations`, each with its start and what it read or why not, never a configuration or its digest), draft creation and reading (`POST` and `GET` on `/api/v1/drafts`, with its items), draft editing under the draft's ETag (`PUT` and `DELETE` on a draft's `fragments/{name}`, `profiles/{name}` and `assignments/{machine}`, and `POST /api/v1/drafts/{id}/discard`), the source reads (`/api/v1/fragments`, `/profiles` and `/assignments`, with their items, revisions and `-revisions/{id}`), publication (`POST /api/v1/drafts/{id}/publications`, `202` with a `publish` operation), release reads (`GET` on `/api/v1/releases`, its items and `/api/v1/releases/{id}/machines/{m}/review`), plan creation and reading (`POST` and `GET` on `/api/v1/plans`, with its items; a duration the request leaves out is `execution.planDefaults`), dependency reads (`GET` on `/api/v1/dependencies`, optionally `?class=`, its items with their `/releases` and `/alerts`, and `/api/v1/dependency-alerts`), ingestion (`POST /api/v1/ingestions` with `source: document` or `source: machine` and no declared references, optionally with `review: true` under encrypted staging, which pauses the run once its envelope is stored, `GET /api/v1/ingestions/{id}`, the operator review of a paused ingestion, `GET /api/v1/ingestions/{id}/review` and `POST /api/v1/ingestions/{id}/marks`, which re-extracts the staged document with the marks and pauses again, `POST /api/v1/ingestions/{id}/continuations`, which runs the draft transaction from the staged envelope, `POST /api/v1/ingestions/{id}/abandonments` and `POST /api/v1/ingestions/{id}/takeovers`, which resumes an encrypted claim whose lease lapsed from its staged envelope) and `GET /api/v1/operations/{id}` are served. An ingestion start and a publication need `provider` and `ingestion` configured, and answer `503` otherwise; every server with both runs a publish worker, which claims queued and lapsed `publish` jobs under the `ingestion` timers, compiles and encrypts under the compiler identity, and commits the release ([persistence-api.md §5.1](docs/spec/persistence-api.md#51-fences-and-claims)); a `source: machine` ingestion reads the cluster's Talos access from the provider and dials the machine's recorded endpoint; the server also reads that access under the executor identity (`provider.executorTokenFile`) for an observation, which dials a plan's route or the machine's current endpoint through the same read-only Talos client and records its start before any read ([execution-recovery.md §4.1](docs/spec/execution-recovery.md#41-timeline-content)); every server with both and an executor token runs an adoption loop, which, after each approval and every `ingestion.heartbeat`, takes an `evidence` observation for each approved adopt plan whose machine's scope is open and records its adoption (T6) relying on it, retries no sooner than `ingestion.lease` later when the node could not be read, and stops at a refusal, which is a refusal entry on the machine's timeline ([execution-recovery.md §6.3](docs/spec/execution-recovery.md#63-adopt)); such a server also runs a drift loop, which one `execution.driftInterval` after startup and every interval after that (default 5 minutes) takes a plan-less `drift` observation of each machine that has an `Applied` and an open scope, and whose recording transaction opens, updates or closes the machine's drift record ([execution-recovery.md §6.1](docs/spec/execution-recovery.md#61-detection)); every server sweeps due staging claims once at startup and then every `ingestion.sweep`, or every minute without an `ingestion` block, since another instance on the same database may have left claims behind. Every server with `provider` configured also runs the dependency monitor ([dependency-monitor.md](docs/spec/dependency-monitor.md)): under the metadata identity only (`provider.metadataTokenFile`, which reads metadata and no value), it classifies every provider object version a release references in passes, one dependency after another with each provider request bounded at 10 seconds, each pass starting 60 seconds after the previous one started or at once if that one took longer (§6.1), so a pass over many unreachable dependencies takes longer than a minute; the pass that first observes `lost`, `blocked`, a regression to `unknown` or a scheduled deletion alerts on it, and while a dependency stays `unknown` it alerts again on the first pass at least 15 minutes after it became `unknown` or was last alerted so (§6.2), so long passes delay every alert; and the read routes serve a class as `stale` once it is more than three intervals old (§6.3). These timings are the monitor's defaults and take no configuration. Each alert is a `dependency_alert` row and one JSON line on standard error with `"event":"dependency-alert"` and the row's fields, written at least once by whichever instance logs next (§7.1). Silence is not health: every instance runs a watchdog once per interval, which raises `monitor-stalled` when it finds three intervals without a pass's progress, `GET /api/v1/dependencies` carries the last completed pass's time, and a server that is down raises nothing, so its liveness is the deployment's to watch (§6.3). A `retained` class never admits a dispatch: publication classifies each pinned version afresh and execution checks access at use (§8). Every other route of the API contract is routed and role-checked, and answers `501 not-implemented` until the issue that owns it lands. `internal/auth` and `internal/api` are exercised by `mise run go-db`, as are `internal/provider`'s policy tests: they run the committed fixture policies (`fixtures/openbao/policies`) against dev-mode OpenBao through child tokens, not the fixture's own server or tokens.

## Running two browser runs side by side

Each real-browser run (`mise run browser`, `mise run browser-auth`) takes a block of 16 ports from `BW_E2E_PORT_BASE`: `16000+16*n` with `n` from 0 to 249, default `16000`. A `browser-auth` run also needs a dev instance of its own (`BW_DEV_INSTANCE`), with its dev-db and dev-idp. Two runs on one host need two checkouts, for example two worktrees, because `.dev/`, `web/dist` and `web/e2e/out` belong to the checkout. In each checkout, export the two settings once and run the tasks:

```sh
export BW_DEV_INSTANCE=a BW_E2E_PORT_BASE=16000   # in the second checkout: BW_DEV_INSTANCE=b BW_E2E_PORT_BASE=16016
mise run dev-db && mise run dev-idp && mise run browser-auth
```

dev-idp registers `http://localhost:$BW_E2E_PORT_BASE` as the provider's web origin. If its provider runs already with another web origin, dev-idp refuses: run `mise run dev-idp-down` first. `browser-auth` refuses to start when the provider's web origin is not its page. The WebDriver drivers choose free ports of their own, outside the block. The [fixtures README](fixtures/README.md#test-static-host) lists the port of each listener.

## Running S0 locally

Acceptance-plan scenario S0 runs against the [fixtures](fixtures/README.md), which need Docker, not CI's runner. Each mode starts from a fresh fixture:

```sh
mise run dev-db && mise run dev-bao           # go-db's database and OpenBao, for S0 step 1
fixtures/bin/up && fixtures/scenarios/s0 run  && fixtures/bin/down   # steps 1, 2, 3, 5 and the schema negative controls
fixtures/bin/up && fixtures/scenarios/s0 walk && fixtures/bin/down   # step 4's denied walk and the identity revocation
```

Step 1's suites run in a fresh clone of the commit the server image was built from, made with no git configuration but the clone's own and run with only the environment variables they need (locations, locale, Go, `BW_TEST_*`, proxies), with git's default attributes files, hooks, templates and mise's global and system configuration off, so nothing in the working tree or your git or mise configuration, and no other variable of yours, reaches what they test; it needs network access for `upstream-sync` and the site's Python packages. Each run writes its checks to `fixtures/.state/evidence/s0-<mode>-<utc>/s0.tsv`, the commands they ran with their exit statuses to `commands.tsv`, with the logs they read, and scans that directory for synthetic secrets. `down` deletes `.state`: copy the directory out first to keep it.

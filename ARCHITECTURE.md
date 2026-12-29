# Architecture

How the Bronzeward code is laid out, as it is on `main`. For what it must do and why, read the design and the specification, linked below.

## 1. What this is

Bronzeward is a server, a web console and a command-line client that keep the configuration of Talos Linux machines under change control: import it, edit it, publish it, approve it, apply it, and watch for drift. The [main design](docs/design/Talos_Configuration_and_Machine_Management_Design.md) owns the architecture and the product constraints; this file describes how the code is laid out to meet them.

## 2. Map

"Must not" is stated only where an import fact or a test shows it (section 4).

| Path | Owns | Must not |
| --- | --- | --- |
| `cmd/bronzeward` | The `serve` command, and `migrate`, `check-library`, `token`, `grant-admin`, `orphans` and `version` | |
| `cmd/bronzewardctl` | The operator's command line, over the HTTP API | Link a server package, except `internal/talos/discover` |
| `api/` | `openapi.yaml`, the HTTP contract | |
| `web/` | The browser console (Vite). `web/src` holds page components (`.tsx`) and logic (`.ts`). Reads of the Bronzeward API go through `request.ts`, writes through `write.ts`; sign-in (`auth.ts`, `userinfo.ts`) calls the identity provider directly. `web/src/talos-schema/<contract>.json` is the pinned machinery module's configuration schema, copied by `mise run web-schema` and loaded on demand by `talos-schema.ts`; `internal/compile` tests that it equals the module's file and exists for exactly the supported contracts. `web/src/talos-secret-fields/<contract>.json` is the list of fields the pinned machinery redacts, generated from that schema by `mise run web-secret-fields` (the generator and its reflection fill sit in `internal/compile/secretgen`, a package only that tool and its tests import, so the server does not link them), beside a hand-kept `<contract>.addendum.json` of the list's known gaps (what Talos does not mark, and what it redacts inside a free-form object the generator cannot fill); `talos-secret-fields.ts` reads both on demand, the page Configuration reads it for the settings that **Add a setting** offers (`setting-list.ts`), and the fragment editor's form reads it too (it shows no field until the list is loaded, and no value of a field the list or a typed mark takes in: `config-tree.ts` makes such a node carry no value and its raw lines empty, `unmarked.tsx` lists the other text values by path before Save), and `secretgen`'s test fails when the file is stale. `config-tree.ts` reads a stored configuration against that schema into a tree of fields and raw lines, `config-fields.tsx` draws the tree read-only, or as the controls of the fragment editor when given a change handler, `config-edit.ts` is the form's only writer (it replaces the text of one scalar, swaps or deletes the whole lines of rows of a list or a map, or inserts the lines of one new row or pair beside its siblings, at the places the parser recorded and nothing else, and writes only what re-parses to the old documents with that one change), `config-add.tsx` is the add control, which offers only what `config-tree.ts` decided from the whole new path (a path the secret list names takes a reference and nothing below it), for *Go to field* after a refused Save, `position.ts` turns a refusal's path, or the offset of a reference it names, into a document and keys, `config-tree.ts` says which node, Other settings row or document shows that place, and `config-fields.tsx` moves the focus to the element it drew for that object, so no path or name is put in the markup, `mark-follow.ts` rewrites the typed marks after a row move or remove so each still names its row, or holds it back until the person decides, and `parsed-document.ts` derives the tree from the held text of an imported configuration or of a fragment and holds it no longer than that text; the redacted configuration of a release (the release review and the machine page) is drawn from the same tree by `config-sections.tsx`, read-only, with each redaction token a badge from `redaction.tsx` and the text one press away. `handout.tsx` is the one module that saves a protected value: the cluster's talosconfig and kubeconfig, as downloads | |
| `fixtures/`, `conformance/`, `packaging/` | A disposable test environment, the shared client test cases, packaging inputs | |
| `deploy/kubernetes/` | The Kubernetes manifests as plain kustomize directories: `base/` (Bronzeward), `options/` (database, OpenBao and its setup script, exposure), `prerequisites/` and `install/`, the Flux Operator ResourceSet that applies them from parameters: a template that `scripts/release/fill-resourceset.py` fills at a release ([deployment specification](docs/spec/kubernetes-deployment.md)). The release workflow publishes the directory, filled, as the OCI artifact `ghcr.io/ginsys/bronzeward/deploy` and signs it (`scripts/release/artifact.sh`, in a job of `release.yml` itself because the signature names that file). `mise run manifests` builds and validates each directory, and `internal/resourceset` (tests only) renders the filled template and loads what it writes with `internal/config` and `internal/client` | Hold a second copy of the OpenBao policies, which are `fixtures/openbao/policies/` |
| `internal/api` | The HTTP API: sign-in checks, roles and permissions per route, idempotency, transactions, and the background loops (import runner, publish worker, executor, adoption, drift) | Be imported by any package but `cmd/bronzeward` |
| `internal/server` | Builds the HTTP handlers: the API listener's, and the probes' own listener's (persistence-api.md §9.5) | |
| `internal/auth` | Sign-in tokens for people (OIDC) and for services; stores only token digests | |
| `internal/config` | Settings held outside the database | |
| `internal/database` | Opening PostgreSQL | Import another internal package; be imported by any package but `cmd/bronzeward` and `internal/dbtest` |
| `internal/migrate` | The schema: one embedded migration | Import more than `id` |
| `internal/staging` | A staging claim: one import's hold on a draft. It is fenced: each write names the owner and its generation (a number raised at each takeover), and when a newer server instance takes over, the older one's writes are refused | Import another internal package |
| `internal/ingest` | The pure part of an import: parse, find secrets, replace them by references | Import `api`, `staging` or `database` |
| `internal/compile` | Builds one machine's configuration from resolved inputs, and refuses what a node of the cluster's contract cannot decode, against `decodeschema/<contract>.json` (generated from the pinned machinery by `mise run decode-data`; the generator, `internal/compile/decodegen`, reaches the module's internal document registry by `go:linkname` and only that tool and its test import it). Once the library is a minor above the contract it also refuses a value the contract does not know, against `ValueTables`, written by hand: a person reads the difference at each library move. And it refuses a composition whose layers set one of seven keys so that a v1.14 node and such a library keep different values (`merge.go`, written by hand; measured pairs in `experiments/talos-115-release`). It also refuses a setting that one source gives in a deprecated field and another in a newer document (`twoforms.go` and `interfaces.go`, one table; a test reads the pinned module's source and fails on a deprecated field the table does not name). Where Talos refuses such a pair itself, `refused.go` adds which texts hold the two where it can show them, from a table that a test compares with the pinned module. The test of `internal/compile/schemadiff`, which holds no product code, records in `testdata/<contract>.txt` every list of values that differs between the published schemas of the two module versions under its `testdata/probe`, and fails on another difference or pinned module; a value whose meaning changed without a change of a list is not seen. What it renders from the committed inputs of `testdata/rendered/<contract>` is compared with committed output (`rendered_test.go`; `mise run rendered-data` rewrites it) | Import `api`, `staging` or `database` |
| `internal/propose` | Proposals of shared settings: which leaves several machines repeat (classes, `classify.go`) and the result a proposal would give one machine, for the check to compare (`project.go`). It reads stored text and opens no key; the routes `GET /clusters/{id}/proposals` and `POST /drafts/{id}/proposal-acceptances` in `internal/api` derive it again on each request | Import `api`, `staging` or `database` |
| `internal/places` | Decides which text gives a machine each setting, by the place each text stands at and not by an order, and writes the result as one text (`docs/spec/compilation.md` §6.4). Also gives a place's own text with its waiting changes applied (`docs/spec/persistence-api.md` §3.7), which the comparison is to call. Pure. `internal/api/places.go` reads a stored cluster with it, which no route shows yet | Import `api`, `staging`, `database` or `compile` |
| `internal/provider` | The OpenBao client: one role type per identity, with a token file's token, which it renews, or a sign-in with the pod's | Import more than `classify` and `id` |
| `internal/classify` | The one procedure that judges a dependency | Import another internal package |
| `internal/monitor`, `internal/orphans` | The dependency monitor's passes; a report of provider values nothing refers to | |
| `internal/talos` | Reading a node's configuration; the one apply call (`apply.go`), made through the Talos machinery (Sidero's Go client library, `github.com/siderolabs/talos/pkg/machinery`) | Let any other file call the machinery's mutating methods |
| `internal/talos/discover` | Reading a cluster's identity from a talosconfig | Write to a node |
| `internal/talos/signer` | Turning a first key (a document that holds the cluster's Talos CA key, or lets the server fetch it) into that key, and signing every Talos certificate from it, a handed-out talosconfig's included; signing a handed-out kubeconfig from the Kubernetes CA of the stored set | Import beyond its allowlist |
| `internal/client`, `internal/client/apitypes` | The command line's request core; types generated from `openapi.yaml` | Link a server package |
| `internal/contract` | The list of supported Talos contracts and each one's Kubernetes window; adding a cluster, publication and discovery all read it | Import another internal package |
| `internal/id`, `internal/machinename`, `internal/clusterid`, `internal/textdiff` | Identifier format; the machine-name grammar; the standard spelling of a cluster ID; the plan's text diff | Import another internal package |
| `internal/seam`, `internal/baotest`, `internal/dbtest`, `internal/clitest`, `internal/talos/talostest` | Test support: an interruption point, a real OpenBao, a database per test, the command line against a server (tests only), a stand-in node | |

## 3. How data moves

A file named without a directory is in `internal/api`.

**Connect a cluster and import its machines.**

1. `bronzewardctl cluster onboard` reads the cluster's identity from the operator's talosconfig with `internal/talos/discover`. (The console uses `POST /discoveries`.)
2. It records the cluster and each machine (`POST /clusters`, `POST /machines`).
3. It sends the cluster's first key (`firstkeys.go`): a control-plane machine configuration, a secrets bundle or, by default, an admin talosconfig, from which `internal/talos/signer` reads a control plane's configuration. The signer extracts the CA key and the rest of the cluster's Talos secrets set and tries the key at a node, and `internal/provider` stores the set and then the key, each at a path of its own that the signer's policy grants.
4. It opens a draft and starts one import per machine (`ingestions.go`): the server takes a staging claim and hands the job to the runner after the commit.
5. The runner (`runner.go`) reads the node, `internal/ingest` replaces secrets by references, `internal/provider` stores each value, and one transaction records the machine's import base (the imported configuration the draft starts from) in the draft and ends the import. A control plane's `machine.ca.key` is not stored as a value: before any write the runner has the signer's identity compare it with the cluster's stored key (`cakey.go`), and the document holds the reference to that key. `internal/ingest` also removes a `HostnameConfig` whose hostname equals the machine's name, which the compiler fills again, and the draft transaction refuses `409 stale-input` if the machine was renamed while the import ran.

**Edit and publish a release.**

1. Fragments, profiles and assignments are changed in a draft (`drafts.go`, `fragments.go`), and a cluster's adoption of a shared fragment or profile (`adoptions.go`).
2. `POST /drafts/{id}/publications` queues a publish operation.
3. The publish worker (`worker.go`) claims it under the server's owner generation.
4. `buildRelease` (`pipeline_build.go`) compiles each machine with `internal/compile` and encrypts the artifacts. Where an import base names the cluster's Talos CA key by the typed reference, the compiler identity reads that key at the signer's path, at the version the latest first-key act names (`pipeline_deps.go`); no import creates the reference yet. It also refuses a release in which two machines would get one Kubernetes node name that the review shows (`hostname_clash.go`), and `publishCommit` refuses a machine that would take the name another machine's last applied release still records (`hostname_swap.go`).
5. `publishCommit` (`publish.go`) writes the release and moves each machine's desired configuration in one transaction; a worker that lost its claim writes nothing.

**A plan to an applied configuration.**

1. `POST /plans` records a plan for one machine, with a diff from `internal/textdiff`.
2. `POST /plans/{id}/approvals` approves it, or a standing approval rule that fits it approves it in the creating transaction (`matching.go`); `reading.go` is the one place a plan's state, a rule's end included, is derived. A person's approval of an apply plan waits until `POST /plans/{id}/apply-starts` (`apply_starts.go`) records that a warden started it, with a window if the warden gave one: `reading.go` judges the window in one place, for the executor's candidate read and the commitment alike. `POST /approvals` (`approve_together.go`) approves the plans of one cluster or several in one act, all or none: it locks the plans' machines in id order and judges the `warden` role on each plan's cluster in its own transaction.
3. The executor loop (`executor.go`) dispatches each approved plan that needs no start or has one (`dispatch.go` checks again and decrypts the artifact). A process that runs it keeps a registration in the database (`instance.go`); the loop takes another process's operations over only once that one's registration has expired and then stayed so for that owner's lease, counted from when the loop first sees it, and at once where the owner has no registration.
4. `sender.go` is the only file that dials a client able to apply; it calls `apply.go` in `internal/talos`. That client has one connection and never dials again. On it, `apply.go` reads the node's identity and sends only when `sender.go` accepts it as the recorded machine's, because the address can have moved to another machine since the evidence read.
5. The server observes the node again (`observe.go`) and classifies the outcome (`outcome.go`); the drift loop (`drifter.go`) keeps observing, and each of its observation starts claims the machine in the database, so between them several processes record at most one such start of each machine per interval.

## 4. Rules the code keeps

| Rule | Enforced by |
| --- | --- |
| The command line links no server package, except `internal/talos/discover` | `TestClientClosureExcludesServerPackages`, `internal/client/closure_test.go` |
| Only one call in `internal/talos/apply.go` can apply a configuration; the machinery's client, machine API and COSI state packages are imported only under `internal/talos`; the apply client is dialled only from `internal/api/sender.go` | `TestMachineryCallsAllowlisted`, `TestMachineryImportedOnlyHere`, `TestDialApplierCallers`, `internal/talos/guard_test.go` |
| An apply goes only to a node that showed the recorded machine's identity on the connection that carries it; that connection is dialled once; the identity read the sending client is lent to makes exactly its three reads, once | `TestExecutorSendRefusesAnAddressThatMoved`, `internal/api/executor_test.go`; `TestApplyDoesNotReconnect`, `internal/talos/apply_test.go`; `TestReadIdentityPinned` and `TestMachineryCallsAllowlisted`, `internal/talos/guard_test.go` |
| Cluster discovery only reads | `TestDiscoverReadsOnly`, `internal/talos/discover/discover_test.go` |
| The signer's imports are an allowlist | `TestImportsAreAllowlisted`, `internal/talos/signer/guard_test.go` |
| An immutable table refuses update, delete and truncate | trigger `refuse_mutation` in `internal/migrate/migrations/0001_schema.sql`; `TestImmutableTablesRefuse`, `internal/migrate/install_test.go` |
| A program below the schema floor writes nothing: `migrate` ends its sessions, and every new connection is refused | `database.OpenAs` and `migrate.Update`; `TestBelowTheFloorRefused` and `TestCutOffServerWritesNothing`, `internal/migrate/update_test.go` |
| A machine's and a cluster's identity cannot change | trigger `identity` in the same schema; `TestPlanImmutableTables`, `internal/migrate/plan_test.go` |
| A plan moves only along the allowed states, and an approval counts only in its epoch (a fresh identifier a restore creates; approvals made under an earlier one no longer count) | trigger `refuse_plan_state_transition` in the same schema; `TestPlanStateTransitions`, `internal/migrate/plan_test.go` |
| A secret value is never rendered, marshaled or quoted: the compiled configuration holds it as plaintext but prints a placeholder and refuses to marshal, and a provider error never quotes it | `TestMaterializedNeverRenders`, `internal/compile/compile_test.go`; `TestRedactedTextGuards`, `internal/compile/render_test.go`; `TestErrorsNeverQuoteThePlaintext`, `internal/provider/transport_test.go` |
| A panic of the Talos library on an input refuses it, and never stops the server: it is recovered where a document is loaded (`internal/ingest/identify.go`) and in `compile.Compile` | `TestImportTheLibraryCannotCopyLeavesTheServerRunning` and `TestPublicationOfAKeyTheLibraryCannotCopyEnds`, `internal/api/nonstringkey_test.go`; `TestALibraryPanicRefusesTheDocument`, `internal/ingest/nonstringkey_test.go` |
| A token renewal line and a renewal error hold no token, accessor or OpenBao text | `TestServeRenewsItsTokenFiles`, `cmd/bronzeward/renew_test.go`; the live cases of `internal/provider/renew_live_test.go` |
| Only a token's digest is stored | `TestIssueStoresOnlyTheDigest`, `internal/auth/tokens_test.go` |
| An idempotency record holds no secret: a route whose answer carries one (a renewed token, a handed-out talosconfig or kubeconfig) stores the answer a repeat gets, a `409`, in `result.stored` | `TestRenewalRepeatAndNoSecretStored`, `internal/api/token_renewals_test.go`; `TestTalosconfigHandoutShownOnce`, `internal/api/talosconfigs_test.go`; `TestKubeconfigHandoutShownOnce`, `internal/api/kubeconfigs_test.go`; `TestStoredRecordIsTheAnswerOnOtherRoutes`, `internal/api/token_renewals_test.go`, shows no other route's record differs from its answer |
| Each route's roles, the permission it needs of a service, and its human-only and service-only flags match the specification and the OpenAPI description (`x-bronzeward-permission` for the permission); only the five inventory routes, `POST /clusters/{id}/first-keys` and `GET /clusters/{id}/talos-access` name a permission | `TestRouteTable`, `internal/api/router_test.go`; `TestDescriptionMatchesRouteTable`, `internal/api/openapi_test.go`; `TestPermissionRoutesAndTheirPermissions`, `internal/api/inventory_permission_test.go` |
| An additive change to the API raises `apiRevision` by one and adds its row to the revision table in `docs/spec/persistence-api.md` | `TestAPIRevisionIsSpecified`, `internal/api/server_test.go`, fails when the table and the constant differ. That a change bumps it at all: by review only (`internal/clitest/core_test.go` expects the revision in the `version` output, so a bump without that update fails) |
| An owner's statement on a staging claim is refused unless owner, generation, epoch, state and lease all hold | `TestOwnerFenceMatrix`, `internal/staging/claim_test.go` |
| No operation is taken over automatically from an owner whose registration is live, or has not stayed lapsed for its lease; a renewal that commits first refuses the takeover | `TestReplicaStartTakesNothingFromALiveOwner`, `TestReplicaWaitRunsFromTheFirstSight` and `TestReplicaRenewalRefusesAPendingTakeover`, `internal/api/instance_test.go` |
| No package may import a package its row in section 2 forbids | by review only |

## 5. Boundaries

| What crosses | Defined in |
| --- | --- |
| The HTTP API, for the command line and the console. It carries a revision, `apiRevision` in `internal/api/server.go`, and the command line refuses a server below `MinRevision` in `internal/client/client.go` | `api/openapi.yaml` |
| The database. The schema froze with `v0.1.0-alpha.1`: a change adds a migration and never edits a released one, and a database made from another version of a migration is refused at startup | `internal/migrate/migrations/` |
| The secret provider (OpenBao) | `internal/provider` |
| The identity provider (OIDC) | `internal/auth` |
| The Talos API | `internal/talos` |

## 6. Where to start reading

1. `cmd/bronzeward/main.go`: the server's commands.
2. `internal/api/api.go`: what the API does for every request.
3. `internal/api/publish.go`: one write path, from the worker to the transaction.
4. `internal/migrate/migrations/0001_schema.sql`: the tables and the rules the database keeps.
5. `internal/talos/apply.go`: the one place a machine is changed.

A pull request that changes what the map, the flows, the rules or the boundaries say updates this file in the same pull request (see [CONTRIBUTING.md](CONTRIBUTING.md#change-and-review-workflow)). Nothing checks this file against the code except that review.

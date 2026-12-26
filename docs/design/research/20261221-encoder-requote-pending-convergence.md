# What a change of the YAML encoder does to an applied machine

Investigation for [ginsys/bronzeward#1538](https://github.com/ginsys/bronzeward/issues/1538).

## 1. Question

Talos machinery renders every machine configuration with `go.yaml.in/yaml/v4`. `go.mod` holds it at
`v4.0.0-rc.6`; `v4.0.0` writes the scalar `auto: 'off'` as `auto: "off"`. Each release stores the digest
of its compiled bytes ([persistence and API §1.1](../../spec/persistence-api.md)), and a machine reads
pending convergence when its Desired release's digest differs from the Applied one. So what does an
encoder-only change do to a machine that is Applied, and how should Bronzeward accept such a change?

## 2. Pinned inputs and reproduction

- Repository at `e7542d334`, plus the files this change adds.
- Go 1.27.1; Talos machinery v1.14.7; `go.yaml.in/yaml/v4` v4.0.0-rc.6 (`go.mod`) and v4.0.0.
- Inputs: the existing rendered goldens (`internal/compile/testdata/rendered/v1.14`) and a generated
  control-plane base whose HostnameConfig sets `auto: "off"` and a synthetic name. No credential is used.

One build holds one version of the module, so the other pin's bytes come from a second build. Copy
`go.mod` and `go.sum` to a scratch directory, set the `go.yaml.in/yaml/v4` line to `v4.0.0`, and run the
tests with `GOFLAGS=-mod=mod go test -modfile=<copy>/go.mod`. The two sets of goldens are kept as
[`testdata/encoder`](../../../internal/compile/testdata/encoder), made with `-update` at each pin.

```sh
go test -count=1 -v -run 'TestEncoder|TestSchemaLeaves' ./internal/compile/
go test -count=1 -v -run 'TestEncoder' ./internal/api/     # needs PostgreSQL (mise run go-db's)
```

The cases are in [`encoder_test.go`](../../../internal/compile/encoder_test.go) and
[`encoder_change_test.go`](../../../internal/api/encoder_change_test.go). Each passed at the `go.mod` pin
and, with the same files and `-modfile`, at v4.0.0, apart from the two guards in finding 1 that exist to
fail at a pin they were not made for.

## 3. Findings

**1. The two pins write one content in two byte streams.** Of the three goldens, `controlplane.yaml` and
`composed.yaml` differ by one line each, `auto: 'off'` against `auto: "off"`; `worker.yaml` is identical.
The documents parse equal, and the configuration digest differs where the bytes do
(`TestEncoderPinsWriteOneContentInTwoStreams`). `TestEncoderFixtureIsThisPin` and `TestRendered` fail at
the other pin, so a move of the pin cannot pass unnoticed.

**2. An applied machine reads pending convergence, and nothing else changes.** `TestEncoderChangeOnAnAppliedMachine`
publishes a release the pin's own encoder wrote, makes it Applied, then publishes the same sources as a
release whose stored digest is the other encoder's (the other bytes are the measured one-line rule, checked
against the goldens by `TestEncoderRuleIsTheMeasuredDifference`). Observed, at both pins:

| Read | Observed |
| --- | --- |
| Control: two releases of the same sources, one encoder | equal digests; the machine is not pending |
| Machine read, Desired the other encoder's release | `pendingConvergence` true, `formOnly` false |
| `apply-config` plan to that release | created; diff shown (`withheld` false), with exactly two changed lines: `-auto: 'off'` and `+auto: "off"` |
| Equivalence check of that release against Applied | `same`; the reason `renderer` is not given |

`formOnly` stays false: the read sets it only where the Desired release is marked `form_only`, its import
base's digest equals the Applied digest and no drift is open (`selectMachine` in `internal/api/reads.go`),
which holds only while Applied still carries the import base's own bytes; here Applied is a release. The diff shows the quoting line because a release's
redacted text keeps each scalar's quoting; the test gives the seeded release a redacted text in the other
quoting, as a server of that encoder would write it. In the build tested here the equivalence check answers `renderer` only when a
release's machinery version, checksum or contract differs from the server's (`internal/api/equivalence.go`);
the yaml module is not in that identity, and the check composes both sides with the server's own encoder,
so its `same` is true.

The pending read compares stored digests, so a bump changes nothing for a release already published:
a Desired release keeps the digest it was stored with. The prerequisite is a release published by a
server of the other encoder. What an operator then sees, for each machine whose rendered configuration
holds such a scalar, is pending with a plan whose whole diff is one line of quoting, where both releases
carry a redacted form (publication permits a release without one, and `planDiffFrom` in
`internal/api/plans.go` then withholds the diff as `no-redacted-form`). Each needs a plan
and an approval (a standing rule may give it, for a qualifying worker plan: `ruleCandidates` in
`internal/api/matching.go`), and the apply sends content the node already holds. Which machines hold one is a property of
the configuration: the HostnameConfig that a named machine gets (`auto: "off"` plus its name) is one; the
worker golden has none.

**3. The other places that encode do not read the other encoder's bytes.** `schemaLeaves`
(`internal/compile/render.go`) requires a configuration to encode again as it stands. It refuses the other
encoder's bytes with `errRedactEncode`, though they load to the same configuration
(`TestSchemaLeavesRefusesBytesOfTheOtherEncoder`). Its callers are `redactedText` and, through the exported `SchemaLeaves`,
`secretgen`; both pass bytes this build has just encoded, so no stored byte reaches it: a boundary, not a
defect today. `ingest`'s
`schemaPointers` (`identify.go`) encodes and then compares parsed scalar values, which the quoting does not
change. The secret-field generator (`secretgen`) encodes a stub and reads the paths of the leaves. The
`internal/ingest` and `internal/compile/secretgen` test suites passed unchanged at v4.0.0 (a read, with no
new test). Stored sources are parsed by Bronzeward's own yaml/v3 and never re-encoded by the machinery.

**4. The next machinery needs v4.0.0.** From the module files at the Go proxy: v1.14.8 requires
`go.yaml.in/yaml/v4 v4.0.0-rc.6`; v1.15.0-rc.0, the newest tag found (no v1.15.0 yet), requires `v4.0.0`
and `go 1.27.0`. Go selects the highest required version, so the pin cannot stay below v4.0.0 once
machinery is bumped to v1.15; it holds only while machinery stays on v1.14.

## 4. Limits

- The other side of finding 2 (the stored digest and the redacted text) is the measured rule applied to
  this build's output, not a compile by the other encoder inside the same process. Each build derives its
  counterpart from its own bytes, so the two passes do not show that no other difference exists in the
  full generated configuration; only the three golden pairs are compared across the encoders.
- The goldens and the test base show one differing scalar. A machinery with other quoting differences is
  not covered; the fixtures are regenerated at each pin and the guards fail until they are.
- Nothing here applies a configuration to a node. That an apply of unchanged content, and the read-back
  digest after it (`internal/talos/digest.go`), behave as in the other applies is read from the code, not
  run.

## 5. Alternatives

| | What it does | What the operator sees | Cost |
| --- | --- | --- | --- |
| a. Renderer identity includes the encoder | a release records the yaml/v4 version beside machinery's | pending unchanged; equivalence now says `renderer` (cannot decide) for a pair that is the same | worse than today for the check; every existing release lacks the record; fixes nothing it was meant to |
| b. Compare releases by parsed content | the digest becomes a digest of a canonical parse | no pending for an encoding change | the digest is the contract of publication, execution and recovery (`ConfigurationDigest`, over read-backs too); a canonicaliser and a migration of every stored digest |
| c. Hold the module, bump with a decided migration | status quo | nothing until the bump | holds only on machinery v1.14; v1.15 forces v4.0.0 (finding 4), so the migration must be decided before it |
| d. Keep byte digests; treat a Desired release equal in content to Applied's as not pending | publication records that a release equals in content a stated digest (as `form_only` does for the import base); the machine read compares that digest with Applied's | no pending for an encoding-only change; a later plan's diff may still show the quoting line until the release is applied | one column and a new publish-time comparison of the release's bytes with the Applied artifact's, which needs those bytes at publication; plans, `expected_digest` and read-backs stay byte-based. The equivalence check of the build tested here cannot carry it: it answers `renderer` before composing when either release's machinery differs from the server's (`internal/api/equivalence.go`; no longer since compilation choice §16.55), so across the machinery bump that forces the issue it reaches no verdict, and it refuses fragment and some base references (`internal/compile/equivalence.go`). The nearer model is `form_only`, which compares the composed bytes with the import base's text (`sameInForm`, `internal/compile/compiler.go`) |

Under d the node keeps the Applied bytes and the drift read still equals Applied's digest. A plan made from
Applied to a later real change would diff the Applied release's redacted text against the new one, so the
quoting line can ride along in that diff until some release is applied; d does not remove it, and a diff
that ignores quoting is a separate change to `pairRedacted`.

## 6. Recommendation

Take d. The encoder change is forced for every machine at once by machinery v1.15, and a machine pending
with a plan that only requotes a scalar looks like real pending work, which a fleet of about a hundred
machines would have to plan and approve (a standing rule may approve a qualifying worker plan, not a
control-plane one). d removes that at the cost of one column and a new publish-time comparison, modelled on
the one `form_only` already trusts and not on the equivalence check; a and b change the digest or the check that other behaviour rests
on, and c only postpones the question to the day machinery moves. The decision itself, and its place in
the design text, are the lead's.

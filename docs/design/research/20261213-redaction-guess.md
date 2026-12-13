# What redaction and publication tell an author about a secret

Investigation for [ginsys/bronzeward#1367](https://github.com/ginsys/bronzeward/issues/1367).

## 1. Question

A person who writes fragments is not entitled to read a secret that a machine's configuration
resolves. Can they learn whether text they wrote equals, or is part of, such a secret? The issue
asked this of one signal, the `<redacted:value>` mark of a release review
([compilation §8.3](../../spec/compilation.md#83-redaction), "Value forms"). Which short secret
strings can occur, and what are the alternatives?

## 2. Result

Yes. Three signals were reproduced, two of them not named in the issue.

| Signal | What the author sees | Value lengths | What it confirms |
| --- | --- | --- | --- |
| Review mark | `<redacted:value>` instead of their scalar or key | under six bytes (longer equal text is refused first) | the text equals the value |
| Copy refusal | publication refused `exact-copy`, naming each path that hit | six bytes and more | the text contains the value |
| Stand-in refusal | publication refused `fidelity` | any | a length and byte classes (below) |

One publication tests many guesses: each sits in its own leaf, and the review mark and the
`exact-copy` refusal both say which.

The stand-in refusal comes from [compilation §8.1](../../spec/compilation.md#81-provenance-by-tracer-composition):
the trace pass puts a shape stand-in in the value's place (each letter `x` or `X`, each digit `0`,
other bytes kept, and in a line of five bytes or more the first five replaced by `zq` and an
occurrence number). A literal that holds a stand-in but is the same in both passes is refused. So
for a value under five bytes an author confirms its whole shape, and for a longer one its length
and the shape from the sixth byte on. It does not confirm the value.

## 3. Pinned inputs

- Repository at `1fc4f0c0`, plus the test file below.
- Go 1.27.1; Talos machinery v1.14.7 (`go.mod`).
- Base: a generated control-plane configuration, as the compiler's tests build it.
- Values: synthetic strings only (`q7`, `q7-`, `q7-K`, `synth-7`).

## 4. Reproduction

```sh
go test -count=1 -v -run 'TestRedactionOracle|TestCompiledRedacted' ./internal/compile/
```

[`redaction_oracle_test.go`](../../../internal/compile/redaction_oracle_test.go) records what the
compiler does today, so a change to any of these signals fails it. Each case passed.

| Case (subtest of `TestRedactionOracle`) | Input | Observed |
| --- | --- | --- |
| `ingestion extracts a short marked value` | a mark on the two bytes `q7` | extracted values: `[q7]` |
| `review mark confirms a short guess` | secret `q7-`, guesses `q6-`, `q7-`, `q8-` | `g0: q6-`, `g1: <redacted:value>`, `g2: q8-` |
| `copy refusal names the guesses that hit` | secret `synth-7`, four literals, two holding it | `refused (exact-copy) at …/g1, …/g3`; literals without it publish |
| `validation message adds nothing to the copy refusal` | an invalid label value, without and with the secret | `refused (invalid)` quoting the literal; then `refused (exact-copy)` |
| `stand-in refusal confirms a short shape` | secret `q7-K`, literals `x0-x`, `x0-Xx`, then `x0-X` | the first two publish; the third is `refused (fidelity)` |
| `stand-in refusal confirms a long tail shape` | secret `synth-7`, one literal holding `zq000-0` to `zq099-0` | `refused (fidelity)`; the same with `-x` publishes |

## 5. Who can do it, and to which secrets

Read from the specification and code, not run:

- Writing a fragment needs `author` and publishing needs `publisher`, a role that includes `author`
  ([persistence and API §10.3.4](../../spec/persistence-api.md#1034-the-role-ladder)).
- A fragment may carry a reference to a secret of the draft's cluster by its name, kind and
  version (`resolveReferences` in `internal/api/fragments.go`), and the import base's references
  are in every compile. A secret of another cluster is refused
  ([compilation §5.1](../../spec/compilation.md#51-syntax), "Scope, naming and versions").
- A refused publication leaves a failed operation whose error carries the rule and the paths
  (`compileRefusal` in `internal/api/pipeline_build.go`), and a release review is read by any role.
  So the author's guesses are on record, and others can read the answers.

**Short secrets that can occur.** Ingestion extracted a marked two-byte value. No minimum length
applies to a marked value. The Talos secrets of a generated base are long. A short secret is one a
person marked, or one an imported configuration already held.

## 6. Alternatives

The signal is a visible reaction to a copy. Removing it for a copy means either showing the copied
text as written, to every role that reads a review, or showing nothing.

| | Change | Cost |
| --- | --- | --- |
| A | Accept the limit and state all three signals in §8.4 | a `publisher` can confirm guesses; a short or guessable secret is not protected from that role |
| B | A, and refuse to import a secret under a minimum length | separate code work; a configuration with a shorter secret cannot be imported until it is changed; weak longer passwords stay testable |
| C | Stop marking short equal values | a short copied secret is shown to every role; the two refusals stay |
| D | Refuse a publication that holds a short equal value | the same signal as a refusal, and legitimate text equal to a short secret no longer publishes |

Recommended: A. C and D do not remove a signal without adding a cost of their own.

## 7. Limits

- The proof is at the compiler (`Compile` and `Redacted`). No case was run through the API or a
  publish operation.
- A composition-stage message quoting a literal was not reproduced. It would be a copy of six bytes
  or more, which the copy refusal already answers.
- Two references whose stand-ins hold each other are refused as `trace-indistinct`; what that tells
  about the two values was not tested.
- Integer and boolean values are not matched by value, so no signal here applies to them.

## 8. Decision

The owner chose A, accept and document, on 13 December 2026 at 21:06 CET. The limit is in
[compilation §8.4](../../spec/compilation.md#84-what-redaction-does-not-cover) and the choice in
§16.45 there, with B and C as rejected alternatives. No code changes.

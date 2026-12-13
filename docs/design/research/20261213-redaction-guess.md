# What redaction and publication tell an author about a secret

Investigation for [ginsys/bronzeward#1367](https://github.com/ginsys/bronzeward/issues/1367).

## 1. Question

A person who writes fragments is not entitled to read a secret that a machine's configuration
resolves. Can they learn whether text they wrote equals, or is part of, such a secret? The issue
asked this of one signal, the `<redacted:value>` mark of a release review
([compilation §8.3](../../spec/compilation.md#83-redaction), "Value forms"). Which short secret
strings can occur, and what are the alternatives?

## 2. Result

Yes, and in more ways than the issue named.

| Signal | What is seen | What it confirms |
| --- | --- | --- |
| Review mark | `<redacted:value>` instead of the scalar or key | a guess equal to the value; the base64 encoding of a string value declared without an encoding, of any length |
| Path mark | `<redacted>` in place of a key in a refusal's path | that key equals the value, or holds one of six bytes or more (a path redacted whole has other causes and says less) |
| Copy refusal | `exact-copy`, naming each path that hit | an output value or key holds a value of six bytes or more (a mapping reference's key as a whole word) |
| No review | the rendered review would hold a value, so there is none | one of its causes: a key and its value together spell a value (a reference name equal to a value is another) |
| Stand-in refusal | `fidelity` | an output value that no reference placed matches the value's stand-in |
| Own stand-in | `trace-indistinct` | the value equals its stand-in, with no literal at all, where the other causes are excluded (two stand-ins that match, an occurrence number above 999) |

One publication tests many guesses: each sits in its own leaf, and the review mark and the
`exact-copy` refusal both say which.

The stand-in signals come from [compilation §8.1](../../spec/compilation.md#81-provenance-by-tracer-composition):
the trace pass puts a shape stand-in in the value's place (each ASCII letter `x` or `X`, each ASCII
digit `0`, every other byte kept, so a non-ASCII letter stays as it is, and in a line of five bytes
or more the first five replaced by `zq` and an occurrence number, the rest of a character that this
cuts becoming `x`; an integer becomes 61000 plus its number). A literal value, not a mapping key,
that matches a stand-in but is the same in both passes is refused. The match is also tried across base64 (`Tracer.Carried` in
`internal/ingest/trace.go`). A stand-in with no `zq` head is compared for equality and one with a
head for containment, so a single hit does not say the literal is the stand-in byte for byte or give
its length; the author narrows it with other literals. What is learned is what the stand-in keeps,
not the value. An integer is the exception: the refusal of its own stand-in gives the number, to an
author who knows the occurrence number.

## 3. Pinned inputs

- Repository at `1fc4f0c0`, plus the test file below.
- Go 1.27.1; Talos machinery v1.14.7 (`go.mod`).
- Base: a generated control-plane configuration, as the compiler's tests build it.
- Values: short synthetic strings and integers only, such as `q7-`, `synth-7` and `synth: 7x`.

## 4. Reproduction

```sh
go test -count=1 -v -run 'TestRedactionOracle|TestCompileShortStandIns|TestCompileRefusesAnExactCopy' ./internal/compile/
```

[`redaction_oracle_test.go`](../../../internal/compile/redaction_oracle_test.go) records what the
compiler does today, so a change to any of these signals fails it. Each case passed.

| Case (subtest of `TestRedactionOracle`) | Input | Observed |
| --- | --- | --- |
| `ingestion extracts a short marked value` | a mark on the one byte `q` | extracted values: `[q]` |
| `review mark confirms a short guess` | secret `q7-`, guesses `q6-`, `q7-`, `q8-` | `g0: q6-`, `g1: <redacted:value>`, `g2: q8-` |
| `review mark confirms an encoded guess of a long value` | secret `synth-7`, base64 of `synth-6` and of `synth-7` | the first is shown, the second is `<redacted:value>` |
| `copy refusal starts at six bytes` | a five-byte and a six-byte secret, each copied | the first compiles and is marked; the second is `exact-copy` |
| `copy refusal names the guesses that hit` | secret `synth-7`, four literals, two holding it | `exact-copy` at `g1` and `g3`; literals without it compile |
| `refusal path confirms a key` | secret `q7-`, a key `q7-` or `q6-` in a refused compile | the path ends `<redacted>`, or `q6-` |
| `withheld review confirms a value spelled across a key` | secret `synth: 7x`, `synth: 7y` or `synth: 7x` written | a review; then no review |
| `validation message adds nothing to the copy refusal` | an invalid label value, without and with the secret | `invalid` quoting the literal; then `exact-copy` with no message |
| `stand-in refusal confirms a short shape` | secret `q7-K`, literals `x0-x`, `x0-Xx`, then `x0-X` | the first two compile; the third is `fidelity` |
| `stand-in refusal confirms a long tail shape` | secret `synth-7`, one literal holding `zq000-0` to `zq999-0` | `fidelity`; the same with `-x` or `-` compiles |
| `value equal to its stand-in is refused` | secret `x0-`, no literal | `trace-indistinct` |
| `integer equal to its stand-in is refused` | each integer from 61000 to 61099 as the secret | only 61009, the reference's occurrence, is refused, `trace-indistinct` |

`TestCompileShortStandIns` shows that two values with one stand-in are refused `trace-indistinct`,
which compares the shape of one with that of the other. The code refuses as well where one stand-in
holds the other; that case was not reproduced.

## 5. Who can do it, and to which secrets

Read from the specification and code, not run:

- Writing a fragment needs `author` and publishing needs `publisher`, a role that includes `author`
  ([persistence and API §10.3.4](../../spec/persistence-api.md#1034-the-role-ladder)). The
  publisher asks; the fragment may be another author's.
- A fragment may carry a reference to a secret of the draft's cluster by its name, kind and
  version (`resolveReferences` in `internal/api/fragments.go`), and the import base's references
  are in every compile. A secret of another cluster is refused
  ([compilation §5.1](../../spec/compilation.md#51-syntax), "Scope, naming and versions").
- A refused publication leaves a failed operation whose error carries the rule, and the paths
  where the refusal has them (`compileRefusal` in `internal/api/pipeline_build.go`). The operation
  and the release review are read by any role that may read the cluster; the review over a hidden
  import base needs `warden` (`getReview` in `internal/api/releases.go`). The copy check does
  not look for the base64 encoding of a plain string value, so such a guess is refused by it only
  where the encoding also holds a form it looks for.

**Short secrets that can occur.** Ingestion extracted a marked one-byte value. No minimum length
applies to a marked value. The Talos secrets of a generated base are long. A short secret is one a
person marked, or one an imported configuration already held.

## 6. Alternatives

| | Change | Cost |
| --- | --- | --- |
| A | Accept the limit and state it in §8.4 | someone who can publish can confirm guesses; a guessable secret is not protected from them |
| B | A, and refuse to import a secret under a minimum length | separate code work; a configuration with a shorter secret cannot be imported until it is changed; guessable longer secrets stay testable |
| C | Stop marking short equal values | a short copied secret is shown to every role; the other signals stay |
| D | Refuse a publication that holds a short equal value | the same signal as a refusal, and legitimate text equal to a short secret no longer publishes |

Recommended: A. C and D do not remove a signal without adding a cost of their own.

## 7. Limits

- The proof is at the compiler (`Compile` and `Redacted`). No case was run through the API or a
  publish operation.
- A composition-stage message quoting a literal was not reproduced. It comes before the copy check,
  so a mark in it would answer without an `exact-copy` verdict.
- The token that names a reference is also checked against the value forms; a reference's name is
  minted by ingestion and holds no part of the value, so an author does not choose it.
- Integer and boolean values are not matched by value. Only the stand-in of an integer is above.

## 8. Decision

The owner chose A, accept and document, on 13 December 2026 at 21:06 CET. The limit is in
[compilation §8.4](../../spec/compilation.md#84-what-redaction-does-not-cover) and the choice in
§16.45 there, with B and C as rejected alternatives. The owner was asked with the review mark, the
copy refusal and the stand-in refusal; the other signals were found afterwards. No code changes.

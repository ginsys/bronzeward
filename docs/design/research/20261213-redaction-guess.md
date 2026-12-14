# What redaction and publication tell an author about a secret

Investigation for [ginsys/bronzeward#1367](https://github.com/ginsys/bronzeward/issues/1367).

## 1. Question

A person who writes fragments is not entitled to read a secret that a machine's configuration
resolves. Can they learn something about it from how redaction and publication react to text they
wrote? The issue asked this of the `<redacted:value>` mark of a release review
([compilation §8.3](../../spec/compilation.md#83-redaction), "Value forms"). What are the
alternatives?

## 2. Pinned inputs and reproduction

- Repository at `1fc4f0c0`, plus the test file below.
- Go 1.27.1; Talos machinery v1.14.7 (`go.mod`).
- Base: a generated control-plane configuration, as the compiler's tests build it.
- Values: synthetic only.

```sh
go test -count=1 -v -run 'TestRedactionOracle|TestCompileShortStandIns' ./internal/compile/
```

The cases are in [`redaction_oracle_test.go`](../../../internal/compile/redaction_oracle_test.go).
Each passed.

## 3. Observed signals

Each row is one subtest of `TestRedactionOracle`.

| Subtest | Input | Observed |
| --- | --- | --- |
| `ingestion extracts a short marked value` | a mark on the one byte `q` | extracted values: `[q]` |
| `review mark confirms a short guess` | secret `q7-`, guesses `q6-`, `q7-`, `q8-` | `g0: q6-`, `g1: <redacted:value>`, `g2: q8-` |
| `review mark confirms an encoded guess of a long value` | secret `synth-7` in a reference with no encoding; base64 of `synth-6` and of `synth-7` | the first is shown, the second is `<redacted:value>` |
| `copy refusal starts at six bytes` | a five-byte and a six-byte secret, each copied | the first compiles and is marked; the second is `exact-copy` |
| `copy refusal names the guesses that hit` | secret `synth-7`, four literals, two holding it | `exact-copy` at `g1` and `g3`; literals without it compile |
| `refusal path confirms a key` | secret `q7-`, a key `q7-` or `q6-` in a refused compile | the path ends `<redacted>`, or `q6-` |
| `withheld review confirms a value spelled across a key` | secret `synth: 7x`; written `synth: 7y`, then `synth: 7x` | a review; then no review |
| `validation message adds nothing to the copy refusal` | an invalid label value, without and with the secret | `invalid` quoting the literal; then `exact-copy` with no message |
| `stand-in refusal confirms a short shape` | secret `q7-K`, literals `x0-x`, `x0-Xx`, then `x0-X` | the first two compile; the third is `fidelity` |
| `stand-in refusal confirms a long tail shape` | secret `synth-7`, one literal holding `zq000-0` to `zq999-0` | `fidelity`; the same with `-x` or `-` compiles |
| `value equal to its stand-in is refused` | secret `x0-`, no literal | `trace-indistinct` |
| `integer equal to its stand-in is refused` | each integer from 61000 to 61099 as the secret | only 61009 is refused, `trace-indistinct` |

`TestCompileShortStandIns`: two values with one stand-in are refused `trace-indistinct`.

A stand-in is the shape the trace pass puts in a value's place
([compilation §8.1](../../spec/compilation.md#81-provenance-by-tracer-composition)).

## 4. Alternatives

| | Change | Cost |
| --- | --- | --- |
| A | Accept the limit and state it in §8.4 | someone who can publish can confirm guesses; a guessable secret is not protected from them |
| B | A, and refuse to import a secret under a minimum length | separate code work; a configuration with a shorter secret cannot be imported until it is changed |
| C | Stop marking short equal values | a short copied secret is shown in the release review to every role, except that a hidden import base withholds the review from anyone without `warden` on the cluster; the refusals stay (corrected 14 December 2026: this said "to every role") |
| D | Refuse a publication that holds a short equal value | legitimate text equal to a short secret no longer publishes |

Recommended: A.

## 5. Limits

- The proof is at the compiler (`Compile` and `Redacted`). No case was run through the API or a
  publish operation.
- A composition-stage message quoting a literal was not reproduced.
- The list is what was found, not a proof that there is no other signal.

## 6. Decision

The owner chose A, accept and document, on 13 December 2026 at 21:06 CET, asked with fewer signals
than section 3 lists. The limit is in
[compilation §8.4](../../spec/compilation.md#84-what-redaction-does-not-cover) and the choice in
§16.45 there. No code changes.

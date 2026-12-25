# Talos v1.15.0 release measurements

**Evidence code for [ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212). It is
not part of the implementation and is not maintained past the
[research report](../../docs/design/research/20261224-talos-115-release.md) it produces.**
No product module changes: the release exists here only as patches.

Every command works from a clone that holds commit `5ab1fd31551ad086b54d3161b07b06a53946fb68`.

| Path | What it is |
|---|---|
| `patches/b-machinery-1150.patch` | `go.mod` alone: the v1.15.0 module |
| `patches/talostest-and-ca.patch` | test code only: the `cosi-project/runtime` call of one test helper, and the version contract `secrets.NewTalosCA` now takes |
| `patches/contract-v115.patch` | measurement only: a v1.15 entry in the list of supported contracts |
| `patches/tests-name-v114.patch` | measurement only, test code: the configurations the tests build name contract v1.14 and Kubernetes 1.37.1 in place of the library's defaults. Apply on top of build B14 with `git apply --unidiff-zero`; no run script applies it |
| `probe/compile_probe_test.go.in`, `signer_probe_test.go.in`, `live_probe_test.go.in` | the probes. The `.in` suffix keeps Go and lint away; they compile only after a run script copies one into an export |
| `run/build <a\|b14\|b15> <dir>` | export the base commit into a new directory and apply that build's patches |
| `run/probe <new work dir>` | the composition measurements through Bronzeward's compiler, `inputs/` included |
| `run/mergerules <new work dir>` | how each key of each kind merges from two layers, in both modules |
| `run/merges <talosctl dir> <new work dir>` | each pair of `merges/` patched in two layers by both versions' `talosctl` |
| `run/live <talosctl dir> <new work dir> l14\|l15...` | the live runs: disposable Talos clusters in the host's Docker (read the header first: what it sends, writes and removes) |
| `run/new-in-115.py <v1.14 decode data> <v1.15 decode data>` | the document kinds and keys v1.15 adds |
| `run/enums.py <v1.14 module dir> <v1.15 module dir>` | the values the configuration schema and the value name lists add |
| `inputs/` | one synthetic input each, of one or two documents, added to a v1.14 control plane's configuration: `tight-*` v1.15.0 refuses, `wide-*` v1.15.0 alone accepts, `control-*` both accept |
| `run/verdicts <talosctl dir> <new work dir> offline\|live` | each input judged by `talosctl validate` of both versions, or by a dry run on a disposable v1.14.9 cluster in the host's Docker (read the header first) |
| `run/validators <empty work dir>` | the functions behind the configuration checks that differ between the two modules |
| `run/classify.py <list>` | a class and a reason, read by hand, for each entry of that list; fails on an entry no rule matches |
| `run/copy-validator <new work dir> <verdicts offline work dir>` | the v1.14.9 validator copied beside v1.15.0 in one program, from `copy/`, and its verdicts on the composed inputs |
| `run/refusal-shapes.py <log>...` | the first words of each refusal a node gave, up to the document kind |
| `versions.env` | the live runs' pins |
| `evidence/` | the outputs of the runs above (`probe.txt` and `probe-results.txt`, one `run/probe` output split in two, `validators.txt`, `copy-validator.txt`, `verdicts-*.txt`, `merges.txt`, `merge-rules.txt`, `refusal-shapes.txt`, the live runs' `live.txt`), `tests-b14.txt` (the failed tests of the cluster jobs), and three files no script here writes, below |

`evidence/modules-a.txt` and `modules-b14.txt` are `go list -m all` in the trees of builds A and
B14. `evidence/web-secret-fields.txt` is made in a B15 tree: the v1.15.0 module's
`config/schemas/config.schema.json` is copied to `web/src/talos-schema/v1.15.json`,
`go run ./internal/compile/secretgen/websecretfields web/src/talos-schema web/src/talos-secret-fields`
is run, and the two contracts' files are compared.

The patches carry no context lines, so they apply to the base commit named above only, and only with
`git apply --unidiff-zero`, which `run/build` does.

`go.sum` is not committed for the patched builds. `run/build` lets Go write it, requires checksum
database verification (`GOSUMDB=sum.golang.org`, nothing excluded, no `GOFLAGS` but `-v`), and
fails if that changes `go.mod`. A host that sets `GOPRIVATE` has to unset it for this, as
`run/live` does.

The guards in `run/build`, `run/probe`, `run/live` and `run/verdicts` against a skipped patch, a
dropped diff line and a run that ends 0 after a failed step were added after the recorded runs, and
the runs were not repeated. The records show that they were not hit: the committed patches have no
`diff --git` headers, so git applies them inside a git tree too; an unfiltered `diff -r -u -N` of the
rendered files gives the recorded lines; both scenarios completed with no failed step; every node
refusal is a validation error; every base and control verdict is accepted; and each node read
unchanged after its dry runs.

The probes print verdicts, digests, document kinds, key paths, YAML styles and the compiler's
redacted messages. They never print configuration bytes or keys. All inputs are synthetic.
`run/live` leaves node configurations, which hold the destroyed cluster's secrets, in its work
directory: delete it after reading.

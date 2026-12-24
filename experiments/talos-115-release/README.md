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
| `run/probe <new work dir>` | every offline measurement |
| `run/live <talosctl dir> <new work dir> l14\|l15...` | the live runs: disposable Talos clusters in the host's Docker (read the header first: what it sends, writes and removes) |
| `run/new-in-115.py <v1.14 decode data> <v1.15 decode data>` | the document kinds and keys v1.15 adds |
| `run/enums.py <v1.14 module dir> <v1.15 module dir>` | the values the configuration schema and the value name lists add |
| `versions.env` | the live runs' pins |
| `evidence/` | `probe.txt` (`run/probe`), the module lists of builds A and B14, the web console's secret fields under both contracts, the live runs' logs, and `tests-b14.txt`, the failed tests of the cluster jobs |

The patches carry no context lines, so they apply to the base commit named above only, and only with
`git apply --unidiff-zero`, which `run/build` does.

`go.sum` is not committed for the patched builds. `run/build` lets Go write it, requires checksum
database verification (`GOSUMDB=sum.golang.org`, nothing excluded, no `GOFLAGS` but `-v`), and
fails if that changes `go.mod`. A host that sets `GOPRIVATE` has to unset it for this, as
`run/live` does.

The probes print verdicts, digests, document kinds, key paths, YAML styles and the compiler's
redacted messages. They never print configuration bytes or keys. All inputs are synthetic.
`run/live` leaves node configurations, which hold the destroyed cluster's secrets, in its work
directory: delete it after reading.

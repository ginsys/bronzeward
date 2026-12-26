# Talos v1.15.0 release measurements

**Evidence code for [ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212). It is
not part of the implementation and is not maintained past the
[research report](../../docs/design/research/20261224-talos-115-release.md) it produces.**
No product module changes: the release exists here only as patches.

Every command below that runs works from a clone that holds commit
`5ab1fd31551ad086b54d3161b07b06a53946fb68`.

| Path | What it is |
|---|---|
| `patches/b-machinery-1150.patch` | `go.mod` alone: the v1.15.0 module |
| `patches/talostest-and-ca.patch` | test code only: the `cosi-project/runtime` call of one test helper, and the version contract `secrets.NewTalosCA` now takes |
| `patches/contract-v115.patch` | measurement only: a v1.15 entry in the list of supported contracts |
| `patches/tests-name-v114.patch` | measurement only, test code: the configurations the tests build name contract v1.14 and Kubernetes 1.37.1 in place of the library's defaults. Apply on top of build B14 with `git apply --unidiff-zero`; no run script applies it |
| `probe/compile_probe_test.go.in`, `signer_probe_test.go.in`, `live_probe_test.go.in` | the probes. The `.in` suffix keeps Go and lint away; they compile only after a run script copies one into an export |
| `run/build <a\|b14\|b15> <dir>` | export the base commit into a new directory and apply that build's patches |
| `run/probe <new work dir>` | the composition measurements through Bronzeward's compiler, `inputs/` included |
| `run/mergerules <new work dir>` | how each key of each kind merges from two layers, in both modules. The keys inside list elements are listed too, whether or not the library merges two elements |
| `run/merges <talosctl dir> <new work dir> [merge-pairs]` | each pair of `merges/` (or `merge-pairs/`) patched in two layers by both versions' `talosctl`. `merge-pairs/` holds these forms of the seven keys that merge differently: list over list, equal lists, `[]` over a list, a list over `[]`, the four orders of byte size and percentage, and `0` and `0%` before and after each. Its output is `evidence/merge-pairs.txt`, which `internal/compile`'s merge table test reads |
| `run/live <talosctl dir> <new work dir> l14\|l15...` | the record of how the live runs were made, in disposable Talos clusters in the host's Docker. **It refuses to run**: see the known faults below |
| `run/new-in-115.py <v1.14 decode data> <v1.15 decode data>` | the document kinds and keys v1.15 adds |
| `run/enums.py <v1.14 module dir> <v1.15 module dir>` | the values the configuration schema and the value name lists add |
| `inputs/` | one synthetic input each, of one or two documents, added to a v1.14 control plane's configuration: `tight-*` v1.15.0 refuses, `wide-*` v1.15.0 alone accepts, `control-*` both accept |
| `run/verdicts <talosctl dir> <new work dir> offline\|live` | the record of how each input was judged, by `talosctl validate` of both versions or by a dry run on a disposable v1.14.9 cluster. **It refuses to run**, in both modes: see the known faults below |
| `run/validators <empty work dir>` | the functions behind the configuration checks that differ between the two modules |
| `run/classify.py <list>` | a class and a reason, read by hand, for each entry of that list; fails on an entry no rule matches |
| `run/copy-validator <new work dir> <verdicts offline work dir>` | the v1.14.9 validator copied beside v1.15.0 in one program, from `copy/`, and its verdicts on the composed inputs |
| `run/refusal-shapes.py <log>...` | the first words of each refusal a node gave, up to the document kind |
| `versions.env` | the live runs' pins |
| `evidence/` | the outputs of the runs above (`probe.txt` and `probe-results.txt`, one `run/probe` output split in two, `validators.txt`, `copy-validator.txt`, `verdicts-*.txt`, `merges.txt`, `merge-pairs.txt`, `merge-rules.txt`, `refusal-shapes.txt`, the live runs' `live.txt`), `tests-b14.txt` (the failed tests of the cluster jobs), and three files no script here writes, below |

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

`run/live` and `run/verdicts` record how the evidence was made. They are not maintained and do not
run as committed: each exits 2 before it reads an argument or calls Docker. `run/build` and
`run/probe` run. All four had guards added after the recorded runs, and the runs were not repeated.
In the records, the 47 refusals by a node are validation errors, the 27 offline refusals exit 1,
both verdict files accept their base and their positive controls, and the reads after the dry runs
agree. The committed patches have no `diff --git` headers, so git applies them inside a git tree
too, and an unfiltered `diff -r -u -N` of the rendered files gives the recorded lines.

Known faults of the two, each a way to report success without having shown it. Whoever wants to run
them again repairs these first and removes the refusal.

- `run/verdicts`: a verdict log that cannot be created reads as a refusal.
- Both: a failed `docker image inspect` reads as an absent image, so an image that was there before
  can be removed.
- Both: a failed `docker ps` reads as an unused image, and a failed image removal does not fail the
  run.
- `run/live`: a failed Docker lookup passes the planted-endpoint control.
- `run/live`: a transport error in the wrong-cluster signer control does not fail the run.
- `run/live`: the 60 s wait and the read before the dry runs ignore their exit status.
- `run/live`: the cleanup check does not query volumes, and the volume count never fails the run.

The probes print verdicts, digests, document kinds, key paths, YAML styles and the compiler's
redacted messages. They never print configuration bytes or keys. All inputs are synthetic.
`run/live` leaves node configurations, which hold the destroyed cluster's secrets, in its work
directory: delete it after reading.

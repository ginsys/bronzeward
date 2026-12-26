# Old Talos configuration fields

Probes for [the record on old configuration fields](../../docs/design/research/20261226-talos-old-config-fields.md)
(ginsys/bronzeward#1704). The Go files carry a `.txt` suffix so that the repository's build does not take them.

| File | What it does |
|---|---|
| `fieldcount.go` | Lists every field a Talos checkout marks deprecated: `go run fieldcount.go <talos checkout>` |
| `pairs_test.go.txt` | Runs old-form and new-form layers through Bronzeward's compile path |
| `fields_test.go.txt`, `cases_test.go.txt` | For each old field: load the old form, the new document and both, and compare what a node would read |
| `run-pairs.sh` | Runs both tests in a throwaway copy of `HEAD`, once per machinery library version |

Run, from the repository root:

```bash
experiments/talos-old-fields/run-pairs.sh "$(mktemp -d)" v1.14.9 v1.15.0
```

It needs network access for the Go modules. Every key and certificate is made by the run; the output prints
that a key is present and whether it differs, never the key.

## Evidence

- `evidence/fields-v1.14.9.txt`, `evidence/fields-v1.15.0.txt`: `fieldcount.go` over the two Talos tags.
- `evidence/run-v1.14.9-v1.15.0.txt`: `run-pairs.sh` with both versions, v1.14.9 first. A difference is written
  `left -> right`: for `SAME`, old form to new document; for `ACCEPTED`, the combined configuration to the old
  or new one alone. Tabs are expanded and trailing blanks removed.

`THE DOCUMENT ALONE IS INVALID` marks a new document that needs a second setting (a cluster endpoint,
discovery). Those errors are subtracted before a combination is called refused. A combination that adds no
error but keeps one, other than the bare fixture's own (no machine CA), is printed as
`NO NEW ERROR BUT STILL INVALID`. `THE OLD FORM ALONE IS INVALID` marks an old form that lacks a sibling
setting; its errors are subtracted too. A line ending `errors occurred:` is the library's heading over
the others, not an error of its own. `<absent>` is a value or key that one side does not have at all.

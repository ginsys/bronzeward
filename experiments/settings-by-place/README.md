# Settings decided by place

The program of [the report](../../docs/design/research/20261227-settings-by-place.md)
([ginsys/bronzeward#1726](https://github.com/ginsys/bronzeward/issues/1726)). Experiment only:
nothing here is product code.

```bash
work=$(mktemp -d)   # an empty directory
bash experiments/settings-by-place/run.sh "$work"                       # everything
bash experiments/settings-by-place/run.sh "$work-types" '^TestPlacesTypes'
```

It needs the repository's Go toolchain and no database. `run.sh` copies the **committed** tree into
the directory, adds these files to `internal/api` there, and runs them with `go test`, so they use
today's composition, thinning and layer order.

| File | Holds |
| --- | --- |
| `cases_test.go.txt` | the 38 cases with their expected results |
| `places_test.go.txt` | the rules, the three mechanisms, the run of the cases |
| `stored_test.go.txt` | the 19 stored shapes and the timing |
| `proposed_test.go.txt` | one split made by the product's proposal code |
| `writeout_test.go.txt` | odd inputs, references, breaks and text order for write out |
| `types_test.go.txt` | the walk over every document type |
| `reveal.go.txt` | the one line added to `internal/compile` in the copy |
| `evidence/output.txt` | the result lines of one run |

All values are synthetic. The generated base holds fresh throwaway secrets, which are never printed.

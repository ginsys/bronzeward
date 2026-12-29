Changed
- `bronzewardctl` saves and removes shared fragments and profiles with no draft and no cluster: `fragment save` (with `--profile` for the profiles that hold it), `profile save`, and `fragment rm` and `profile rm` with `--base` and no `--draft`. The `--library`, `--following` and `--contract` forms of `set`, and `rm --library`, are gone. Part of ginsys/bronzeward#1732.

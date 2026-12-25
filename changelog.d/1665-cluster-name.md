Fixed

- `bronzewardctl` accepts a cluster's name or ID wherever a command takes a cluster. `draft create`,
  `machine add`, `cluster first-key`, `cluster show`, `machine list`, `draft list` and `release list`
  took only the ID. A repeat of a write now takes the ID, and `draft create` and `machine add` without
  `--cluster` send nothing. Fixes ginsys/bronzeward#1665.

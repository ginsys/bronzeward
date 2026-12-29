Changed
- `bronzewardctl` finds and reads the shared library: `fragment list`, `profile list`, `show <name>` (with
  `fragment show <name> --document` for a text to edit) and `uses`, which also names the profiles that hold a
  fragment. `fragment adoptions` and `profile adoptions` are gone: use `uses`. Refs ginsys/bronzeward#1732.

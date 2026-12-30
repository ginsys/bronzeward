Fixed
- A document that holds a `$patch: delete` and has a `name` line, but no `kind` and no `apiVersion`, is
  refused when you save it: Talos skips that delete and keeps the setting. Take the `name` line out.
  Refs ginsys/bronzeward#1774.

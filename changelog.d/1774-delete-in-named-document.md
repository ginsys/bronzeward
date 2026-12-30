Fixed
- A document that holds a `$patch: delete` and gives a `name`, but no `kind` and no `apiVersion`, is
  refused when you save it: Talos skips that delete and keeps the setting. Take the `name` line out.
  An empty value counts as not given. Refs ginsys/bronzeward#1774.

Changed
- The server and `bronzeward orphans` now send every OpenBao request in the namespace set by the new
  `provider.namespace`, which defaults to `bronzeward`: the default changed from OpenBao's root
  namespace, so a deployment whose `secret/` and `transit/` mounts are in the root must add
  `namespace: ""` to its configuration. A read that finds a missing namespace or mount is now an
  error, not an absent secret. Fixes ginsys/bronzeward#1450.

Added
- An automation token that holds `author` and a key permission can now supply and replace a
  cluster's Talos CA key through the API: `first-key` for a cluster with no stored key,
  `key-replacement` to replace a stored one. Either permission also reads
  `GET /clusters/{id}/talos-access`, which says whether a key is stored and never returns it. A
  token with neither is refused `403` with the new `permissions` member; one with the other
  permission is refused with `permission`, and nothing is stored. A person with `author` is
  unchanged; import, approval and recovery stay people's. A supply over a deleted latest key
  version now answers `503` instead of `409` (`403` for a token with `key-replacement` alone). A
  problem that says the key may have been stored without its act carries `keyMayBeStored: true`,
  and `bronzewardctl` reports it as an unknown outcome. API revision 22. Refs ginsys/bronzeward#1223.

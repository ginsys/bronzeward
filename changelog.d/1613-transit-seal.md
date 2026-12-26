Added
- The included OpenBao on Kubernetes can unlock itself through another OpenBao: `secretStore.seal.type:
  transit`, with `seal.settings`, a token under `VAULT_TRANSIT_SEAL_TOKEN` in `seal.credentialsSecret` and
  optionally `seal.caSecret`, or the component `options/openbao-transit-seal` with the plain manifests. Losing
  the other OpenBao's data or key loses this one's data. The other seals stay refused. Refs ginsys/bronzeward#1613.

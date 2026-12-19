Added
- A first key now keeps the cluster's whole Talos secrets set in the secret provider, at
  `secret/data/access/talos-secrets/<cluster id>`, which only the signer identity reads and writes;
  no route reads it yet. The first-key answer and `GET /clusters/{id}/talos-access` name the parts
  the document did not hold (`secretsMissing`, API revision 41), and a cluster deletion names the
  path among what it leaves in the provider. Add `create`, `read` and `update` on
  `secret/data/access/talos-secrets/*` to the signer's policy before upgrading: without it a
  first-key supply is refused. Clusters keyed earlier hold no set until their first key is supplied
  again. Fixes ginsys/bronzeward#1483.

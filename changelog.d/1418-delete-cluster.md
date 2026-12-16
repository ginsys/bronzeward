Added
- An `admin` who is a person can delete a cluster, from `bronzewardctl cluster delete` and from the cluster's page in the web console.
  Both show what the deletion removes, what stays and what refuses it now, then ask once. The cluster, its machines and its records are
  gone; Bronzeward changes nothing on a machine and removes nothing in the secret store, so the two places the cluster left there, its
  imported secrets and its stored Talos signing key, are named for the operator to remove. A first key or a draft update that meets
  the deletion now answers that no such cluster exists and says a key or a generation may remain in the secret store, where it
  answered `500`. Fixes ginsys/bronzeward#1418.

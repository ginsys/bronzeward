Added
- A `warden` of a cluster, or an `admin`, can have the API sign an admin kubeconfig for it:
  `POST /clusters/{id}/kubeconfigs` (API revision 42). The certificate is of the group
  `system:masters`, is signed from the Kubernetes CA in the cluster's stored secrets set and is
  answered once, with the talosconfig's lifetime rules. Nothing revokes a handed-out file before it
  expires, and there is no command or page for it yet. The talosconfig handout now answers
  `malformed` for a stored CA text that holds anything but one certificate. Refs
  ginsys/bronzeward#1486.

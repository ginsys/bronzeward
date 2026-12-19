Added
- A `warden` of a cluster, or an `admin`, can have the API sign an admin talosconfig for it:
  `POST /clusters/{id}/talosconfigs` (API revision 40). The file is answered once, lasts 24 hours
  unless another lifetime is asked for, never past the cluster's Talos CA certificate, and each
  handout is an act. The new setting `handouts.maxLifetime` bounds the lifetime, 24 hours unless
  set. Nothing revokes a handed-out file before it expires, and there is no command or page for it
  yet. Refs ginsys/bronzeward#1481.

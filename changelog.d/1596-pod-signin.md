Added
- The server and `bronzeward orphans` can sign in to OpenBao with the pod's Kubernetes
  ServiceAccount token, one role per identity, so that no OpenBao token is stored: set
  `provider.kubernetesAuth` in place of the token files. Refs ginsys/bronzeward#1596.

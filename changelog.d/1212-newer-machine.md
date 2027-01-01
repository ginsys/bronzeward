Changed
- A machine can run a newer Talos version than its cluster: Bronzeward publishes for it and applies
  to it. Its configuration must then name the Kubernetes images (kubelet, and on a control plane the
  API server, controller manager, scheduler and proxy that are switched on), and its Talos must take
  the Kubernetes version; otherwise the publication or the apply is refused and says what to do. On
  every cluster, a publication that takes away an image name which the machine's newest release has is
  refused. An older machine and an unsupported version are refused as before. Refs
  ginsys/bronzeward#1212.

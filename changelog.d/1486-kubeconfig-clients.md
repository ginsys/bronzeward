Added
- A `warden` who is a person can get a cluster's administrator kubeconfig with
  `bronzewardctl cluster kubeconfig <cluster> --out <file>` or with **Download kubeconfig** on the
  cluster page, beside **Download talosconfig** in the panel now named **Administrator access**. It
  gives full Kubernetes administrator access until it expires, whatever the cluster's role bindings
  say, and nothing revokes it. The Enter key in the hours field no longer downloads a talosconfig:
  press the button of the file you want. Fixes ginsys/bronzeward#1486.

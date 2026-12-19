Added
- A `warden` who is a person can get a cluster's administrator kubeconfig with
  `bronzewardctl cluster kubeconfig <cluster> --out <file>` or with **Download kubeconfig** on the
  cluster page, beside **Download talosconfig** in the panel now named **Administrator access**. It
  gives full Kubernetes administrator access until it expires, whatever the cluster's role bindings
  say, and nothing revokes it. The Enter key in the hours field no longer downloads a talosconfig:
  press the button of the file you want. `bronzewardctl cluster talosconfig` now also warns that a
  file may be out when a repeat is incomplete or a Ctrl-C ends its first read, and the page says
  "1 minute" and "1 second" where it gave a lifetime's limit. After **Repeat exactly** returns a
  talosconfig that the browser will not save, the page says it reached the page, not that you did
  not receive it. Fixes ginsys/bronzeward#1486.

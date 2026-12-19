Added
- A `warden` who is a person can get a cluster's administrator talosconfig with
  `bronzewardctl cluster talosconfig <cluster> --out <file>` or with **Download talosconfig** on the
  cluster page. The command writes the file with mode 0600, never over another one; the browser saves
  it as a download. Neither shows it, and both say that nothing revokes it before it expires.
  Fixes ginsys/bronzeward#1481.

Added
- The web console has a Grants page for `admin`: the stored grants with their state, one grant, a
  form that grants a role on the whole installation or on named clusters, and revocation with a
  reason. A role held on any cluster, not only on the whole installation, now enables the console's
  control, so that a grant of named clusters can be used there; the server refuses an act on another
  cluster. Refs ginsys/bronzeward#1346.

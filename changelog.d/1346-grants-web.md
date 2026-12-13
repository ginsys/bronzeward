Added
- The web console has a Grants page for `admin`: the stored grants with their state, one grant, a
  form that grants a role on the whole installation or on named clusters, and revocation with a
  reason. Refs ginsys/bronzeward#1346.

Changed
- The web console enables a control for a role held on any cluster, not only on the whole
  installation, so that a grant of named clusters can be used there; the server refuses an act on
  another cluster. Refs ginsys/bronzeward#1346.

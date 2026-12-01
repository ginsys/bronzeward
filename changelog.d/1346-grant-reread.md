Fixed
- Admin actions, freeze and unfreeze now check the actor's stored grants again before they commit, so
  a grant revoked while the request waits stops it. Refs ginsys/bronzeward#1346.

Added
- An admin can grant a person a role for the whole installation and revoke it, through new API routes
  (API revision 27). Revoking a `warden` or `admin` grant also ends the standing approval rules that
  person wrote, even when a group mapping still gives the role. A new server command,
  `bronzeward grant-admin`, gives the first `admin`, or one when no admin can act. Grants of named
  clusters are refused, and no client command or page for grants exists yet. Refs
  ginsys/bronzeward#1346.

Fixed
- Admin actions, freeze and unfreeze now check the actor's stored grants again before they commit, so
  a grant revoked while the request waits stops it. Refs ginsys/bronzeward#1346.

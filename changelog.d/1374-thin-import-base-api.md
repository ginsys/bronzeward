Added
- A `warden` can thin a machine's applied import base in a draft, `PUT /drafts/{id}/import-bases/{machine}` with the paths to remove.
  The server derives the thinner base from the applied one, keeps every reference, stores no path, and carries it to publication; it is
  refused as stale if the machine's applied base moved first. A machine whose desired base is a thinner one than its applied base
  reports `pendingConvergence`, and an `adopt` plan of such a release is refused. `GET /import-base-revisions/{id}` names a thinned
  revision's `parent`, and the equivalence check accepts a thinned base of the applied one. The command line and the web console follow in
  a later change. Refs ginsys/bronzeward#1374.

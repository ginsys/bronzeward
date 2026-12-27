Changed
- A restore keeps the grants, automation tokens and standing rules of the backup: entering recovery
  mode no longer ends them, and no rule approves until recovery mode ends. One you revoked after the
  backup works again, so list a revoked person or service in `auth.deniedSubjects` before you start
  the server on the restored database. Those that an earlier version's recovery entry ended stay
  ended. Refs ginsys/bronzeward#1716.

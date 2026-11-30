Changed
- The roles are a ladder, `viewer`, `author`, `publisher`, `warden` and `admin`, each including
  those below it (API revision 25, which both clients now require). `warden` replaces `approver`, and
  `recovery-admin` folds into `admin`, which also approves. `auth.roles` refuses `approver` and
  `recovery-admin`, naming the replacement, so move their groups to `warden` and `admin`. A person
  needs `warden`, no longer `author`, to import, record inventory, supply a cluster's key or read
  whether one is held. The database schema changed in place: create existing databases again.
  Refs ginsys/bronzeward#1334.

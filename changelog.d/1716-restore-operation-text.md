Changed
- After a restore, a machine with an open operation from the backup stays closed until the normal restart. Once that operation has ended the server takes the machine on by itself, and `recovery status` says so. Refs ginsys/bronzeward#1716.

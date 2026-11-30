Added
- A `warden` can hide the stored copy of an imported configuration in which a secret value was found
  (`bronzewardctl import-base hide`, or the imported configuration's page; API revision 26, which
  both clients now require). Afterwards only a `warden` or an `admin` reads that copy and the machine
  reviews and plan changes compiled from it. The value stays stored, so rotate it. The database
  schema changed in place: create existing databases again.
  Refs ginsys/bronzeward#1084.

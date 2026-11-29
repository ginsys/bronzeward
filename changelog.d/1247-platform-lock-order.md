Fixed
- The database refuses a change of a machine's platform, and an import that removed a filled
  hostname locks the machine before the draft. A database created by an earlier build is recreated.
  Refs ginsys/bronzeward#1247.

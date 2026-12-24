Changed
- `bronzeward migrate` runs while servers of the previous release serve: the database records the
  lowest release that may still use it, `migrate` ends the sessions of older servers and refuses a
  skipped release unless `-servers-stopped` is given, and a server starts on a newer schema that
  still admits it. A database made before this change is recreated. Refs ginsys/bronzeward#1598.

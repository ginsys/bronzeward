Added
- The API stores a change that waits (the `set` of a setting at a place of a cluster), lists the
  waiting changes and undoes one, at API revision 55. A change that waits cannot be saved or sent to
  a machine yet. Refs ginsys/bronzeward#1731.

Added
- A shared fragment now records the Talos version it is made for (`contract`, such as `v1.14`) on each revision. The
  first revision of a shared name must name it (`bronzewardctl fragment set --library --contract v1.14`), a later
  revision keeps it, and a cluster's own fragment has none. Fragment heads and revisions answer it. A cluster of another
  version can still adopt the fragment. API revision 47. Refs ginsys/bronzeward#1543.

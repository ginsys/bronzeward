Fixed
- A save written from an older reading no longer replaces a change published since. A draft's first write of a
  published fragment, profile or assignment, and every write of a shared one, now names the revision its author
  read (`baseRevision`, `bronzewardctl --base`; the web editors send the revision they show) and is refused when
  that is no longer the published one. API revision 28, which both clients need: a client that names no revision
  can no longer write over a published name. Adoption entries are not covered yet. Refs ginsys/bronzeward#1366.

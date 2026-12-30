Fixed
- A library text that deletes one setting in several of its documents counts that as one delete: the
  comparison and the reads by place list it once, and a refused save names each path once, document by
  document. Deletes that differ only in other members of their mapping are the same delete. Refs
  ginsys/bronzeward#1774.

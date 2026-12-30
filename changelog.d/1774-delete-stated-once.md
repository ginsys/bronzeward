Fixed
- A library text that deletes one setting in several of its documents counts that as one delete: the
  comparison and the reads by place list it once, and a refused save names each path once, document by
  document. Refs ginsys/bronzeward#1774.

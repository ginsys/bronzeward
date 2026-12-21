Added
- The server now answers which document kinds a cluster's machines already set (`GET /clusters/{id}/document-kinds`,
  `kinds` and `legacy`), for the kind chooser's mark. An import base records its kinds when it is written, by the import
  and by thinning, and the read answers names only: it reads no stored copy, so a machine whose copy the caller may not
  read still counts. A kind set by a fragment or a profile does not. API revision 48. Refs ginsys/bronzeward#1543.

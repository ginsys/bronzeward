Added
- Publication refuses a configuration that a node of the cluster's Talos contract cannot decode (rule
  `contract-decode`), naming the document kind and path, so a newer Talos library cannot add a field
  or document that such a node refuses. Refs ginsys/bronzeward#1212.

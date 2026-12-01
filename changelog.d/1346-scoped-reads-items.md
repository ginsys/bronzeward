Changed
- A read of one resource, and the read of a list under one resource, now needs a role on the resource's
  cluster, so a person who holds a role on one cluster (a stored grant of clusters, which nothing can
  write yet) reads that cluster's resources and is refused another's. A shared fragment or profile, the
  server and the principals' names are read with a role on any cluster; the lists, the dependency reads,
  the acts and the recovery read are unchanged. Refs ginsys/bronzeward#1346.

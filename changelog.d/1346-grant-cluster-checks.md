Changed
- Every route above `viewer` that writes or acts now checks the caller's role on the cluster the request
  touches, so a person who holds a role on one cluster (a stored grant of clusters, which nothing can
  write yet) is admitted there and refused on any other; a lost `warden` role ends a rule only on the
  clusters where it was lost, and a library entry needs `author` installation-wide. Refs ginsys/bronzeward#1346.

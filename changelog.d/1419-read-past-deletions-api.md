Added
- The API lists and reads the records of deleted clusters, `GET /cluster-deletions` and `GET /cluster-deletions/{id}`, for a `viewer` or
  above with that role on the whole installation: who deleted each cluster and when, the cluster's and its machines' names, the number of
  records of each kind and the places left in the secret store. The `Location` a deletion answers now resolves. The command line and
  the web console follow in a later change. Refs ginsys/bronzeward#1419.

Changed
- A list now holds only the rows of the clusters its reader may read, each page filled from them, and the
  adoption reads, a draft's impact and the refusal of a duplicate machine identity key leave out other
  clusters' names, so a person who holds a role on one cluster (a stored grant of clusters, which nothing
  can write yet) sees that cluster's rows and nothing of another's. A person with a role installation-wide
  sees every row, as before. Refs ginsys/bronzeward#1346.

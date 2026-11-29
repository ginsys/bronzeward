Fixed
- An operator's abandonment of an ingestion whose claim lapsed while the request waited for it is
  refused `409 conflict`, instead of answering 200 and writing the abandonment. Refs
  ginsys/bronzeward#1247.

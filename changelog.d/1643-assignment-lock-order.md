Fixed
- An assignment edit or an ingestion start no longer deadlocks with a publication and another
  request on the same machine, such as a drift observation, an adoption or a bulk approval. Some
  requests now wait less; no answer changes. Two proposal acceptances that name the same fragments
  in opposite orders no longer deadlock. Fixes ginsys/bronzeward#1643.

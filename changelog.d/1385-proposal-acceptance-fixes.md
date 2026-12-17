Fixed
- Accepting proposed shared fragments no longer refuses a fragment's name for a profile that no machine
  of the cluster selects, because such a profile composes nothing. Reading the proposals no longer
  turns a refusal of the request itself, such as a query it does not take, into a "could not finish in
  time" answer when the time had also run out.
  Refs ginsys/bronzeward#1385.

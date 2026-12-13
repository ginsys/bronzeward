Fixed
- In the web console, the profile and fragment pickers of an assignment and the fragment picker of a
  cluster's profile now offer each shared name the cluster follows, unless the draft stops following it,
  and each shared fragment or profile the draft adopts or edits. A followed name stands at the revision
  the cluster follows, unless the draft or the cluster's own fragment or profile of that name comes
  first. A shared name that the cluster does not follow and the draft neither adopts nor edits is not
  offered. Before, a followed shared name could be selected only with `bronzewardctl`. The assignment
  editor also shows a name that holds control characters as not shown. Refs ginsys/bronzeward#1355.

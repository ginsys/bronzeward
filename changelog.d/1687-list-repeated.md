Changed

- A publication is refused when it would give a machine a list of its imported configuration twice, once
  from the import and once from a fragment. The answer names each list and the fragments that hold it. This
  also stops a cluster whose applied release already holds such a list, until the machine stops selecting
  the fragment or selects one that leaves out the list. Fixes ginsys/bronzeward#1687.

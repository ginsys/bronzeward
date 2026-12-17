Fixed
- The shared-settings page and `bronzewardctl proposal` commands: the command `proposal list` points to
  can be pasted as printed and names the cluster by identifier; the proposals are still shown, as counts
  and with no machine identifier, when the machine names cannot be read, and with the draft choice off when the
  drafts cannot be read; the page reads a draft it made again before using it; and a draft creation with
  an unknown outcome says how to recover.
  Refs ginsys/bronzeward#1473.

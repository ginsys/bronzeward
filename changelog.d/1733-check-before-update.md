Added
- Before you update, `bronzeward check-library` now also names, on `note:` lines, what the update to
  saved versions changes: each open draft, which can only be read and discarded afterwards, and each
  machine that a save with no change would give another configuration, or whose imported text cannot
  be read as settings. It also judges each cluster's newest release, so its first count grows and a
  release the new version cannot compose is refused or not checked. Its last line ends with the count
  of the `note:` lines. Refs ginsys/bronzeward#1733.

Fixed

- A document with a `kind` or a `name` and nothing else but a `version`, without an `apiVersion`, was saved and then
  missing from every release, without a word. It is now refused when it is saved and when it is imported: add
  `apiVersion`, or remove the document. One that is already stored stops the publication of its machine, and the
  library check names it. Fixes ginsys/bronzeward#1707.

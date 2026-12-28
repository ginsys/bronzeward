Fixed
- A fragment or imported text that holds only empty documents, such as `---` alone, is refused as
  `schema-unloadable` instead of failing as an internal error. Refs ginsys/bronzeward#1732.

Fixed
- A fragment or imported text that holds only empty documents, such as `---` alone, is refused as
  `schema-unloadable` instead of failing as an internal error. Refs ginsys/bronzeward#1732.
- A refused draft write or import whose text starts with empty documents names each document as the
  submitted text numbers it, where a secret or a reference is refused. Refs ginsys/bronzeward#1732.
- A mark inside an embedded document is no longer refused as `reserved-text` when the text starts
  with empty documents. Refs ginsys/bronzeward#1732.

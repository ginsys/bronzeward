Fixed

- Two texts were saved and then missing from every release, without a word: a document with a `kind` or a `name`
  and nothing else but a `version`, without an `apiVersion`; and an entry whose key is null (`~`, `null`), for example
  under `machine.sysctls`. Both are now refused when they are saved and when they are imported: write a complete
  document (`apiVersion`, `kind` and its fields, no `version` line) or remove it; write the key in quotes or remove the
  entry. A delete directive under a null key, which did delete, is refused too: write the key in quotes, which deletes
  the same entry. A text that is already stored stops the publication of its machine, and the library check names it.
  Fixes ginsys/bronzeward#1707.

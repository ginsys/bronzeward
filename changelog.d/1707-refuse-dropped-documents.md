Fixed

- Two texts were saved and then missing from every release, without a word: a document with a `kind` or a `name`
  and nothing else but a `version`, without an `apiVersion`; and an entry whose key is null (`~`, `null`), for example
  under `machine.sysctls`. Both are now refused when they are saved and when they are imported: add `apiVersion` (and
  `kind`, where it is missing) or remove the document; write the key in quotes or remove the entry. A text that is already stored stops the publication
  of its machine, and the library check names it. Fixes ginsys/bronzeward#1707.

Fixed
- A document that holds a `$patch: delete` and also uses a YAML alias, or that writes a delete under a
  merge key (`<<`), is refused when you save it: Talos can remove another setting than the text reads
  as removing. Write the aliased value out, and the delete where the setting is. Refs
  ginsys/bronzeward#1774.

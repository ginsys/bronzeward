Fixed
- A value that reads of a machine or a place show no longer turns a null into an empty text where the
  stored text repeats a null by a YAML alias, or where the null is the name of a setting inside a list.
  Refs ginsys/bronzeward#1731.

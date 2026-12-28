Fixed
- A YAML file inside a configuration keeps a null name as a null where Bronzeward writes that file
  again to rename a secret reference; it became an empty text. Refs ginsys/bronzeward#1731.

Fixed
- A `$patch: delete` written through a YAML alias is refused when you save it: Talos does not read it
  as a delete. Refs ginsys/bronzeward#1774.

Added
- The API stores two more changes that wait: "Use the wider value" (`unset`) and "Leave it out
  here" (`leave-out`), at API revision 58. Nothing compares, publishes or applies them yet.
  A typed value with a YAML alias, or nested more than 64 deep, is refused (`not-a-setting`), and
  so is a pointer of more than 64 steps (`too-long`). Refs ginsys/bronzeward#1731.

Security

- A publication refused for a fragment no longer shows a secret value as that fragment's name where its message
  redacts the name: where the name is a value of a secret reference, or holds a text value of six bytes or more.
  The refusal and `bronzeward check-library` then give the name as `<redacted>`. A refusal stored before this change
  keeps what it was stored with. Fixes ginsys/bronzeward#1703.

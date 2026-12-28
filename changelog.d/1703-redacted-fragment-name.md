Security

- A refused publication no longer shows a secret value as the name of the fragment it refuses. Where the
  fragment's name is, or holds, a value of a secret reference, the refusal and `bronzeward check-library` give the
  name as `<redacted>`, as their message does. A refusal stored before this change keeps what it was stored with.
  Fixes ginsys/bronzeward#1703.

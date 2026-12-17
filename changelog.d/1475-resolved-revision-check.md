Fixed
- `bronzewardctl` sends nothing when the revision the server's answer resolves a name to is not one
  revision ID: `profile set`, `fragment adopt` and `profile adopt` could send it and print a repeat
  command that did not repeat it. Fixes ginsys/bronzeward#1475.

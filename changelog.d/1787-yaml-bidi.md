Fixed
- `bronzewardctl -o yaml` writes a bidirectional control character as `\uNNNN`, as `-o json` does, and not
  as itself. Fixes ginsys/bronzeward#1787.

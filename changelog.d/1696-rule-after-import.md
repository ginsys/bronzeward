Fixed

- A standing rule no longer approves an apply plan of a machine after another imported configuration was
  published for it and not applied. The next release could lack the settings that a split had moved into
  fragments, and the rule sent it with no person involved. Refs ginsys/bronzeward#1696.

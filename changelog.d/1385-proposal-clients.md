Added
- A person can share the settings that a cluster's machines repeat. `bronzewardctl proposal list`,
  `show` and `accept`, and the console page "Settings your machines share" (the cluster's page links
  it once two machines have a release applied), show the fragments Bronzeward proposes, with the
  machines each covers and the machines it leaves out, and put the ones a person accepts into an empty
  draft or a new one. Accepting changes nothing on a machine until the draft is published and a plan
  is approved. `list` prints no text of an imported configuration, and `show` works on a terminal
  only.
  Refs ginsys/bronzeward#1385.

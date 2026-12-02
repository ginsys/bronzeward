Changed
- The web console now shows a machine's configuration as sections of key and value, with each secret as a badge and the
  text one press away: on the machine's page as "Configuration it would receive" (its Desired release's review, read once
  for that release) and on the release review in place of one block of text. It reads a release's redacted text with the
  parser of an imported configuration, adds no route, and shows what the contract's schema does not describe under Other
  settings. Refs ginsys/bronzeward#1352.

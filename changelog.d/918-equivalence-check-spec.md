Added
- The specification now covers a check of whether a published release's configuration texts give a
  machine the same configuration as the applied release's. It reads no secret: a stand-in takes each
  key's place, so "same" is about the texts, not about what the machine receives. It answers only
  where no fragment holds a secret or writes where one stands. It also covers how a machine's imported
  configuration is made thinner by naming what to remove. Neither is built yet.
  Refs ginsys/bronzeward#918.

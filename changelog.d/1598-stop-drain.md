Changed
- A stopping server waits for a send to a machine in flight and records the answer, for at most
  `execution.maxTransportDeadline` plus 15 seconds; a second signal ends it at once.
  Refs ginsys/bronzeward#1598.

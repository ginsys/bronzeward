Changed
- A stopping server waits for a send to a machine in flight and records the answer, for at most
  `execution.maxTransportDeadline` plus 15 seconds; a second signal ends it at once. An operation
  whose send the machine accepted is completed by the server that takes it over.
  Refs ginsys/bronzeward#1598.

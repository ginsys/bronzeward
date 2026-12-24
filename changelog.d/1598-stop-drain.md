Changed
- A stopping server waits for a send to a machine in flight and records the answer, for at most
  `execution.maxTransportDeadline` plus 15 seconds; a second signal ends it at once. An operation
  whose send was answered stays `verifying` until another server, or the replacement, observes it.
  Refs ginsys/bronzeward#1598.

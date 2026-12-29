Added
- The API compares what one machine gets from the stored cluster with what it would get with the
  changes that wait, setting by setting, at API revision 62 (`GET
  /clusters/{id}/changes/comparison`). Where a change stands at a setting that today's order of
  composition still decides, the machine is not compared. No page or command shows it yet. Refs
  ginsys/bronzeward#1731.

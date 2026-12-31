Added
- The API compares what one machine gets from the stored cluster with what it would get with the
  changes that wait, setting by setting, at API revision 62 (`GET
  /clusters/{id}/changes/comparison`). A machine is compared also where a waiting change meets a
  setting that today's order of composition decides, as on an imported cluster. A typed value or a
  newly attached item takes such a setting only where its place wins it. Else the value of today stays.
  One case is still not compared: the texts write both a value and a block at one setting, as they can
  in the extra configuration of the kubelet, today's order decides there, and a waiting change meets
  it. Refs ginsys/bronzeward#1731.

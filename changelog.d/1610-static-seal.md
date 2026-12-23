Added
- The included OpenBao can unlock itself after a restart with a key in a Secret
  (`deploy/kubernetes/options/openbao-static-seal`), with restart and snapshot restore tested. The web
  container no longer asks for an added capability. Refs ginsys/bronzeward#1610.

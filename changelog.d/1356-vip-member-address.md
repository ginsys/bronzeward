Fixed
- Connecting a cluster whose control-plane nodes share a virtual IP records each node at its own
  address, whatever order the cluster lists them in. Where Bronzeward cannot tell a node's own address
  from the shared one, it records nothing for that node and asks: the Connect page shows a choice with
  no address preselected, `bronzewardctl cluster discover` prints no ready `machine add` line for it,
  and `cluster onboard` stops before any write until each such node has a
  `--machine-address <node ID or hostname>=<ip>`. An onboarding that finds a node already recorded at
  another address says so and changes nothing. API revision 29, which both clients now require.
  Closes ginsys/bronzeward#1356.

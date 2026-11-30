Fixed
- The web console's plan page no longer enables Cancel plan for a publisher who did not create the
  plan, which the server refuses. The control then shows the missing roles, and for a publisher also
  says that a publisher cancels only the plans it created. An approver or recovery-admin keeps the
  control on every plan. Refs ginsys/bronzeward#1247.

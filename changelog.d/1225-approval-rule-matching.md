Added
- A standing approval rule now approves a plan that fits it, as the plan is created (API revision
  24): an adoption, or an apply without a reboot, of a worker, whose composed revisions the rule
  lists. The controller then sends it as an approved plan. A control plane, a revert, a drifted
  machine and unlisted content wait for a person. A rule's revocation, expiry, its author's lost
  `approver` role or identity revocation revoke the plans it approved that are not committed.
  `POST /plans` takes `skipStandingRules`, which the web apply page, its "Adopt these machines"
  button and `bronzewardctl apply` send, so the approval of their plans stays the person's. The approval, the plan views and the timelines say "approved by
  rule …, written by …"; a client that reads an approval's `approver` must accept `null`. A database
  from an earlier build is recreated. Refs ginsys/bronzeward#1225.

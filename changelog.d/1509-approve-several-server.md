Added
- `POST /approvals` (API revision 44) approves the plans a `warden` was shown, of one cluster or several, in one
  act that records one approval per plan. The person needs `warden` on the cluster of each plan. If any plan cannot
  be approved, none is, and the answer names each plan with its reason. The audit trail shows the approvals under
  one act, `plan.approve-many`. Starting each apply stays `POST /plans/{id}/apply-starts`. The command and the web
  console follow. Part of ginsys/bronzeward#1509.

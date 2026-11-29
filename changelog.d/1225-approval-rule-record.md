Added
- Standing approval rules can be written, read and revoked over the API (`POST` and `GET
  /approval-rules`, `POST /approval-rules/{id}/revocations`, API revision 23): a person with the
  `approver` role names a cluster, adoption or apply without a reboot, the approved revisions, the
  machines and an expiry of at most 30 days. A rule ends when it is revoked or when a request of
  its author arrives without the role. No rule approves a plan yet, and the command line and the
  web console do not show rules. A database from an earlier build is recreated. Refs
  ginsys/bronzeward#1225.

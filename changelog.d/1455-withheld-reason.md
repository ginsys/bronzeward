Added
- A plan change that cannot be shown now says why. The plan's diff carries `withheldReason`
  (`hidden`, `no-redacted-form`, `pending-convergence` or `unpairable`; API revision 38), and
  `bronzewardctl plan show`, a batch `apply`, the console's plan page and its Show apply step name
  that cause. A client that reads no reason
  (an older server, or a plan stored before this revision) keeps its older words. No secret and no
  path appears in the reason.
  Fixes ginsys/bronzeward#1455.

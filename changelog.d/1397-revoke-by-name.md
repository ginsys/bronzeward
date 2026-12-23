Changed
- The console's Recovery page now chooses the identity to revoke by name instead of asking for its
  identifier. The server answers the list to an `admin` (`GET /identities`, API revision 50); against
  an earlier server the page offers revocation by issuer and subject alone. `bronzewardctl identity
  revoke` is unchanged. Fixes ginsys/bronzeward#1397.

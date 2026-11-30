Fixed
- `bronzewardctl` now tries to revoke a refresh token that the identity provider did not rotate,
  waiting at most 10 s, and `-v` names the proxy that requests to the identity provider go through.
  Refs ginsys/bronzeward#1247.

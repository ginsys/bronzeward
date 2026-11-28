Added
- An automation can now renew its own token through the API: `POST /identity/token-renewals`, no
  body, for a service identity holding `viewer`, `author` or `publisher` (a human is refused). The
  new token holds the caller's roles and permissions and lives as long as the token it replaces, at
  most 90 days; the replaced token stops working at once, and a token an operator replaced or revoked
  meanwhile cannot renew. The token is in the answer once: a repeat of the request answers `409`, and
  an automation that loses the reply waits for the operator to run `bronzeward token rotate`. API
  revision 20. Refs ginsys/bronzeward#1224.

Security
- Before it sends a configuration, Bronzeward now checks the node's identity again on the
  connection that sends it, and never reconnects that connection. An address that moved to another
  machine after the earlier check, such as a shared virtual IP, gets nothing. This one connection
  ignores an `HTTPS_PROXY` set for the server. Refs ginsys/bronzeward#1356.

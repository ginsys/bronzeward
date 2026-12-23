Added
- Bronzeward renews the OpenBao tokens it reads from files, reads a replaced token file without a
  restart, and logs each identity's token status. Give each token a period and the `bw-token-self`
  policy; an existing token without it is logged `denied` and works until it expires.
  Fixes ginsys/bronzeward#1603.

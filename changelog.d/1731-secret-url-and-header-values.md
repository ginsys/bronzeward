Changed
- The web client treats the SideroLink API URL and each header of an external manifest as a password
  or key: the form of a text takes a reference there and no plain value. The URL can hold a join
  token, and a header can hold a credential for the download. Refs ginsys/bronzeward#1731.

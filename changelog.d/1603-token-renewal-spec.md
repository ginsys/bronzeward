Added
- The specification now covers Bronzeward renewing the OpenBao tokens it reads from files: the
  operator creates periodic tokens with one extra policy, a replaced token file is read without a
  restart, and a renewal that fails or a token that is ending shows in the log. It is not built
  yet. Refs ginsys/bronzeward#1603.

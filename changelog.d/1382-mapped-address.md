Fixed
- Connecting a cluster no longer says a machine's address changed when it was recorded in its
  IPv4-mapped IPv6 form, such as `[::ffff:10.0.0.1]:50000`, and the run reads the plain `10.0.0.1`
  (or the reverse): both `bronzewardctl cluster onboard` and the web Connect page compare the
  address as its IPv4 form. A different address still reads as changed. Fixes ginsys/bronzeward#1382.

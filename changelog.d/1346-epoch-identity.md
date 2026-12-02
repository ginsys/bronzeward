Changed
- The command line and the web console now confirm the epoch with `GET /identity`, which needs no
  role, instead of `GET /recovery`. A person who holds roles on one cluster only can then have a
  write repeated after a lost answer, as before. `bronzewardctl status` and the recovery banner show
  what they can without `GET /recovery` for such a person. Refs ginsys/bronzeward#1346.

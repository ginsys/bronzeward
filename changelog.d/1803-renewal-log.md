Fixed
- A renewal of a server's registration that the database did not confirm is logged as tried again, not as
  "the run stops". No line about an unconfirmed commit says "the run stops" any more, a run's own line
  included. Fixes ginsys/bronzeward#1803.

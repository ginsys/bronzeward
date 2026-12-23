Changed
- A release is refused unless it adds a migration, names the previous release's schema version, and
  neither `bronzewardctl` nor the console declares a minimum API revision above the one the previous
  release's server serves. Refs ginsys/bronzeward#1598.

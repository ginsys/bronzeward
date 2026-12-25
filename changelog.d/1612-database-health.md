Fixed
- Kubernetes: with an included PostgreSQL the app now waits until the database is ready, so `migrate`
  no longer starts before it. Both containers now wait 10 seconds before they stop, so that replacing a
  pod does not fail requests a gateway still sends to it (needs Kubernetes 1.30 or later).
  Refs ginsys/bronzeward#1612.

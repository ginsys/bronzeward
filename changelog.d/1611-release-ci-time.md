Fixed
- A release can finish: the release workflow passes the two App secrets to the shared workflow, and a
  pull request that changes only `VERSION`, `CHANGELOG.md` and changelog fragments runs only the checks
  that read them, so the release pull request merges within the release's wait.
  Refs ginsys/bronzeward#1611.

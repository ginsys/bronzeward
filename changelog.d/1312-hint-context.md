Fixed
- Every command that `bronzewardctl` prints for you to run next names the context the run used (`bronzewardctl --context <name> ...`), so it reaches the same server when the current context has changed since. The command fields of `-o json` and `-o yaml` output carry `--context` too. Refs ginsys/bronzeward#1312.

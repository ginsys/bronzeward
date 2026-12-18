Changed
- A CI test compares what the Talos machinery module renders from committed inputs, so the
  dependency bot's configuration allows its patch and digest updates to merge automatically with CI
  green; a patch still needs a person's commit for the three CLI transcripts that name the library
  version. A minor or major stays behind the dependency dashboard tick and does not merge
  automatically, and a security fix is allowed to under the same two checks. Refs
  ginsys/bronzeward#1212.

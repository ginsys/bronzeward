Changed
- A CI test compares what the Talos machinery module renders from committed inputs, so the
  dependency bot's configuration allows its patch and digest updates to merge automatically with CI
  green; a patch still needs a person's commit for the three CLI transcripts that name the library
  version. An ordinary minor or major stays behind the dependency dashboard tick and does not merge
  automatically. A security fix may merge automatically too with CI green, this test and the
  transcripts included. Refs ginsys/bronzeward#1212.

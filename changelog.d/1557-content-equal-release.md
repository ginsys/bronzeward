Added
- A release that holds the same content as the one a machine has applied, differing only in how a value is quoted, no longer leaves the machine pending convergence: publication records the match per machine, and the machine read gains `contentEqual` (API revision 49). Digests, plans, drift and read-backs stay byte-based. Refs ginsys/bronzeward#1557.

Fixed
- A comparison, a read by place and a machine's read of a configuration with very many settings look
  up the texts at each setting once, so some of them answer sooner. No answer changes. Refs
  ginsys/bronzeward#1774.

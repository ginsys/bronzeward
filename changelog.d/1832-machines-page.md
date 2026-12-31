Changed
- The Machines page shows each machine in the same state, word and colour as the page of its cluster, with counts above
  the list and, on a changed machine, "Decide on the change". It reads one position for each machine shown.
  `bronzewardctl machine list` uses the console's words for an adopted and for a changed machine. A reading that
  matches no release says which release it differs from. Fixes ginsys/bronzeward#1832.

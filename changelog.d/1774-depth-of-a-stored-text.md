Fixed
- A text in which many settings stand deep or under long names is now refused (`text-too-large`)
  when what stands before its entries comes to more than 4 MiB, at API revision 63: a text of
  508 KB of that shape built a configuration of 62 MB. A flat text of 500 KB is taken as before and
  can still make the server use some 600 MB. A text already stored over the bound is not written
  out: its readers say that it cannot be read, and a publication names it. Refs
  ginsys/bronzeward#1774.

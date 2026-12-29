Fixed
- A text with very many settings or list items, or with them deep or under long names, is now
  refused (`text-too-large`) when the paths of its keys and list items, with the indentation of its
  further lines, come to more than 4 MiB, at API revision 63: a text of 508 KB built a
  configuration of 62 MB. Some texts that were taken before are refused now, such as a flat list of
  250,000 items. A text already stored over the bound is named by a publication, and the reads that
  compose or parse it say that it cannot be read. Refs ginsys/bronzeward#1774.

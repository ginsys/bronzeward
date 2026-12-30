Fixed
- Saving a library text with very many settings, or very many documents of one name, is answered in
  seconds: the rules compared each setting, and each document's side of one, with every other one, so
  a text of 512 KiB with 33,460 short settings or 30,000 documents kept the server busy for over a
  minute. Refs ginsys/bronzeward#1774.

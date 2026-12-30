Fixed
- Saving a library text with very many settings, or with very many documents that give the same
  setting, is answered in seconds: the rules compared each of them with every other one, so a text of
  512 KiB with 33,460 short settings or 30,000 such documents kept the server busy for over a minute.
  Refs ginsys/bronzeward#1774.

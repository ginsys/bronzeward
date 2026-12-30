Fixed
- Saving a library text with very many settings is answered in seconds: the rules compared each
  setting with every other one, so a text of 512 KiB with 33,460 short settings kept the server busy
  for over two minutes. Refs ginsys/bronzeward#1774.

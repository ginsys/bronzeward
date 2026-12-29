Fixed
- A small text with YAML aliases can no longer make the server use a large amount of memory. A text
  with an alias that writes out to more than 512 KiB (`text-too-large`), or one that nests more than
  128 deep (`text-too-deep`), is refused, at API revision 60. A text already stored over a bound is
  not written out: its readers say that it cannot be read, and a publication names it. Refs
  ginsys/bronzeward#1767.

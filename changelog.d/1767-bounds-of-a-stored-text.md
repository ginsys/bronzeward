Fixed
- A text with a YAML alias that holds more than 512 KiB written out, its indentation not counted
  (`text-too-large`), and a text that nests more than 128 deep (`text-too-deep`), are refused, at
  API revision 60. This stops the short texts that repeat one block many times. A text within both
  bounds can still use much memory where many entries stand deep (ginsys/bronzeward#1774). A text
  already stored over a bound is not written out: its readers say that it cannot be read, and a
  publication names it. Refs ginsys/bronzeward#1767.

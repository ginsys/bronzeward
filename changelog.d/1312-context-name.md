Fixed
- `context add` now refuses a context name that a printed command could not name, such as one with a
  control character, and says which character to leave out. A contexts file that already holds such
  a name keeps working. Refs ginsys/bronzeward#1312.

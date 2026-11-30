Fixed
- `bronzewardctl` refuses a server below its minimum API revision before it looks a machine name up
  for a write, and refuses a repeat that gives a machine by name instead of its ID, in `drift adopt`
  too. Refs ginsys/bronzeward#1247.

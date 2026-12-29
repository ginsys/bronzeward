Added
- The server saves a library fragment together with profiles that hold it, all or nothing
  (`profiles` on `PUT /library/fragments/{name}`, API revision 61), and a shared fragment shows
  which profiles hold it (`heldBy`). No command or page uses it yet. Refs ginsys/bronzeward#1732.

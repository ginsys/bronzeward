Added
- The server saves a library profile with no draft and no cluster, and takes one out
  (`PUT` and `DELETE /library/profiles/{name}`, API revision 59). A profile whose fragments
  speak of one setting is refused. Refs ginsys/bronzeward#1732.

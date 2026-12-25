Fixed
- Connecting a cluster says what is wrong: a chosen file that reads as 0 bytes is named, also on the
  import page; a refused endpoint is named with the form it needs; a machine that does not answer
  names a closed network (TCP 50000 from the server) as one possible cause. The command line says
  the first and the last too, and no longer prints what stands before an `@` in a failed talosconfig
  endpoint. Fixes ginsys/bronzeward#1674.

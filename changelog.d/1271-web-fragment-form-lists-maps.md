Added
- The web console's fragment editor shows a list as rows with Move up, Move down and Remove, and a map as rows of key
  and value with Remove, where the cluster's Talos version has a schema. A move swaps whole lines and a remove deletes
  whole lines, so comments, order and every other line stay as stored. A mark typed in the marks box follows its row when
  a row moves or goes; a mark whose row was removed leaves the marks and waits to be removed, and Save sends nothing
  until each waiting mark is decided. Adding a row or a key stays in the text editor for now. Refs ginsys/bronzeward#1271.

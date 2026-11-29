Added
- In the web console's fragment editor, a field the console lists as secret shows no value box. It takes
  the name of a secret the cluster already holds, with its declaration, in the same save. *Mark as secret*
  marks any single field, and a list above **Save** names the other unmarked text values by path, so you can
  mark them. The list of secret fields does not find every secret. Refs ginsys/bronzeward#1271.

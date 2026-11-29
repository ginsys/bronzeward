Added
- The web console's fragment editor opens a Talos document as fields where the cluster's Talos version has a schema: a
  labelled control for each text, whole-number, yes-or-no and choice setting the fragment already sets, with Talos's
  description as help. An edit replaces the text of that one setting and nothing else, so comments, order and
  every other line stay as stored, and Save sends the same request as before. Lists, maps and settings the schema does
  not describe stay under Other settings, and an Edit as text button opens the text. Refs ginsys/bronzeward#1271.

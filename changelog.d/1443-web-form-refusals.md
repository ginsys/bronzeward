Fixed
- The fragment page no longer sends a reference declared at a version below 1: Save names the reference and sends nothing. A whole-number
  field that holds a line or paragraph separator names the separator, and the legacy document's first setting names the setting
  (for example `extraTags`) instead of "the setting". Fixes ginsys/bronzeward#1443.

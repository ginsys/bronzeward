Fixed
- The web console's fragment editor no longer keeps its record of the document a Save or Remove
  sent once that write can no longer be repeated. The editor's own shown and saved text is
  unchanged. After the answer, a document edited and then restored counts as changed, so Go to field
  in the form asks to save again. Refs ginsys/bronzeward#1247.

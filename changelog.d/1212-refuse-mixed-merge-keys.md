Changed

- Two configurations that could be saved before are now refused. The first has a merge key (`<<`) beside a key that
  is not a plain string, such as `1` or `true`: Talos versions do not agree on which value wins. Write the key in
  quotes, or write the merged keys out. One that is already stored stops the publication of its machine, and the
  library check names it. The second is a document of kind `InlineDataVolumeConfig`: no supported Talos version
  knows the kind, and some of them were dropped without a word. Remove the document. The web page of a refused
  import now shows the server's explanation. Refs ginsys/bronzeward#1212.

Changed
- When a machine refuses a document of its configuration as invalid, the apply now ends `rejected` after that one
  answer, and the web console and `bronzewardctl` name the kind of the document: "the main document
  (v1alpha1.Config)" or, for example, "the UserVolumeConfig document". Before, only a refusal of the main document
  did; any other left the operation unresolved and was retried. Nothing else the machine said is stored or shown.
  This covers the document kinds of Talos v1.14. A check that depends on the machine's own state ends the operation
  the same way when its refusal names a document, and a new plan is then needed once the machine is put right; one
  that names none leaves the operation unresolved, as before. Answers recorded before this change are not read
  again. Fixes ginsys/bronzeward#1653.

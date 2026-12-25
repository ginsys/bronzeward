Changed
- When a machine refuses a document of its configuration as invalid, the apply now ends `rejected` after that one
  answer, and the web console and `bronzewardctl` name the kind of the document: "the main document
  (v1alpha1.Config)" or, for example, "the UserVolumeConfig document". Before, only a refusal of the main document
  did; any other left the operation unresolved and was retried. Nothing else the machine said is stored or shown.
  This covers the document kinds of Talos v1.14, and includes checks that depend on the machine's own state: such a
  refusal also ends the operation at once, and a new plan is needed once the machine is put right. An operation that
  was already unresolved is not reclassified. Fixes ginsys/bronzeward#1653.

Changed

- Bronzeward uses the Talos library v1.15.0; machines and the supported contract stay v1.14. Before the update, run
  the new release's `bronzeward check-library -config <file>`: it names each configuration that the next publication
  would now refuse, such as a container's `args` that a later layer sets over an earlier value, which the new library
  merges differently. It reads no machine. Before the update, repair a machine that has a `UserVolumeConfig` and an
  `ExternalVolumeConfig` of one name, or a volume size of `NaN%`: the new library cannot load its configuration, so
  Bronzeward can neither read nor repair it. Publication, and `check-library` before the update, refuse a
  configuration that sets a kubelet image the configuration review cannot show (`kubernetes`). A few settings that a v1.14 node refuses, such as `grow` on a
  whole-disk user volume, now pass publication and are refused at the apply. After the update, a machine whose
  configuration was split into fragments can show "pending" after the next publication although nothing was changed,
  because the new library writes some values with quotes; an apply clears it and changes no setting. Refs
  ginsys/bronzeward#1212.

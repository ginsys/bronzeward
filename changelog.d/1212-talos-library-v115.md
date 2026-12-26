Changed
- Bronzeward uses the Talos library v1.15.0; machines and the supported contract stay v1.14. Run
  `bronzeward check-library` before the update: it names each configuration that is now refused, such
  as a setting that two layers give and a v1.14 node merges differently. A document whose file names
  are secret is refused, and so is a kubelet image that the configuration review cannot show. Refs
  ginsys/bronzeward#1212.

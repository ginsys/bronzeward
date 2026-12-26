Changed
- After an update that brings another Talos library, the comparison of a release with the applied one, and the
  proposals for shared settings, work at once. Before, no machine could be compared until it had been published and
  applied once more. "Same" means the same under the server's own library. Under a library newer than the cluster's
  Talos version, a release whose sources set a container's `entrypoint` or `args`, or a volume's `maxSize`, more than
  once can stay undecided. If that is the applied release, publish and apply one that sets it once.
  Part of ginsys/bronzeward#1212.

Fixed

- A split of a machine's imported configuration into fragments now counts for every later release once it
  is published, also before it is applied. Before, the next release went back to the whole imported
  configuration, and a list that you had moved into a fragment appeared twice. To undo a split that was
  not applied, use `import-base thin --keep-all`. Refs ginsys/bronzeward#1687.

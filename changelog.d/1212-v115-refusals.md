Fixed
- A configuration that holds a `VirtualMachineProfileConfig` document is no longer refused because "the
  kubelet image cannot be shown". The refusal of a publication whose machines name different Kubernetes
  versions names two of the machines with their versions, and the refusal of an `InlineDataVolumeConfig`
  document says why Bronzeward does not take it and what to do. Refs ginsys/bronzeward#1212.

Added

- The comparison of a machine warns, on the page **Changes** and in `bronzewardctl changes show`, where two default gateways have the same priority, and where a list of eviction limits switches other limits off. A warning stops nothing (API revision 66). Refs ginsys/bronzeward#1731.

Fixed

- A card of a machine whose keys are secrets, as of a control plane, is checked before it is written, as a card of a worker is. Refs ginsys/bronzeward#1731.

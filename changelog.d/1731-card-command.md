Added

- `bronzewardctl config cards` lists the network cards of one machine, with what waits for each and why a card cannot be changed. `bronzewardctl config card` gives one card its addresses, default gateways and DHCPv4 as one change that waits; it sends nothing where an address or a gateway of the card would go that the command does not name. Both need API revision 67. Refs ginsys/bronzeward#1731.

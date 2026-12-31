Added
- The API stores the address of one network card at one machine as one change that waits (its
  addresses, default gateways and DHCPv4 choice, API revision 64), compares it and undoes it. The page
  **Changes** and `bronzewardctl changes show` list it by what it sets. No page or command types it
  yet. It refuses a write that would drop a default route of the card without a gateway, or an address
  that cannot be read, and a write that changes no gateway but would change which default route Talos
  installs for another card. It also refuses a card typed after a waiting attach that brings a password
  or key for it under the card's own name. Refs ginsys/bronzeward#1731.

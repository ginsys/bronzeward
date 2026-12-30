Added
- The API stores the address of one network card at one machine as one change that waits (its
  addresses, default gateways and DHCPv4 choice, API revision 64), compares it and undoes it. The page
  **Changes** and `bronzewardctl changes show` list it by what it sets. No page or command types it
  yet. Refs ginsys/bronzeward#1731.

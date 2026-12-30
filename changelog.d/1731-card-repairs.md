Fixed
- The API now takes a network card write for the second card of a shared fragment, and for a card
  that also has a default route in another routing table. It refuses a write that changes no gateway
  where the write would change which default route Talos installs for another card.
  Refs ginsys/bronzeward#1731.

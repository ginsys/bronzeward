Fixed
- A write of a network card is now refused where a default route of the card goes to IPv6 through an
  IPv4 gateway or the reverse. It is also refused where a fragment that waits to be attached holds a
  password or key for the card under another name: in a VLAN inside another card's setting, in a card
  chosen by its hardware, beside a second name for a card, or in a fragment that writes a setting under
  a tag such as `!!binary`.
  Refs ginsys/bronzeward#1731.

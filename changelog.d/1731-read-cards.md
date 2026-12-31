Added
- The API reads the network cards of one machine where `cards=true` asks for them (API revision 67):
  each card's addresses, default gateways and DHCPv4 choice, and why it cannot be changed. A card
  typed after a waiting attach that brings a password or key for it is now refused. No page or
  command shows the cards yet. Refs ginsys/bronzeward#1731.

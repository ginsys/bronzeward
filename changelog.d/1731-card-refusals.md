Fixed
- The API now refuses a network card write where it would drop something: a default route of the card
  without a gateway, with the unspecified one or with a source that is not an address of the card, or
  an address or gateway that cannot be read. It also refuses a card typed after a waiting attach that
  brings a password or key for it. Refs ginsys/bronzeward#1731.

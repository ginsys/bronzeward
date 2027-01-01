Fixed
- Where no change of a network card waits, a change of it no longer drops, without a message, what
  somebody published after you read the card: the server refuses it, and the page and `config card`
  say what the card has now.
  The card list, the form and `config cards` also say before you type where a card cannot be given another
  address, because a shared text gives its address; for such a card `config card` then prints no command
  line when it stops or finds the write stale. Both need API revision 73. Refs ginsys/bronzeward#1731.

Security
- An error about the configuration file no longer shows a value from the file. Before, a connection string or a
  password written where another setting belongs could appear, whole or cut, on the terminal and in the server's log.
  The error still names the line and what was expected there. Refs ginsys/bronzeward#1212.

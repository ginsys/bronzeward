Security
- When the configuration file is not valid YAML or holds a value of the wrong type, the error no longer quotes that
  value. Before, a connection string or a password written where another setting belongs could appear, whole or cut, on
  the terminal and in the server's log. The error still names the line and what was expected there, or what to look for.
  A key of up to 32 letters and underscores is still shown, so that a mistyped setting can be found. Refs ginsys/bronzeward#1212.

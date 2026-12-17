Added
- A `warden` can thin a machine's applied imported configuration from the command line
  (`bronzewardctl import-base thin <machine> --draft <draft> --remove <path>`, which needs API revision 37) and on the page of the
  imported configuration (**Thin this configuration**: tick documents and keys, choose a draft, press once). A key that holds a
  secret reference has no tick. The draft page, `draft show` and a refused publication say, in words, when the configuration an entry
  was thinned from is no longer the applied one. No path is stored or logged.
  Fixes ginsys/bronzeward#1374.

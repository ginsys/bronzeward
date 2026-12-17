Changed
- When the outcome of a `bronzewardctl` write is unknown, the block ends with one command line that
  repeats the request, in place of the flags to add to the same input. `apply` and `cluster onboard`
  print the command that carries the run on. Fixes ginsys/bronzeward#1472.
- `--endpoint`, `--talos-endpoint`, `--kubernetes-endpoint` and `--iss` refuse a value with userinfo (`@`), so no
  printed command holds a password typed in an address.

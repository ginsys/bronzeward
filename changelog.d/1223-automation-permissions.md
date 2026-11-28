Added
- An automation token can now hold permissions beside its roles: `inventory`, `first-key` and
  `key-replacement`, none by default. `bronzeward token issue` and `rotate` take `-permissions`
  (`rotate` keeps what it is not given, and `none` clears them) and `token list` shows them. A route
  that names a permission admits a service only with it beside one of the route's roles; no route
  names one yet, so no token can do anything new. The schema changed in place: a database made by an
  earlier commit is refused and must be recreated. Refs ginsys/bronzeward#1223.

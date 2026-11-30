Changed
- A person's roles now come from stored role grants as well as from the mapped sign-in groups,
  though no route or command writes a grant yet. The database schema changed: recreate the database.
  Refs ginsys/bronzeward#1346.

Changed
- A publication records on each release machine the role its compiled configuration names,
  `controlplane`, `worker` or none; nothing reads it yet, and no route serves it. The schema changed,
  so a database migrated by an earlier build is refused and recreated. Refs ginsys/bronzeward#1225.

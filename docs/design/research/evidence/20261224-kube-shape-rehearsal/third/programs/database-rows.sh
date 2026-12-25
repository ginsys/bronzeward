#!/bin/bash
# C: row counts of the included database, read in the database's own pod. Prints "database.table count".
set -euo pipefail
W=LAB
K=(kubectl --kubeconfig "$W/state/kubeconfig" -n bronzeward)
Q=("${K[@]}" exec bronzeward-db-1 -c postgres -- psql -v ON_ERROR_STOP=1 -At)
# Assigned first, so that a failed read stops the script instead of emptying a loop.
databases=$("${Q[@]}" -d postgres -c "select datname from pg_database where not datistemplate")
found=0
for db in $databases; do
  schema=$("${Q[@]}" -d "$db" -c "select schemaname from pg_tables where tablename = 'operation'")
  [ -n "$schema" ] || continue
  found=1
  for table in cluster machine draft operation operation_event; do
    n=$("${Q[@]}" -d "$db" -c "select count(*) from \"$schema\".$table")
    echo "$db.$table $n"
  done
done
[ "$found" = 1 ]

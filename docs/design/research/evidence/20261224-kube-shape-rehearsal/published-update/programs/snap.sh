#!/usr/bin/env bash
# What must not change: each machine's configuration, read from the node (by digest, it holds keys),
# and the stored release rows. And the schema, which an update changes.
#   snap.sh LABEL    writes ev/machines-LABEL.txt and ev/schema-LABEL.txt
. "$(dirname "$0")/env.sh"
psql_() { k -n bronzeward exec bronzeward-db-1 -c postgres -- psql -d bronzeward -v ON_ERROR_STOP=1 -tA -F ' ' -c "$1"; }
{
	echo "# sha256 of each node's machine configuration, read from the node"
	for ip in "$CP_IP" "$WORKER_IP"; do
		spec=$(talos -n "$ip" get machineconfig v1alpha1 -o jsonpath='{.spec}')
		[ -n "$spec" ]
		echo "$ip $(printf %s "$spec" | sha256sum | cut -d' ' -f1)"
	done
	echo "# release tables: rows, sha256 of the rows"
	for t in $(psql_ "SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename LIKE 'release%' ORDER BY 1"); do
		echo "$t $(psql_ "SELECT count(*), coalesce(encode(sha256(convert_to(string_agg(r::text, E'\n' ORDER BY r::text), 'UTF8')), 'hex'), '-') FROM public.$t r")"
	done
} >"$E/ev/machines-$1.txt"
{
	echo "# migrations"
	psql_ "SELECT version, name FROM schema_migrations ORDER BY version"
	echo "# floor"
	psql_ "SELECT floor FROM schema_floor"
} >"$E/ev/schema-$1.txt"
cat "$E/ev/machines-$1.txt" "$E/ev/schema-$1.txt"

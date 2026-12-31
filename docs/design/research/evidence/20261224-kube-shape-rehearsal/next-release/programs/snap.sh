#!/usr/bin/env bash
# What must not change: each machine's configuration (by digest, the configuration holds keys), what
# the released client shows of the release, and the stored release rows. And the schema, which changes.
#   snap.sh LABEL    writes ev/snap-LABEL.txt (machines and releases) and ev/schema-LABEL.txt
. "$(dirname "$0")/common.sh"
ctl() { bash "$E/lab/ctl.sh" "$@"; }
psql_() { k -n "$ns" exec bronzeward-db-1 -c postgres -- psql -d bronzeward -v ON_ERROR_STOP=1 -tA -F ' ' -c "$1"; }
{
	echo "# sha256 of each node's machine configuration, read from the node"
	for ip in "$cp_ip" "$worker_ip"; do
		spec=$(talosctl -n "$ip" get machineconfig v1alpha1 -o jsonpath='{.spec}')
		[ -n "$spec" ]
		echo "$ip $(printf %s "$spec" | sha256sum | cut -d' ' -f1)"
	done
	echo "# sha256 of the rows of each release table"
	for t in $(psql_ "SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename LIKE 'release%' AND tablename <> 'release_own_text' ORDER BY 1"); do
		echo "$t $(psql_ "SELECT count(*), coalesce(encode(sha256(convert_to(string_agg(r::text, E'\n' ORDER BY r::text), 'UTF8')), 'hex'), '-') FROM public.$t r")"
	done
} >"$E/ev/snap-$1.txt"
{
	echo "# migrations"
	psql_ "SELECT version, name FROM schema_migrations ORDER BY version"
	echo "# floor"
	psql_ "SELECT floor FROM schema_floor"
	echo "# table, columns, rows"
	psql_ "SELECT table_name, count(*), (xpath('/row/c/text()', query_to_xml(format('SELECT count(*) AS c FROM public.%I', table_name), false, true, '')))[1]::text FROM information_schema.columns WHERE table_schema = 'public' GROUP BY table_name ORDER BY 1"
} >"$E/ev/schema-$1.txt"
cat "$E/ev/snap-$1.txt"

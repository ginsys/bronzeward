sql() { kubectl -n db exec pg-1 -c postgres -- psql -d bronzeward -Atc "$1"; }
segment=$(sql 'select pg_walfile_name(pg_switch_wal())')
until [[ ! $(sql "select coalesce(last_archived_wal, '') from pg_stat_archiver") < $segment ]]; do sleep 5; done

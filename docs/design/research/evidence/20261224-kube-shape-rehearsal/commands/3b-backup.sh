db_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
(umask 077 && kubectl -n db exec pg-1 -c postgres -- pg_dump -Fc bronzeward >db.dump)
bao login -no-print -method=userpass username=backup password=- <admin-password
bao_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
bao operator raft snapshot save bao.snap

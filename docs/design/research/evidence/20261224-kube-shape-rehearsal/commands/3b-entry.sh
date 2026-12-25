bronzewardctl recovery enter --stopped-at "$stopped_at" --reason "database and OpenBao restored" \
  --restored "family=database,backup=db.dump,taken-at=$db_at" \
  --restored "family=provider,backup=bao.snap,taken-at=$bao_at"

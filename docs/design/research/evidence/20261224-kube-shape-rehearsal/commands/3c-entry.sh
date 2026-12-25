bronzewardctl recovery enter --stopped-at "$stopped_at" --reason "database restored to $target" \
  --restored "family=database,backup=$backup,taken-at=$taken_at"

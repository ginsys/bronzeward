kubectl -n bronzeward exec deploy/bronzeward -c server -- \
  /bronzeward grant-admin -config /etc/bronzeward/bronzeward.yaml -subject "$SUBJECT" \
  -reason "first admin" -operator "$SUBJECT"
bronzewardctl whoami

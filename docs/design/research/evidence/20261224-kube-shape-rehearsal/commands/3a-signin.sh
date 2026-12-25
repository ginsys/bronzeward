bronzewardctl context add lab --from "https://$APP_HOST" \
  --certificate-authority "$CA" --oidc-certificate-authority "$CA" --oidc-token-file "$TOKEN_FILE"
bronzewardctl login --device

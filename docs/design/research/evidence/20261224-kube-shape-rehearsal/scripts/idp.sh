#!/usr/bin/env bash
# ZITADEL v4.21.0 with TLS on the cluster's network, set up as fixtures/dev-idp and the identity
# provider page do it. Synthetic people and passwords only.
set -euo pipefail
. "$(dirname "$0")/env.sh"

I=$W/idp
pg=$name-idpdb zitadel=$name-idp groups=$name-idpgroups
image=ghcr.io/zitadel/zitadel:v4.21.0
password='Synthetic-Pass-1!'
cp "$W/pki/idp.crt" "$W/pki/idp.key" "$I/"
env -u GOFLAGS CGO_ENABLED=0 \
	mise exec -- go build -o "$I/oidc" ./fixtures/oidc

docker run -d --name "$pg" --network "$name" --ip "$idpdb_ip" -e POSTGRES_USER=postgres -e POSTGRES_HOST_AUTH_METHOD=trust \
	"$(pin fixtures/versions.env POSTGRES_IMAGE)" >/dev/null
for _ in $(seq 60); do
	docker exec "$pg" pg_isready -q -h 127.0.0.1 -U postgres && break
	sleep 1
done
docker run -d --name "$zitadel" --network "$name" --ip "$idp_ip" --user "$(id -u):$(id -g)" -v "$I:/state" \
	-e ZITADEL_PORT=8443 -e ZITADEL_EXTERNALDOMAIN="$idp_host" -e ZITADEL_EXTERNALPORT=8443 -e ZITADEL_EXTERNALSECURE=true \
	-e ZITADEL_TLS_ENABLED=true -e ZITADEL_TLS_CERTPATH=/state/idp.crt -e ZITADEL_TLS_KEYPATH=/state/idp.key \
	-e ZITADEL_HTTPCLIENT_DENYLIST=169.254.0.0/16 -e ZITADEL_DEFAULTINSTANCE_FEATURES_LOGINV2_REQUIRED=false \
	-e ZITADEL_DATABASE_POSTGRES_HOST="$pg" -e ZITADEL_DATABASE_POSTGRES_PORT=5432 -e ZITADEL_DATABASE_POSTGRES_DATABASE=zitadel \
	-e ZITADEL_DATABASE_POSTGRES_USER_USERNAME=zitadel -e ZITADEL_DATABASE_POSTGRES_USER_PASSWORD="$password" \
	-e ZITADEL_DATABASE_POSTGRES_USER_SSL_MODE=disable -e ZITADEL_DATABASE_POSTGRES_ADMIN_USERNAME=postgres \
	-e ZITADEL_DATABASE_POSTGRES_ADMIN_PASSWORD="$password" -e ZITADEL_DATABASE_POSTGRES_ADMIN_SSL_MODE=disable \
	-e ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_USERNAME=bw-seed -e ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_NAME=bw-seed \
	-e ZITADEL_FIRSTINSTANCE_ORG_MACHINE_PAT_EXPIRATIONDATE=2099-01-01T00:00:00Z \
	-e ZITADEL_FIRSTINSTANCE_PATPATH=/state/seed.pat \
	"$image" start-from-init --masterkey MasterkeyNeedsToHave32Characters --tlsMode enabled >/dev/null

# api <method> <path> [json]: one management call with the first-instance machine user's token.
api() {
	local out code
	out=$(curl_lab -X "$1" "$issuer$2" -H @"$I/auth.header" -H 'Content-Type: application/json' ${3:+-d "$3"} -w '\n%{http_code}')
	code=${out##*$'\n'}
	out=${out%$'\n'*}
	case $code in 2??) printf '%s' "$out" ;; *) die "$1 $2: HTTP $code: $out" >&2 ;; esac
}
ready=
for _ in $(seq 180); do
	if [ -s "$I/seed.pat" ]; then
		(umask 077 && printf 'Authorization: Bearer %s\n' "$(cat "$I/seed.pat")" >"$I/auth.header")
		curl_lab -f -o /dev/null --max-time 3 -H @"$I/auth.header" "$issuer/admin/v1/settings/oidc" 2>/dev/null && ready=1 && break
	fi
	sleep 1
done
[ -n "$ready" ] || {
	docker logs --tail 30 "$zitadel" >&2
	die "Zitadel was not ready"
}
api PUT /admin/v1/settings/oidc \
	'{"accessTokenLifetime":"300s","idTokenLifetime":"300s","refreshTokenIdleExpiration":"600s","refreshTokenExpiration":"3600s"}' >/dev/null
# No offer of a second factor after the password.
api PUT /admin/v1/policies/login "$(api GET /admin/v1/policies/login | jq -c '.policy
	| del(.details, .isDefault, .idps, .secondFactors, .multiFactors) | .mfaInitSkipLifetime = "0s"
	| with_entries(select(.value != null))')" >/dev/null
project=$(api POST /management/v1/projects '{"name":"bronzeward","projectRoleAssertion":true}' | jq -er .id)
api POST "/management/v1/projects/$project/roles/_bulk" "$(jq -nc '{roles: [$ARGS.positional[] |
	{key: ., displayName: .}]}' --args bw-viewers bw-authors bw-publishers bw-approvers bw-recovery)" >/dev/null
cli=$(api POST "/management/v1/projects/$project/apps/oidc" '{"name":"bronzewardctl",
	"redirectUris":["http://127.0.0.1/callback"],"responseTypes":["OIDC_RESPONSE_TYPE_CODE"],
	"grantTypes":["OIDC_GRANT_TYPE_AUTHORIZATION_CODE","OIDC_GRANT_TYPE_REFRESH_TOKEN","OIDC_GRANT_TYPE_DEVICE_CODE"],
	"appType":"OIDC_APP_TYPE_NATIVE","authMethodType":"OIDC_AUTH_METHOD_TYPE_NONE",
	"accessTokenType":"OIDC_TOKEN_TYPE_JWT"}' | jq -er .clientId)
web=$(api POST "/management/v1/projects/$project/apps/oidc" "$(jq -nc --arg w "https://$app_host" '{name: "bronzeward-web",
	redirectUris: [$w + "/callback"], postLogoutRedirectUris: [$w + "/signed-out"],
	responseTypes: ["OIDC_RESPONSE_TYPE_CODE"], grantTypes: ["OIDC_GRANT_TYPE_AUTHORIZATION_CODE", "OIDC_GRANT_TYPE_REFRESH_TOKEN"],
	appType: "OIDC_APP_TYPE_USER_AGENT", authMethodType: "OIDC_AUTH_METHOD_TYPE_NONE",
	accessTokenType: "OIDC_TOKEN_TYPE_JWT"}')" | jq -er .clientId)
: >"$I/users"
for h in h-recovery:bw-recovery h-viewer:bw-viewers h-none:; do
	uid=$(api POST /v2/users/human "$(jq -nc --arg u "${h%%:*}" --arg p "$password" '{username: $u,
		profile: {givenName: $u, familyName: "synthetic"}, email: {email: ($u + "@example.invalid"), isVerified: true},
		password: {password: $p, changeRequired: false}}')" | jq -er .userId)
	[ -z "${h#*:}" ] || api POST "/management/v1/users/$uid/grants" "$(jq -nc --arg p "$project" --arg r "${h#*:}" \
		'{projectId: $p, roleKeys: [$r]}')" >/dev/null
	echo "${h%%:*} $uid" >>"$I/users"
done
docker run -d --name "$groups" --network "$name" --ip "$groups_ip" --user "$(id -u):$(id -g)" \
	-v "$I:/state:ro" --entrypoint /state/oidc "$image" \
	groups -signing-key /state/groups.key -project "$project" -listen 0.0.0.0:8090 >/dev/null
sleep 3
target=$(api POST /v2/actions/targets "{\"name\":\"bw-groups\",\"restCall\":{\"interruptOnError\":true},
	\"endpoint\":\"http://$groups:8090/groups\",\"timeout\":\"5s\"}")
(umask 077 && jq -er .signingKey <<<"$target" >"$I/groups.key")
api PUT /v2/actions/executions "{\"condition\":{\"function\":{\"name\":\"preaccesstoken\"}},
	\"targets\":[\"$(jq -er .id <<<"$target")\"]}" >/dev/null
cat >"$W/idp.env" <<EOF
project=$project
cli_client=$cli
web_client=$web
groups_target=$(jq -er .id <<<"$target")
EOF
cat "$W/idp.env"

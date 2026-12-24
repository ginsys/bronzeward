# shellcheck shell=bash
# shellcheck disable=SC2154 # issuer comes from env.sh, sourced first
# Sourced after env.sh: api <method> <path> [json], a management call to the lab's ZITADEL.
api() {
	local out code
	out=$(curl_lab -X "$1" "$issuer$2" -H @"$W/idp/auth.header" -H 'Content-Type: application/json' ${3:+-d "$3"} -w '\n%{http_code}')
	code=${out##*$'\n'}
	out=${out%$'\n'*}
	case $code in 2??) printf '%s' "$out" ;; *) die "$1 $2: HTTP $code: $out" ;; esac
}

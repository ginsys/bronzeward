#!/usr/bin/env bash
# The route. A Cilium Gateway in another namespace that admits this one by label, and the
# BackendTLSPolicy the template makes. Controls: plain HTTP, a wrong authority, an unadmitted namespace.
set -euo pipefail
. "$(dirname "$0")/env.sh"

code() { curl_lab -o /dev/null -w '%{http_code}' --max-time 10 "$1" 2>/dev/null || true; }
until_code() { # <url> <wanted> <attempts>
	local c
	for _ in $(seq "$3"); do
		c=$(code "$1")
		[ "$c" = "$2" ] && break
		sleep 3
	done
	echo "$1 -> $c"
	[ "$c" = "$2" ]
}
until_not_200() {
	local c
	for _ in $(seq 40); do
		c=$(code "$1")
		[ "$c" != 200 ] && break
		sleep 3
	done
	echo "$1 -> $c"
	[ "$c" != 200 ]
}

if [ "${1:-}" != controls ]; then # "controls" goes on from a route that already answers
say "the Gateway, in its own namespace"
k create namespace gateway
k -n gateway create secret tls public-tls --cert="$W/pki/gateway.crt" --key="$W/pki/gateway.key"
k apply -f - <<EOF
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: public, namespace: gateway}
spec:
  gatewayClassName: cilium
  addresses: [{type: IPAddress, value: $app_ip}]
  listeners:
    - name: https
      protocol: HTTPS
      port: 443
      hostname: "$app_host"
      tls: {mode: Terminate, certificateRefs: [{name: public-tls}]}
      allowedRoutes: {namespaces: {from: Selector, selector: {matchLabels: {routes: public}}}}
    - name: http
      protocol: HTTP
      port: 80
      allowedRoutes: {namespaces: {from: Selector, selector: {matchLabels: {routes: public}}}}
EOF
k label namespace "$ns" routes=public
k -n gateway wait --for=condition=Programmed gateway/public --timeout=300s

say "exposure.type: httproute"
k -n "$ns" patch resourcesetinputprovider bronzeward --type=merge -p '{"spec":{"defaultValues":{
	"internalTLSCAConfigMap":"bronzeward-internal-ca",
	"exposure":{"type":"httproute","gateway":{"name":"public","namespace":"gateway","sectionName":"https"}}}}}'
k -n "$ns" wait --for=create httproute/bronzeward --timeout=300s
k -n "$ns" wait --for=create backendtlspolicy/bronzeward --timeout=300s
if ! until_code "https://$app_host/" 200 60; then
	k -n "$ns" get httproute,backendtlspolicy -o json | jq '.items[] | {kind, status}'
	die "HTTPS does not answer"
fi
ok "HTTPS answers"
[ "${1:-}" != setup ] || exit 0 # a later run needs the route, not its controls again
k -n "$ns" get httproute,backendtlspolicy -o json | jq '.items[] | {kind, status}' | tee "$ev/route-status.json"
until_code "https://$app_host/api/v1/identity" 401 3 || die "the API did not answer 401 without a token"
curl_lab "https://$app_host/bronzeward-client.json" | jq . | tee "$ev/client-config.json"

say "control: plain HTTP serves nothing"
c=$(code "http://$app_host/")
echo "http://$app_host/ -> $c"
[ "$c" != 200 ] || die "plain HTTP serves"
fi

say "control: a wrong authority for the pod"
k -n "$ns" create configmap bronzeward-internal-ca --from-file=ca.crt="$W/pki/wrong-ca.crt" --dry-run=client -o yaml | k apply --server-side --force-conflicts -f -
until_not_200 "https://$app_host/" || die "still 200 with a wrong authority: the pod's certificate is not checked"
k -n "$ns" create configmap bronzeward-internal-ca --from-file=ca.crt="$W/pki/ca.crt" --dry-run=client -o yaml | k apply --server-side --force-conflicts -f -
until_code "https://$app_host/" 200 60 || die "no 200 again with the right authority"

say "control: a namespace the gateway does not admit"
k label namespace "$ns" routes-
until_not_200 "https://$app_host/" || die "still 200 from an unadmitted namespace"
k -n "$ns" get httproute bronzeward -o json | jq '.status.parents[].conditions[] | {type, status, reason}' |
	tee "$ev/route-unadmitted.json"
k label namespace "$ns" routes=public
until_code "https://$app_host/" 200 60 || die "no 200 again once admitted"
ok "part 2"

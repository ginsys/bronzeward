#!/usr/bin/env bash
# The controls of the install: a parameter change rolls out; the active OpenBao pod deleted; the Bronzeward
# pod restarted; the network address list, with and without the OpenBao rule, no Talos egress.
set -euo pipefail
. "$(dirname "$0")/env.sh"
sel=app.kubernetes.io/name=bronzeward
uids() { k -n "$ns" get pods -l $sel -o jsonpath='{.items[*].metadata.uid}'; }
ready() { k -n "$ns" rollout status deployment/bronzeward --timeout="${1:-300s}"; }

if [ "${1:-}" != failover ]; then # "failover" goes on after the rollout control
say "control: a parameter change rolls out"
before=$(uids)
k -n "$ns" patch resourcesetinputprovider bronzeward --type=merge \
	-p '{"spec":{"defaultValues":{"resources":{"server":{"requests":{"memory":"64Mi"}}}}}}'
k -n "$ns" wait --for=jsonpath='{.spec.template.spec.containers[?(@.name=="server")].resources.requests.memory}'=64Mi \
	deployment/bronzeward --timeout=300s
ready
k -n "$ns" wait --for=delete pod -l "$sel,pod-template-hash!=$(k -n "$ns" get rs -l $sel --sort-by=.metadata.creationTimestamp -o jsonpath='{.items[-1:].metadata.labels.pod-template-hash}')" --timeout=180s || true
[ "$before" != "$(uids)" ] || die "the same pod after the change"
ok "a new pod with the new request"
fi

say "control: the active OpenBao pod deleted"
active=$(k -n openbao get pods -l openbao-active=true -o jsonpath='{.items[0].metadata.name}')
before=$(uids)
echo "active: $active"
k -n openbao delete pod "$active" --interactive=false
for _ in $(seq 60); do
	now=$(k -n openbao get pods -l openbao-active=true -o jsonpath='{.items[*].metadata.name}')
	[ -n "$now" ] && [ "$now" != "$active" ] && break
	sleep 2
done
echo "active now: $now"
[ -n "$now" ] && [ "$now" != "$active" ] || die "no other pod became active"
k -n openbao wait --for=condition=Ready "pod/$active" --timeout=300s
ready
[ "$before" = "$(uids)" ] && ok "Bronzeward kept its pod and is Ready" || echo "note: another Bronzeward pod"

say "control: the Bronzeward pod restarted"
k -n "$ns" delete pod -l $sel --interactive=false
ready
k -n "$ns" logs -l $sel -c server --tail=30 | tee "$ev/log-after-restart.txt"
ok "Ready again with the new OpenBao leader"

say "control: the address list, without any Talos rule"
policy() { # <with OpenBao: 1 or 0>
	cat <<EOF
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: bronzeward-egress, namespace: $ns}
spec:
  podSelector: {matchLabels: {app.kubernetes.io/name: bronzeward}}
  policyTypes: [Egress]
  egress:
    - to: [{namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: kube-system}}, podSelector: {matchLabels: {k8s-app: kube-dns}}}]
      ports: [{port: 53, protocol: UDP}, {port: 53, protocol: TCP}]
    - to: [{namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: db}}}]
      ports: [{port: 5432, protocol: TCP}]
    - to: [{ipBlock: {cidr: $idp_ip/32}}]
      ports: [{port: 8443, protocol: TCP}]
EOF
	[ "$1" = 0 ] || cat <<EOF
    - to: [{namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: openbao}}}]
      ports: [{port: 8200, protocol: TCP}]
EOF
}
policy 1 | tee "$ev/network-policy.yaml" | k apply -f -
k -n "$ns" delete pod -l $sel --interactive=false
ready
ok "Ready with PostgreSQL, OpenBao, the identity provider and DNS only"
policy 0 | k apply -f -
k -n "$ns" delete pod -l $sel --interactive=false
if ready 90s; then die "Ready without the OpenBao rule: the policy is not enforced"; fi
k -n "$ns" logs -l $sel -c server --tail=10 | tee "$ev/log-without-openbao-rule.txt"
ok "control: not Ready without the OpenBao rule"
policy 1 | k apply -f -
ready
ok "Ready again with the rule, by itself"

#!/usr/bin/env bash
# The joined trust file of the running pod against the image's own file. The
# server has no shell, so the file is read from the pod's volume on its node.
set -euo pipefail
. "$(dirname "$0")/env.sh"

pod=$(k -n "$ns" get pod -l app.kubernetes.io/name=bronzeward --field-selector status.phase=Running -o json)
[ "$(jq '.items | length' <<<"$pod")" = 1 ] || die "not exactly one running pod"
uid=$(jq -er '.items[0].metadata.uid' <<<"$pod")
node=$(jq -er '.items[0].status.hostIP' <<<"$pod")
podname=$(jq -er '.items[0].metadata.name' <<<"$pod")
d=$W/ca-check
mkdir -p "$d"
t -n "$node" read "/var/lib/kubelet/pods/$uid/volumes/kubernetes.io~empty-dir/certs/ca.pem" >"$d/joined.pem"
k -n "$ns" exec "$podname" -c web -- cat /etc/ssl/certs/ca-certificates.crt >"$d/image.pem"

prints() { # <pem file>: one line per certificate, fingerprint and subject
	python3 -I - "$1" <<'EOF'
import hashlib, re, ssl, subprocess, sys
for pem in re.findall(r"-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----", open(sys.argv[1]).read(), re.S):
    subject = subprocess.run(["openssl", "x509", "-noout", "-subject"], input=pem, capture_output=True, text=True, check=True)
    print(hashlib.sha256(ssl.PEM_cert_to_DER_cert(pem)).hexdigest(), subject.stdout.strip())
EOF
}
prints "$d/joined.pem" | sort >"$d/joined.txt"
prints "$d/image.pem" | sort >"$d/image.txt"
{
	echo "certificates in the image's own file: $(wc -l <"$d/image.txt")"
	echo "certificates in the server's SSL_CERT_FILE: $(wc -l <"$d/joined.txt")"
	echo "of the image's, missing from it: $(comm -23 "$d/image.txt" "$d/joined.txt" | wc -l)"
	echo "added:"
	comm -13 "$d/image.txt" "$d/joined.txt"
} | tee "$ev/ca-bundle.txt"

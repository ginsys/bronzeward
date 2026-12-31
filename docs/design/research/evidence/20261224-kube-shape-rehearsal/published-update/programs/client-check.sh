#!/usr/bin/env bash
# The five steps of "Verify a release" in docs/operator/clients/install.md, for v0.1.0-alpha.3, in a fresh directory.
set -euo pipefail
E=$(cd "$(dirname "$0")" && pwd)
D=$E/client-a3
rm -rf "$D"
mkdir "$D" "$D/home"
cd "$D"
V=0.1.0-alpha.3
F=bronzewardctl_${V}_linux_amd64.tar.gz
echo "# V=$V, $(cosign version 2>&1 | grep GitVersion | tr -s ' ')"
for f in "$F" SHA256SUMS SHA256SUMS.sigstore.json; do
	curl -fsSLO "https://github.com/ginsys/bronzeward/releases/download/v$V/$f"
done
echo "# step 2"
cosign verify-blob --bundle SHA256SUMS.sigstore.json \
	--certificate-identity-regexp '^https://github\.com/ginsys/\.github/\.github/workflows/publish-github\.yml@[0-9a-f]{40}$' \
	--certificate-oidc-issuer-regexp '^https://token\.actions\.githubusercontent\.com$' \
	--certificate-github-workflow-repository ginsys/bronzeward \
	--certificate-github-workflow-ref refs/heads/main SHA256SUMS 2>&1
echo "# the signing identity in the bundle's certificate"
jq -r '.verificationMaterial.certificate.rawBytes' SHA256SUMS.sigstore.json | base64 -d |
	openssl x509 -inform der -noout -ext subjectAltName
echo "# step 3"
line=$(grep -E "^[0-9a-f]{64} [ *]${F//./\\.}$" SHA256SUMS)
printf '%s\n' "$line" | sha256sum --check --strict -
echo "# step 3, control: one byte added to a copy of the archive"
mkdir changed
cp "$F" changed/
printf 'x' >>"changed/$F"
if (cd changed && printf '%s\n' "$line" | sha256sum --check --strict - 2>&1); then
	echo "CONTROL FAILED: the changed archive passed"
	exit 1
fi
echo "# step 4"
if gh attestation verify "$F" --repo ginsys/bronzeward \
	--signer-workflow ginsys/.github/.github/workflows/publish-github.yml >attest.txt 2>&1; then
	echo "exit status 0"
else
	cat attest.txt
	exit 1
fi
echo "# step 5"
tar -xzf "$F" bronzewardctl
status=0
env -i PATH="$PATH" HOME="$D/home" ./bronzewardctl version 2>&1 || status=$?
echo "exit status $status"

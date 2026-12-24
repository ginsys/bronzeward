#!/usr/bin/env bash
# The released command line client, checked as docs/operator/clients/install.md "Verify a release" says.
set -euo pipefail
. "$(dirname "$0")/env.sh"
d=$DL/release
a=bronzewardctl_0.1.0-alpha.1_linux_amd64.tar.gz
mkdir -p "$d" "$DL/ctl"
gh release download "$tag" --repo ginsys/bronzeward --dir "$d" --clobber \
	--pattern "$a" --pattern SHA256SUMS --pattern SHA256SUMS.sigstore.json
cosign verify-blob --bundle "$d/SHA256SUMS.sigstore.json" \
	--certificate-oidc-issuer https://token.actions.githubusercontent.com \
	--certificate-identity-regexp '^https://github\.com/ginsys/\.github/\.github/workflows/publish-github\.yml@' \
	"$d/SHA256SUMS"
(cd "$d" && grep -E "^[0-9a-f]{64} [ *]$a\$" SHA256SUMS | sha256sum --check --strict -)
tar -xzf "$d/$a" -C "$DL/ctl" bronzewardctl
file "$DL/ctl/bronzewardctl"

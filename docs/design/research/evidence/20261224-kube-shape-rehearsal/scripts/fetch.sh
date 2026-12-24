#!/usr/bin/env bash
# Downloads the lab's pinned files into $DL. Nothing downloaded is run here.
set -euo pipefail
. "$(dirname "$0")/env.sh"
mkdir -p "$DL"
fetch() { # <url> <sha256 or -> <file>
	curl -sSfL --retry 3 --max-time 600 -o "$DL/$3" "$1"
	[ "$2" = - ] || { echo "$2  $DL/$3" | sha256sum --check --quiet || die "$3 is not the pinned file"; }
	ok "$3 $(sha256sum "$DL/$3" | cut -d' ' -f1)"
}
fetch "$(pin fixtures/versions.env TALOSCTL_URL)" "$(pin fixtures/versions.env TALOSCTL_SHA256)" talosctl
chmod +x "$DL/talosctl"
for n in CNPG FLUX_OPERATOR FLUX; do
	fetch "$(pin deploy/kubernetes-versions.env ${n}_CRDS_URL)" "$(pin deploy/kubernetes-versions.env ${n}_CRDS_SHA256)" "$n.yaml"
done
fetch https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.6.3/standard-install.yaml - GATEWAY.yaml
fetch https://raw.githubusercontent.com/rancher/local-path-provisioner/v0.0.39/deploy/local-path-storage.yaml \
	6e588dc255fea9799e13e5d34336fbd84fe1d9a9700acf61c6dd6138cc754103 local-path.yaml
fetch https://github.com/cert-manager/cert-manager/releases/download/v1.22.0/cert-manager.yaml - cert-manager.yaml
fetch https://github.com/cloudnative-pg/plugin-barman-cloud/releases/download/v0.16.0/manifest.yaml - barman-plugin.yaml
helm pull cilium --repo https://helm.cilium.io --version 1.20.5 --destination "$DL"
(cd "$DL" && sha256sum cilium-1.20.5.tgz)

#!/usr/bin/env bash
# The released bronzewardctl, for one person, in a container on the cluster's network with the lab's
# names: ctl.sh <person> <arguments>...
set -euo pipefail
. "$(dirname "$0")/env.sh"
person=$1
shift
c=$W/ctl
mkdir -p "$c/$person"
chmod 700 "$c/$person"
cp "$W/pki/ca.crt" "$c/ca.crt"
exec timeout 400 docker run --rm -i --name "$name-ctl-$person" --network "$name" --user "$(id -u):$(id -g)" \
	--add-host "$app_host:$app_ip" --add-host "$idp_host:$idp_ip" \
	-v "$c:/ctl" -v "$DL/ctl:/bin-ctl:ro" -e HOME="/ctl/$person" -e XDG_CONFIG_HOME="/ctl/$person/config" \
	--entrypoint /bin-ctl/bronzewardctl "$(pin fixtures/versions.env POSTGRES_IMAGE)" "$@"

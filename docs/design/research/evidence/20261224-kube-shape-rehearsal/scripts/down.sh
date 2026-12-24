#!/usr/bin/env bash
# Removes this lab's cluster, containers, network, pulled images and secret files.
. "$(dirname "$0")/env.sh"
say "tear down"
[ ! -d "$W/talos-state" ] || t cluster destroy --name "$name" --state "$W/talos-state" --force
docker ps -aq --filter "name=^$name-" | xargs -r docker rm -f -v >/dev/null
docker network rm "$name" >/dev/null 2>&1
left=$(docker ps -aq --filter "name=^$name-")
[ -z "$left$(docker network ls -q --filter "name=^$name\$")" ] || die "containers or the network of $name are left"
echo "left: no container, no network"
[ ! -f "$W/images.pulled" ] || xargs -r docker rmi <"$W/images.pulled" >/dev/null 2>&1
rm -rf "${W:?}"/{talos-state,kubeconfig,talosconfig,pki,idp,secrets,ctl,chrome-home,clone,idp.env}
df -m /home | tail -1

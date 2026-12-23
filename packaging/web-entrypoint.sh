#!/bin/sh
# The web container's process (ginsys/bronzeward#1609): Caddy with the pod's configuration. Caddy
# does not notice a renewed certificate file by itself (docs/spec/kubernetes-deployment.md §3), so
# it is told to load its configuration again every BW_RELOAD_SECONDS, an hour unless set.
set -eu
config=/etc/caddy/Caddyfile
interval=${BW_RELOAD_SECONDS:-3600}
case $interval in
'' | *[!0-9]* | 0*)
	echo "web: BW_RELOAD_SECONDS must be a whole number of seconds above 0" >&2
	exit 1
	;;
esac
(while sleep "$interval"; do
	caddy reload --force --config "$config" --adapter caddyfile || echo "web: the reload failed" >&2
done) &
exec caddy run --config "$config" --adapter caddyfile

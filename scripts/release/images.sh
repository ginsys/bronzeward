#!/usr/bin/env bash
# Build the two container images of one build's release archives (ginsys/bronzeward#1609):
# bronzeward (the server) and bronzeward-web (Caddy and the console), linux/amd64 and linux/arm64.
#
# Usage: images.sh <directory of the archives> <output directory>
#
# BW_VERSION names the archives, as for mise run package. It writes images.txt, the two image
# references by digest, and server.oci.tar and web.oci.tar. With IMAGES_LOAD=1 it also writes
# server.tar and web.tar, the linux/amd64 images for docker load. With IMAGES_PUSH=1, which only the
# release workflow sets, it pushes to ghcr.io/ginsys under the tag BW_VERSION instead of writing
# the OCI archives. Needs Docker, go and python3.
set -euo pipefail
: "${BW_VERSION:?set BW_VERSION, e.g. v0.0.0-dev}"
[ $# -eq 2 ] || { echo "usage: images.sh <archive dir> <output dir>" >&2; exit 2; }
# The files' modes must not depend on the builder's umask: they are part of the image's digest.
umask 022
archives=$(cd "$1" && pwd)
mkdir -p "$2"
out=$(cd "$2" && pwd)
cd "$(git rev-parse --show-toplevel)"
v=${BW_VERSION#v}
pin() { sed -n "s/^$1=//p" packaging/versions.env; }
caddy=$(pin CADDY_IMAGE)
server_base=$(pin SERVER_BASE_IMAGE)
buildkit=$(pin BUILDKIT_IMAGE)
[ -n "$caddy" ] && [ -n "$server_base" ] && [ -n "$buildkit" ] || { echo "images: a pin is missing from packaging/versions.env" >&2; exit 1; }
revision=$(git rev-parse HEAD)
SOURCE_DATE_EPOCH=$(git log -1 --format=%ct)
export SOURCE_DATE_EPOCH

context=$(mktemp -d)
builder=bw-images-$$
cleanup() {
	docker buildx rm "$builder" >/dev/null 2>&1 || true
	rm -rf "$context"
}
trap cleanup EXIT

# The context: the files of the published archives, not of the checkout.
for arch in amd64 arm64; do
	mkdir -p "$context/server/$arch"
	tar -xzf "$archives/bronzeward_${v}_linux_$arch.tar.gz" -C "$context/server/$arch"
done
mkdir -p "$context/unpacked"
tar -xzf "$archives/bronzeward-web_$v.tar.gz" -C "$context/unpacked"
web=$context/unpacked/bronzeward-web_$v
mkdir -p "$context/web"
cp -R "$web/dist" "$web/LICENSE" "$context/web/"
# Present when the console carries the previous release's files (previous-assets.sh).
if [ -f "$web/THIRD_PARTY_NOTICES.previous.txt" ]; then
	cp "$web/THIRD_PARTY_NOTICES.previous.txt" "$context/web/"
fi
python3 scripts/release/render-caddy.py --pod "$web/headers.json" >"$context/web/Caddyfile"
cp packaging/web-entrypoint.sh "$context/web/"
docker buildx create --name "$builder" --driver docker-container --driver-opt "image=$buildkit" >/dev/null

build() { # <target> <docker buildx build options>...
	local target=$1
	shift
	docker buildx build --builder "$builder" --file packaging/Dockerfile --target "$target" \
		--build-arg "CADDY_IMAGE=$caddy" --build-arg "SERVER_BASE_IMAGE=$server_base" \
		--build-arg "SOURCE_DATE_EPOCH=$SOURCE_DATE_EPOCH" --provenance=false --sbom=false \
		--label "org.opencontainers.image.source=https://github.com/ginsys/bronzeward" \
		--label "org.opencontainers.image.revision=$revision" \
		--label "org.opencontainers.image.version=$BW_VERSION" \
		--label "org.opencontainers.image.licenses=Apache-2.0" \
		"$@" "$context"
}

# The web image also redistributes Caddy, so its notices add the modules of both platforms' binaries.
build caddy-binary --platform linux/amd64,linux/arm64 --output "type=local,dest=$context/caddy"
{
	cat "$web/THIRD_PARTY_NOTICES.txt"
	bash scripts/release/notices.sh --binary "$context/caddy/linux_amd64/caddy" "$context/caddy/linux_arm64/caddy"
} >"$context/web/THIRD_PARTY_NOTICES.txt"
rm -rf "$context/caddy"

: >"$out/images.txt"
for target in server web; do
	name=ghcr.io/ginsys/bronzeward
	[ "$target" = server ] || name=$name-web
	if [ "${IMAGES_PUSH:-}" = 1 ]; then
		output=type=image,name=$name:$BW_VERSION,push=true,oci-mediatypes=true,rewrite-timestamp=true
	else
		output=type=oci,dest=$out/$target.oci.tar,oci-mediatypes=true,rewrite-timestamp=true
	fi
	build "$target" --platform linux/amd64,linux/arm64 --output "$output" --metadata-file "$context/$target.json"
	digest=$(python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1]))["containerimage.digest"])' "$context/$target.json")
	printf '%s=%s@%s\n' "$target" "$name" "$digest" >>"$out/images.txt"
	if [ "${IMAGES_LOAD:-}" = 1 ]; then
		build "$target" --platform linux/amd64 --output "type=docker,dest=$out/$target.tar,name=bw-images-test/$target:$v,rewrite-timestamp=true"
	fi
done
cat "$out/images.txt"

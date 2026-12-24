#!/usr/bin/env bash
# Build, publish and sign the deployment artifact of a release (ginsys/bronzeward#1611):
# deploy/kubernetes with the filled ResourceSet, as a Flux OCI artifact.
#
# Usage: artifact.sh                       BW_VERSION, SERVER_IMAGE, WEB_IMAGE (by digest)
#        artifact.sh lookup <host/repo:tag>  what the tag holds: a digest, or "absent"
#
# Only ARTIFACT_PUBLISH=1, which only the release workflow sets, pushes to ghcr.io and signs
# keyless. Anything else is a rehearsal: it publishes, republishes and verifies against a registry
# it starts on loopback, with a key pair it throws away and no public log. Needs Docker, curl,
# cosign, flux and python3. lookup needs GITHUB_ACTOR and GH_TOKEN, and reads only.
set -euo pipefail
shopt -s inherit_errexit
# The files' modes are part of the artifact's digest.
umask 022
cd "$(git rev-parse --show-toplevel)"

published=ghcr.io/ginsys/bronzeward/deploy
page=docs/operator/deployment/kubernetes.md
local_registry=
container=
tmp=$(mktemp -d)
cleanup() {
	[ -z "$container" ] || docker rm -f -v "$container" >/dev/null 2>&1 || true
	rm -rf "$tmp"
}
trap cleanup EXIT

die() {
	echo "artifact: $*" >&2
	exit 1
}

# error_code <file>: the registry's error codes in a response body, all of them, so that a second
# one is never dropped.
error_code() {
	python3 -I -c 'import json, sys
try:
    print(",".join(e["code"] for e in json.load(open(sys.argv[1]))["errors"]))
except Exception:
    print("no error code")' "$1"
}

# tag_state <host/repo:tag>: the digest the tag holds, or "absent". Every other answer refuses.
tag_state() {
	local host=${1%%/*} rest=${1#*/} repo tag scheme=https status code digest
	repo=${rest%:*}
	tag=${rest##*:}
	: >"$tmp/auth"
	if [ "$host" = "$local_registry" ]; then
		scheme=http
	else
		# The workflow token goes to ghcr.io and nowhere else.
		[ "$host" = ghcr.io ] || die "no credential for $host"
		: "${GITHUB_ACTOR:?}" "${GH_TOKEN:?}"
		status=$(printf 'user = "%s:%s"\n' "$GITHUB_ACTOR" "$GH_TOKEN" |
			curl -sS --config - -o "$tmp/body" -w '%{http_code}' \
				"https://$host/token?service=$host&scope=repository:$repo:pull") || die "no answer from $host"
		if [ "$status" != 200 ]; then
			code=$(error_code "$tmp/body")
			die "$host answered $status ($code) to the token request for $repo"
		fi
		python3 -I -c 'import json, sys
print("Authorization: Bearer " + json.load(open(sys.argv[1]))["token"])' "$tmp/body" >"$tmp/auth"
	fi
	status=$(curl -sS -H @"$tmp/auth" -D "$tmp/headers" -o "$tmp/body" -w '%{http_code}' \
		-H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.docker.distribution.manifest.list.v2+json' \
		"$scheme://$host/v2/$repo/manifests/$tag") || die "no answer from $host"
	case $status in
	200)
		digest=$(tr -d '\r' <"$tmp/headers" | sed -n 's/^docker-content-digest: *//Ip')
		[[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || die "$1 answered without a digest"
		echo "$digest"
		;;
	404)
		code=$(error_code "$tmp/body")
		case $code in
		MANIFEST_UNKNOWN | NAME_UNKNOWN) echo absent ;;
		*) die "$host answered 404 ($code) for $1" ;;
		esac
		;;
	*)
		code=$(error_code "$tmp/body")
		die "$host answered $status ($code) for $1"
		;;
	esac
}

# push <directory> <host/repo:tag>: prints the pushed digest. The same content gives the same one.
push() {
	local insecure=()
	[ "${2%%/*}" != "$local_registry" ] || insecure=(--insecure-registry)
	flux push artifact "oci://$2" --path="$1" --reproducible "${insecure[@]}" \
		--source=https://github.com/ginsys/bronzeward --revision="$BW_VERSION@sha1:$revision" \
		--annotations=org.opencontainers.image.licenses=Apache-2.0 --output json |
		python3 -I -c 'import json, sys; print(json.load(sys.stdin)["digest"])'
}

# publish <directory> <host/repo>: put the content under the release's tag, unless the tag holds it
# already, and leave its digest in $digest. A tag that holds anything else is never moved.
publish() {
	local want state got
	# The digest is learnt on the loopback registry, so the target is asked before it is written.
	want=$(push "$1" "$local_registry/digest/deploy:$BW_VERSION")
	state=$(tag_state "$2:$BW_VERSION")
	case $state in
	absent)
		got=$(push "$1" "$2:$BW_VERSION")
		[ "$got" = "$want" ] || die "pushed $got, expected $want"
		echo "pushed $2:$BW_VERSION $want"
		;;
	"$want") echo "$2:$BW_VERSION already holds $want, not pushed" ;;
	*) die "$2:$BW_VERSION holds $state and this build is $want: a release's tag is never moved" ;;
	esac
	digest=$want
}

start_registry() {
	local image attempt
	image=$(sed -n 's/^REGISTRY_IMAGE=//p' packaging/versions.env)
	[ -n "$image" ] || die "REGISTRY_IMAGE is missing from packaging/versions.env"
	# Before anything is pushed or signed, so that a failed pull is safe to run again.
	for attempt in 1 2 3; do
		docker pull --quiet "$image" >/dev/null && break
		[ "$attempt" != 3 ] || die "could not pull $image; nothing was pushed or signed"
		sleep $((attempt * 10))
	done
	# The id is kept only once the run succeeded: cleanup never removes a container of that name
	# that something else owns.
	container=$(docker run -d --name "${ARTIFACT_CONTAINER:-bw-artifact-$$}" -p 127.0.0.1::5000 "$image")
	local_registry=127.0.0.1:$(docker port "$container" 5000/tcp | sed -n '1s/.*://p')
	for attempt in $(seq 50); do
		curl -fsS "http://$local_registry/v2/" >/dev/null 2>&1 && return
		sleep 0.2
	done
	die "the registry on $local_registry did not answer"
}

if [ "${1:-}" = lookup ]; then
	[ $# -eq 2 ] || die "usage: artifact.sh lookup <host/repo:tag>"
	tag_state "$2"
	exit
fi
[ $# -eq 0 ] || die "usage: artifact.sh [lookup <host/repo:tag>]"
: "${BW_VERSION:?set BW_VERSION, e.g. v0.0.0-dev}" "${SERVER_IMAGE:?}" "${WEB_IMAGE:?}"
revision=$(git rev-parse HEAD)

stage=$tmp/stage
mkdir "$stage"
cp -R deploy/kubernetes/. "$stage/"
python3 -I scripts/release/fill-resourceset.py --tag "$BW_VERSION" --server-image "$SERVER_IMAGE" \
	--web-image "$WEB_IMAGE" --output "$stage/install/resourceset.yaml"
chmod -R u=rwX,go=rX "$stage"

start_registry

if [ "${ARTIFACT_PUBLISH:-}" = 1 ]; then
	# The page is read before anything is pushed: with no patterns to verify with, nothing is.
	identity=$(python3 -I scripts/release/page-identity.py "$page")
	publish "$stage" "$published"
	cosign sign --yes "$published@$digest"
	cosign verify --certificate-oidc-issuer-regexp "${identity%%$'\n'*}" \
		--certificate-identity-regexp "${identity#*$'\n'}" "$published@$digest" >/dev/null
	echo "signed, and the identity of $page verifies it: $published@$digest"
	exit
fi

# The rehearsal.
# must_fail <what> <command>...: the command fails; its output is left in $tmp/log. errexit stays on
# inside it, which it would not under `if` or `||`.
must_fail() {
	local what=$1 status
	shift
	set +e
	(
		set -e
		"$@"
	) >"$tmp/log" 2>&1
	status=$?
	set -e
	[ "$status" != 0 ] || die "$what succeeded"
}

target=$local_registry/rehearsal/deploy
publish "$stage" "$target"
publish "$stage" "$target" >"$tmp/log"
grep -q 'not pushed' "$tmp/log" || die "a second run pushed again: $(cat "$tmp/log")"
echo "rehearsed: a second run pushes nothing"

other=$local_registry/rehearsal/other
cp -R "$stage" "$tmp/changed"
echo "# another build" >>"$tmp/changed/install/kustomization.yaml"
held=$(push "$tmp/changed" "$other:$BW_VERSION")
must_fail "publishing over a tag that holds other content" publish "$stage" "$other"
grep -q 'is never moved' "$tmp/log" || die "refused for another reason: $(cat "$tmp/log")"
after=$(tag_state "$other:$BW_VERSION")
[ "$after" = "$held" ] || die "the refused run moved the tag from $held to $after"
echo "rehearsed: a tag that holds other content is refused and left as it was"

(cd "$tmp" && COSIGN_PASSWORD='' cosign generate-key-pair >/dev/null 2>&1) || die "no key pair"
mkdir "$tmp/second"
(cd "$tmp/second" && COSIGN_PASSWORD='' cosign generate-key-pair >/dev/null 2>&1) || die "no key pair"
COSIGN_PASSWORD='' cosign sign --yes --key "$tmp/cosign.key" --tlog-upload=false \
	--use-signing-config=false --allow-http-registry "$target@$digest"
verify() {
	cosign verify --key "$1" --insecure-ignore-tlog=true --allow-http-registry "$2" >/dev/null
}
verify "$tmp/cosign.pub" "$target@$digest"
must_fail "verifying with another key" verify "$tmp/second/cosign.pub" "$target@$digest"
must_fail "verifying an unsigned artifact" verify "$tmp/cosign.pub" "$other@$held"
echo "rehearsed: the signature verifies with its key only, and an unsigned artifact does not"
echo "rehearsal passed: $BW_VERSION $digest; nothing was published"

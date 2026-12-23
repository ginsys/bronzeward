#!/usr/bin/env bash
# Usage: previous-assets.sh <web package directory> [<release tag>...], highest tag first.
# Writes web-assets.txt, the list of this build's own dist/assets files, and copies the files that
# the previous release lists as its own from its published web archive, so a page of that release
# that is already open can load them from this one (client contracts §7 item 6.3). Their code is
# under that release's notices, which then ship as THIRD_PARTY_NOTICES.previous.txt. What the
# previous release carried for the one before is not listed, so neither accumulates.
#
# The previous release is the first tag given that has a published release. A tag without one is
# passed over with a warning: nobody installed it from its archives, and every build would
# otherwise fail between the tag and its publication. Any other answer than "no such release" fails.
set -euo pipefail
pkg=${1:?usage: previous-assets.sh <web package directory> [<release tag>...]}
shift
releases=${BW_RELEASES_URL:-https://github.com/ginsys/bronzeward/releases/download}
api=${BW_RELEASES_API:-https://api.github.com/repos/ginsys/bronzeward/releases}
die() {
	echo "::error::$*" >&2
	exit 1
}

(cd "$pkg/dist" && find assets -type f | LC_ALL=C sort) >"$pkg/web-assets.txt"
[ $# -gt 0 ] || exit 0

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fetch() { # <url> <file>: sets code to the HTTP status, 000 without a whole answer
	code=$(curl -sSL --retry 3 -o "$2" -w '%{http_code}' "$1") || code=000
}

prev=
for tag; do
	fetch "$releases/$tag/SHA256SUMS" "$work/SHA256SUMS"
	if [ "$code" = 200 ]; then
		prev=$tag
		break
	fi
	[ "$code" = 404 ] || die "cannot read $tag's SHA256SUMS: HTTP $code"
	# The download answers 404 for a missing release and for a missing file alike.
	fetch "$api/tags/$tag" "$work/release.json"
	case $code in
	404) echo "::warning::$tag has no published release, so its files are not carried" >&2 ;;
	200) die "$tag is released without SHA256SUMS" ;;
	*) die "cannot ask the forge whether $tag is released: HTTP $code" ;;
	esac
done
[ -n "$prev" ] || exit 0

name=bronzeward-web_${prev#v}
fetch "$releases/$prev/$name.tar.gz" "$work/$name.tar.gz"
[ "$code" = 200 ] || die "cannot download $prev's web archive, $name.tar.gz: HTTP $code"
grep -E "^[0-9a-f]{64} [ *]${name//./\\.}\.tar\.gz\$" "$work/SHA256SUMS" >"$work/sum" ||
	die "$prev's SHA256SUMS does not name $name.tar.gz"
(cd "$work" && sha256sum --check --strict --status sum) || die "$prev's web archive does not match its SHA256SUMS"
tar -xzf "$work/$name.tar.gz" -C "$work"
# A link anywhere in the archive could lead a copy outside it, and a release holds none.
links=$(find "$work/$name" -type l)
[ -z "$links" ] || die "$prev's web archive holds a symbolic link"

list=$work/$name/web-assets.txt
[ -f "$list" ] || die "$prev's web archive holds no web-assets.txt"
[ -s "$list" ] || die "$prev's web-assets.txt lists no files"
carried=
while IFS= read -r file || [ -n "$file" ]; do
	[[ $file =~ ^assets/[A-Za-z0-9_][A-Za-z0-9._-]*$ ]] || die "$prev lists '$file', which is not a file name under assets/"
	from=$work/$name/dist/$file
	[ -f "$from" ] || die "$prev's web archive lists $file and holds no such file"
	if [ ! -e "$pkg/dist/$file" ]; then
		cp "$from" "$pkg/dist/$file"
		carried=1
	else
		cmp -s "$from" "$pkg/dist/$file" || die "$prev's $file differs from this build's file of that name"
	fi
done <"$list"
if [ -n "$carried" ]; then
	notices=$work/$name/THIRD_PARTY_NOTICES.txt
	[ -f "$notices" ] || die "$prev's web archive holds no THIRD_PARTY_NOTICES.txt"
	cp "$notices" "$pkg/THIRD_PARTY_NOTICES.previous.txt"
fi

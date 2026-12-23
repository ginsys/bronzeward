#!/usr/bin/env bash
# scripts/release/previous-assets.sh over fixture web packages, against a stand-in for the forge:
# the package lists its own assets and holds the previous published release's listed ones, nothing
# else of it, with that release's notices (client contracts §7 item 6.3).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
script=$here/../release/previous-assets.sh
work=$(mktemp -d)
server=
trap '[ -z "$server" ] || kill "$server"; rm -rf "$work"' EXIT
pass=0
fail=0

# The stand-in: /download/<tag>/<file> and /api/tags/<tag> are files under forge/; a file
# <path>.status holds the status to answer with instead, and a missing file is a 404.
mkdir -p "$work/forge"
cat >"$work/forge.py" <<'EOF'
import functools
import http.server
import os
import sys


class Handler(http.server.SimpleHTTPRequestHandler):
    def do_GET(self):
        status = self.translate_path(self.path) + ".status"
        if os.path.exists(status):
            with open(status) as f:
                self.send_error(int(f.read()))
            return
        super().do_GET()

    def log_message(self, *args):
        pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Handler, directory=sys.argv[1]))
with open(sys.argv[2] + ".new", "w") as f:
    f.write(str(server.server_address[1]))
os.replace(sys.argv[2] + ".new", sys.argv[2])
server.serve_forever()
EOF
python3 -I "$work/forge.py" "$work/forge" "$work/port" &
server=$!
for _ in $(seq 100); do
	[ -s "$work/port" ] && break
	sleep 0.1
done
url=http://127.0.0.1:$(cat "$work/port")
export BW_RELEASES_URL=$url/download BW_RELEASES_API=$url/api

ok() { # <name> <command...>
	local name=$1
	shift
	if "$@"; then
		pass=$((pass + 1))
	else
		fail=$((fail + 1))
		echo "FAIL: $name" >&2
	fi
}
package() { # <directory> <asset name>...: a web package whose dist/assets holds them
	local dir=$1 f
	shift
	rm -rf "$dir"
	mkdir -p "$dir/dist/assets"
	for f in "$@"; do
		echo "bytes of $f" >"$dir/dist/assets/$f"
	done
	echo index >"$dir/dist/index.html"
	echo "notices of $*" >"$dir/THIRD_PARTY_NOTICES.txt"
}
publish() { # <tag> <directory>: a release holding its web archive and SHA256SUMS
	local name=bronzeward-web_${1#v} out=$work/forge/download/$1
	mkdir -p "$out" "$work/stage" "$work/forge/api/tags"
	rm -rf "$work/stage/$name"
	cp -R "$2" "$work/stage/$name"
	tar -czf "$out/$name.tar.gz" -C "$work/stage" "$name"
	(cd "$out" && sha256sum "$name.tar.gz" >SHA256SUMS)
	echo '{}' >"$work/forge/api/tags/$1"
}
run() { # <package> [<release tag>...]: its status in rc, its output in $work/out
	rc=0
	"$script" "$@" >"$work/out" 2>&1 || rc=$?
}
assets() { (cd "$1/dist/assets" && echo *); }
refused() { # <name> <tag> <said>
	package "$work/new" new.js
	run "$work/new" "$2" v0.1.0
	ok "$1: refused" [ "$rc" -ne 0 ]
	ok "$1: says why" grep -qF -- "$3" "$work/out"
}

# No release tag: only the list of its own assets.
package "$work/first" b.js a.css
run "$work/first"
ok "first release: passes" [ "$rc" -eq 0 ]
ok "first release: lists its own assets" [ "$(cat "$work/first/web-assets.txt")" = $'assets/a.css\nassets/b.js' ]
ok "first release: adds nothing" [ "$(assets "$work/first")" = "a.css b.js" ]
ok "first release: no previous notices" [ ! -e "$work/first/THIRD_PARTY_NOTICES.previous.txt" ]

# The previous release's own assets come along, with its notices; what it carried for the one
# before does not.
package "$work/old" index-old.js same.css carried.js
printf 'assets/index-old.js\nassets/same.css\n' >"$work/old/web-assets.txt"
echo older >"$work/old/THIRD_PARTY_NOTICES.previous.txt"
publish v0.1.0 "$work/old"
package "$work/new" index-new.js same.css
run "$work/new" v0.1.0
ok "next release: passes" [ "$rc" -eq 0 ]
ok "next release: holds the previous list and only it" [ "$(assets "$work/new")" = "index-new.js index-old.js same.css" ]
ok "next release: lists only its own" [ "$(cat "$work/new/web-assets.txt")" = $'assets/index-new.js\nassets/same.css' ]
ok "next release: the published bytes" cmp -s "$work/old/dist/assets/index-old.js" "$work/new/dist/assets/index-old.js"
ok "next release: the previous notices" cmp -s "$work/old/THIRD_PARTY_NOTICES.txt" "$work/new/THIRD_PARTY_NOTICES.previous.txt"

# Nothing carried, so no second notices file.
package "$work/new" index-old.js same.css
run "$work/new" v0.1.0
ok "same files: passes" [ "$rc" -eq 0 ]
ok "same files: no previous notices" [ ! -e "$work/new/THIRD_PARTY_NOTICES.previous.txt" ]

# A tag with no published release is passed over: nobody installed it from an archive.
package "$work/new" index-new.js
run "$work/new" v0.2.0 v0.1.0
ok "unpublished highest: passes" [ "$rc" -eq 0 ]
ok "unpublished highest: names it" grep -qF -- "::warning::v0.2.0 has no published release" "$work/out"
ok "unpublished highest: carries the one below" [ "$(assets "$work/new")" = "index-new.js index-old.js same.css" ]
package "$work/new" index-new.js
run "$work/new" v0.2.0
ok "only an unpublished tag: passes" [ "$rc" -eq 0 ]
ok "only an unpublished tag: carries nothing" [ "$(assets "$work/new")" = "index-new.js" ]

# Everything else fails, and the release below is not taken instead.
mkdir -p "$work/forge/download/v0.3.0"
echo 500 >"$work/forge/download/v0.3.0/SHA256SUMS.status"
refused "a server error on the download" v0.3.0 "cannot read v0.3.0's SHA256SUMS: HTTP 500"
echo 403 >"$work/forge/api/tags/v0.4.0.status"
refused "a forge that does not answer" v0.4.0 "cannot ask the forge whether v0.4.0 is released: HTTP 403"

echo '{}' >"$work/forge/api/tags/v0.5.0"
refused "a release without SHA256SUMS" v0.5.0 "v0.5.0 is released without SHA256SUMS"

package "$work/bare" x.js
publish v0.6.0 "$work/bare"
rm "$work/forge/download/v0.6.0/bronzeward-web_0.6.0.tar.gz"
refused "a release without the web archive" v0.6.0 "cannot download v0.6.0's web archive"

publish v0.7.0 "$work/bare"
echo tampered >>"$work/forge/download/v0.7.0/bronzeward-web_0.7.0.tar.gz"
refused "a checksum mismatch" v0.7.0 "does not match its SHA256SUMS"

publish v0.8.0 "$work/bare"
refused "an archive with no list" v0.8.0 "holds no web-assets.txt"

printf 'assets/x.js\nassets/../../escape\n' >"$work/bare/web-assets.txt"
publish v0.9.0 "$work/bare"
refused "a listed path outside assets/" v0.9.0 "is not a file name under assets/"

printf 'assets/gone.js\n' >"$work/bare/web-assets.txt"
publish v0.10.0 "$work/bare"
refused "a listed file the archive lacks" v0.10.0 "lists assets/gone.js and holds no such file"

ln -s /etc/hostname "$work/bare/dist/assets/link.js"
printf 'assets/link.js\n' >"$work/bare/web-assets.txt"
publish v0.11.0 "$work/bare"
refused "a listed symbolic link" v0.11.0 "holds a symbolic link"

# Nor beside the package's own directory.
package "$work/bare" x.js
printf 'assets/x.js\n' >"$work/bare/web-assets.txt"
publish v0.16.0 "$work/bare"
ln -s /etc/hostname "$work/stage/beside"
tar -czf "$work/forge/download/v0.16.0/bronzeward-web_0.16.0.tar.gz" -C "$work/stage" bronzeward-web_0.16.0 beside
(cd "$work/forge/download/v0.16.0" && sha256sum bronzeward-web_0.16.0.tar.gz >SHA256SUMS)
refused "a link beside the package" v0.16.0 "holds a symbolic link"

# A link above the listed file leads outside the archive just as well.
package "$work/linked" y.js
rm -r "$work/linked/dist/assets"
mkdir -p "$work/outside"
echo secret >"$work/outside/y.js"
ln -s "$work/outside" "$work/linked/dist/assets"
printf 'assets/y.js\n' >"$work/linked/web-assets.txt"
publish v0.12.0 "$work/linked"
refused "a linked assets directory" v0.12.0 "holds a symbolic link"

package "$work/bare" x.js
: >"$work/bare/web-assets.txt"
publish v0.13.0 "$work/bare"
refused "an empty list" v0.13.0 "lists no files"

printf 'assets/x.js' >"$work/bare/web-assets.txt"
publish v0.14.0 "$work/bare"
package "$work/new" new.js
run "$work/new" v0.14.0
ok "a list without a last newline: passes" [ "$rc" -eq 0 ]
ok "a list without a last newline: carries its last file" [ "$(assets "$work/new")" = "new.js x.js" ]

# One name, two contents: the previous page would get this build's file.
printf 'assets/x.js\n' >"$work/bare/web-assets.txt"
publish v0.15.0 "$work/bare"
package "$work/new" x.js
echo other >"$work/new/dist/assets/x.js"
run "$work/new" v0.15.0
ok "a shared name with other bytes: refused" [ "$rc" -ne 0 ]
ok "a shared name with other bytes: says why" grep -qF -- "assets/x.js differs from this build's" "$work/out"

echo "previous-assets-test: $pass passed, $fail failed"
[ "$fail" -eq 0 ]

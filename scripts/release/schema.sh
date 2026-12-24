#!/usr/bin/env bash
# The stop before a release that keeps an update without a stop possible (ginsys/bronzeward#1598):
# the release adds at least one migration and names the previous release's schema version in
# internal/migrate/previous (persistence-api.md §11 rule 7), and neither client needs a newer API
# revision than the previous release serves (client-contracts.md §7 item 6.1). Every failure is
# named. With DRY_RUN=1 a refusal is a warning, since right after a release the tree has no new
# migration yet; an edited released migration, and a check that cannot read what it checks, fail in
# both. Run from the repository root, in a checkout with its whole history and tags.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)

failed=0
refuse() {
	if [ "${DRY_RUN:-0}" = 1 ]; then
		echo "::warning::schema check: a real release would be refused here: $*" >&2
	else
		echo "::error::$*" >&2
		failed=1
	fi
}
die() {
	echo "::error::$*" >&2
	exit 1
}
# revision <ref, or empty for the tree> <file> <pattern>: the number of the one line that matches.
revision() {
	local text number
	if [ -n "$1" ]; then
		text=$(git show "$1:$2") || die "$1 has no $2"
	else
		text=$(cat "$2") || die "no $2"
	fi
	number=$(sed -nE "s/$3/\1/p" <<<"$text")
	[[ $number =~ ^[0-9]+$ ]] || die "$2 ${1:+at $1 }holds no single line that names its revision"
	echo "$number"
}

tag=$("$here/previous-tag.sh")
# A released migration is in operators' databases by its checksum (§11 rule 6), so a changed one
# stops a dry run too. Before the count, so that the removal of every one still names the file.
if [ -n "$tag" ]; then
	# -z: the names as they are, where a listing by lines quotes some of them.
	files=$(git ls-tree -r -z --name-only "$tag" -- internal/migrate/migrations/ | tr '\0' '\n')
	while IFS= read -r file; do
		[[ $file == *.sql ]] || continue
		git show "$tag:$file" | cmp -s - "$file" ||
			die "$file differs from $tag: a released migration is never edited, renamed or removed (persistence-api.md §11 rule 6)"
	done <<<"$files"
fi
migrations=(internal/migrate/migrations/*.sql)
[ -e "${migrations[0]}" ] || die "no migration in internal/migrate/migrations"
n=${#migrations[@]}
text=$(cat internal/migrate/previous) || die "no internal/migrate/previous"
[[ $text =~ ^[[:space:]]*([0-9]+)[[:space:]]*$ ]] || die "internal/migrate/previous does not hold a schema version"
p=${BASH_REMATCH[1]}

if [ -z "$tag" ]; then
	[ "$p" -eq "$n" ] || refuse "internal/migrate/previous holds $p and the schema version is $n: no release precedes this one, so the two are equal"
	exit "$failed"
fi

previous_n=$(grep -c '\.sql$' <<<"$files") || die "$tag has no migration in internal/migrate/migrations"
[ "$n" -gt "$previous_n" ] || refuse "no migration was added since $tag (schema version $previous_n): each release adds at least one, an empty one if the schema does not change"
[ "$p" -eq "$previous_n" ] || refuse "internal/migrate/previous holds $p, and $tag's schema version is $previous_n"

served=$(revision "$tag" internal/api/server.go '^const apiRevision = ([0-9]+)$')
cli=$(revision "" internal/client/client.go '^const MinRevision = ([0-9]+)$')
web=$(revision "" web/src/shell.tsx '^export const MIN_API_REVISION = ([0-9]+);$')
[ "$cli" -le "$served" ] || refuse "bronzewardctl needs API revision $cli, and $tag serves $served"
[ "$web" -le "$served" ] || refuse "the console needs API revision $web, and $tag serves $served"
exit "$failed"

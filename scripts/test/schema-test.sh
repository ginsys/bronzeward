#!/usr/bin/env bash
# Fixture tests for scripts/release/schema.sh, previous-tag.sh and scripts/ci/next-release.sh, last
# (ginsys/bronzeward#1598): a release
# adds a migration, names the previous release's schema version and keeps its clients within the
# previous release's API revision (persistence-api.md §11 rule 7, client-contracts.md §7 item 6.1).
# The fixtures hold copies of the real files that carry the revisions, so a renamed constant fails here.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
schema="$here/../release/schema.sh"
previous="$here/../release/previous-tag.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.invalid GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.invalid
pass=0
fail=0

commit() { # <dir>: commit everything in it
  git -C "$1" add -A
  git -C "$1" commit -q --allow-empty -m change
}
repo() { # <dir>: a repository whose schema is one migration, p = n = 1, with no tag
  local d=$work/$1
  mkdir -p "$d/internal/migrate/migrations" "$d/internal/api" "$d/internal/client" "$d/web/src"
  git init -q -b main "$d"
  echo 'SELECT 1;' >"$d/internal/migrate/migrations/0001_schema.sql"
  echo 1 >"$d/internal/migrate/previous"
  cp "$root/internal/api/server.go" "$d/internal/api/"
  cp "$root/internal/client/client.go" "$d/internal/client/"
  cp "$root/web/src/shell.tsx" "$d/web/src/"
  commit "$d"
}
migration() { # <dir> <NNNN> <previous>: one more migration, and p
  echo 'SELECT 1;' >"$work/$1/internal/migrate/migrations/$2_next.sql"
  echo "$3" >"$work/$1/internal/migrate/previous"
  commit "$work/$1"
}
released() { # <dir> <tag>: a tagged release with one commit after it
  git -C "$work/$1" tag "$2"
  commit "$work/$1"
}
revision() { # <dir> <file> <name> <value>: rewrite one revision constant
  sed -i -E "s/^((export )?const $3 = )[0-9]+/\1$4/" "$work/$1/$2"
  commit "$work/$1"
}
served=$(sed -nE 's/^const apiRevision = ([0-9]+)$/\1/p' "$root/internal/api/server.go")

# expect RC NAME DIR [DRY_RUN]; the output is left in $work/err
expect() {
  local want=$1 name=$2 rc=0
  (cd "$work/$3" && DRY_RUN=${4:-0} "$schema") >"$work/err" 2>&1 || rc=$?
  if [ "$rc" -eq "$want" ]; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    echo "FAIL: $name: expected rc=$want got rc=$rc" >&2
    cat "$work/err" >&2
  fi
}
says() { # <name> <text>: the last run's output holds the text
  if grep -qF -- "$2" "$work/err"; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    echo "FAIL: $1: no '$2' in:" >&2
    cat "$work/err" >&2
  fi
}
tagis() { # <name> <dir> <tag or nothing> [<option>]
  local got
  got=$(cd "$work/$2" && "$previous" ${4:+"$4"} 2>&1) || got="rc=$?: $got"
  if [ "$got" = "$3" ]; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    echo "FAIL: $1: the previous release is '$got', want '$3'" >&2
  fi
}

# No release yet: p is n.
repo first
expect 0 "the first release" first
tagis "no tag" first ""
migration first 0002 1
expect 1 "a first release whose p is not n" first
says "the first release's refusal" "no release precedes this one"
expect 0 "the same, dry run" first 1
says "a dry run names the check and the refusal" "::warning::schema check: a real release would be refused here: internal/migrate/previous holds 1"

# previous holds one number, as migrate reads it.
repo spaced
printf ' 1 \n\n' >"$work/spaced/internal/migrate/previous"
expect 0 "p with space around it" spaced
printf '1 1\n' >"$work/spaced/internal/migrate/previous"
expect 1 "p that is two numbers, dry run" spaced 1
says "the refusal names the file" "internal/migrate/previous does not hold a schema version"

# A release on HEAD itself is not the previous one.
repo onhead
git -C "$work/onhead" tag v0.1.0-alpha.1
tagis "a tag on HEAD" onhead ""
expect 0 "a run on the released commit" onhead

# After a release: n above its n, p its n.
repo next
released next v0.1.0-alpha.1
tagis "one release" next v0.1.0-alpha.1
repo several
tagis "no tag, all of them" several "" --all
released several v0.1.0-alpha.1
released several v0.1.0
git -C "$work/several" tag v0.2.0
tagis "two releases" several v0.1.0
tagis "two releases, all of them, highest first" several $'v0.1.0\nv0.1.0-alpha.1' --all
expect 1 "no new migration" next
says "the refusal names n" "no migration was added since v0.1.0-alpha.1"
expect 0 "no new migration, dry run" next 1
says "the dry run's warning" "a real release would be refused here: no migration was added since v0.1.0-alpha.1"
migration next 0002 1
expect 0 "one new migration and p its n" next
migration next 0003 2
expect 1 "p that is not the previous release's n" next
says "the refusal names p" "internal/migrate/previous holds 2"

# A migration the previous release holds is never edited, renamed or removed, in a dry run too.
frozen() { # <dir>: released with one migration, one migration added after it
  repo "$1"
  released "$1" v0.1.0-alpha.1
  migration "$1" 0002 1
}
frozen added
expect 0 "an added migration beside the released one" added
frozen edited
echo '-- a comment' >>"$work/edited/internal/migrate/migrations/0001_schema.sql"
commit "$work/edited"
expect 1 "an edited released migration" edited
says "the refusal names the edited file" "internal/migrate/migrations/0001_schema.sql differs from v0.1.0-alpha.1"
expect 1 "an edited released migration, dry run" edited 1
frozen removed
rm "$work/removed/internal/migrate/migrations/0001_schema.sql"
commit "$work/removed"
expect 1 "a removed released migration" removed
says "the refusal names the removed file" "internal/migrate/migrations/0001_schema.sql differs from v0.1.0-alpha.1"
frozen renamed
mv "$work/renamed/internal/migrate/migrations/0001_schema.sql" "$work/renamed/internal/migrate/migrations/0001_base.sql"
commit "$work/renamed"
expect 1 "a renamed released migration" renamed
says "the refusal names the old name" "internal/migrate/migrations/0001_schema.sql differs from v0.1.0-alpha.1"
repo only
released only v0.1.0-alpha.1
rm "$work/only/internal/migrate/migrations/0001_schema.sql"
commit "$work/only"
expect 1 "the only released migration removed" only
says "the refusal names the only file" "internal/migrate/migrations/0001_schema.sql differs from v0.1.0-alpha.1"
repo accent # git quotes such a name in a listing unless asked not to
echo 'SELECT 1;' >"$work/accent/internal/migrate/migrations/0002_café.sql"
commit "$work/accent"
released accent v0.1.0-alpha.1
echo '-- a comment' >>"$work/accent/internal/migrate/migrations/0002_café.sql"
commit "$work/accent"
expect 1 "an edited released migration with a non-ASCII name, dry run" accent 1
says "the refusal names the non-ASCII file" "internal/migrate/migrations/0002_café.sql differs from v0.1.0-alpha.1"

# Both clients stay within the revision the previous release serves.
repo cli
released cli v0.1.0-alpha.1
migration cli 0002 1
revision cli internal/api/server.go apiRevision $((served + 1))
revision cli internal/client/client.go MinRevision "$served"
expect 0 "a command line that needs the previous release's revision" cli
revision cli internal/client/client.go MinRevision $((served + 1))
expect 1 "a command line that needs a newer server" cli
says "the refusal names the command line" "bronzewardctl needs API revision $((served + 1))"
revision cli internal/client/client.go MinRevision "$served"
revision cli web/src/shell.tsx MIN_API_REVISION $((served + 1))
expect 1 "a console that needs a newer server" cli
says "the refusal names the console" "the console needs API revision $((served + 1))"
revision cli web/src/shell.tsx MIN_API_REVISION "$served"
# A constant the check cannot read stops a dry run too.
sed -i 's/^const MinRevision = /const minRevision = /' "$work/cli/internal/client/client.go"
commit "$work/cli"
expect 1 "an unreadable revision, dry run" cli 1
says "the refusal names the file" "internal/client/client.go"

# The highest release by version, a pre-release before its release; other tags are not releases.
repo order
released order v0.1.0-alpha.2
released order v0.1.0-alpha.10
tagis "alpha.10 after alpha.2" order v0.1.0-alpha.10
released order v0.1.0-beta.0
released order v0.1.0-rc.1
tagis "rc after beta" order v0.1.0-rc.1
released order v0.1.0
tagis "a release after its candidate" order v0.1.0
released order v9-test
tagis "a tag that is no release" order v0.1.0
git -C "$work/order" switch -q -c side
echo side >"$work/order/side"
commit "$work/order"
released order v0.9.0
git -C "$work/order" switch -q main
commit "$work/order" # main moves on, so the side tag neither is in HEAD nor contains it
tagis "a release HEAD does not contain" order v0.1.0

# A shallow checkout hides releases, so nothing is concluded from it.
git clone -q --depth 1 "file://$work/next" "$work/shallow"
expect 1 "a shallow checkout" shallow
says "the shallow refusal" "shallow"
expect 1 "a shallow checkout, dry run" shallow 1

# The tree the previous-release job migrates (scripts/ci/next-release.sh): the test-only migration
# only while the tree has none the previous release lacks, and the log says which.
tree() { # <dir> <versions>: a tree with that many migrations and p = 1
	local d=$work/$1 i
	mkdir -p "$d/internal/migrate/migrations"
	for ((i = 1; i <= $2; i++)); do echo 'SELECT 1;' >"$d/internal/migrate/migrations/000${i}_m.sql"; done
	echo 1 >"$d/internal/migrate/previous"
}
next_release() { # <name> <previous versions> <tree versions> <said> <migrations after> <p after> <rc>
	tree "old-$1" "$2"
	tree "new-$1" "$3"
	local rc=0
	"$here/../ci/next-release.sh" "$work/old-$1" "$work/new-$1" >"$work/err" 2>&1 || rc=$?
	says "$1" "$4"
	local files=("$work/new-$1"/internal/migrate/migrations/*.sql) p
	p=$(cat "$work/new-$1/internal/migrate/previous")
	if [ "${#files[@]} $p $rc" = "$5 $6 $7" ]; then
		pass=$((pass + 1))
	else
		fail=$((fail + 1))
		echo "FAIL: $1: ${#files[@]} migrations, p $p and rc=$rc, want $5, $6 and rc=$7" >&2
	fi
}
shopt -s nullglob # a count of no migration is 0
next_release same 2 2 "next release: this tree with the test-only migration on top, schema version 3" 3 2 0
if cmp -s "$work/new-same/internal/migrate/migrations/0003_next_release_test_only.sql" "$here/../ci/next-release-test-only.sql"; then
	pass=$((pass + 1))
else
	fail=$((fail + 1))
	echo "FAIL: same: the added migration is not next-release-test-only.sql" >&2
fi
next_release own 1 2 "next release: this tree with its own migrations, schema version 2" 2 1 0
next_release behind 2 1 "::error::this tree has schema version 1, below the previous release's 2" 1 1 1

echo "schema-test: $pass passed, $fail failed"
[ "$fail" -eq 0 ]

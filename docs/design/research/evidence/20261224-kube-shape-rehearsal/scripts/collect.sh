#!/usr/bin/env bash
# Keeps what the rehearsal's report needs before the teardown: pod images, the server's log, the
# token audiences (no token), and a scan of the kept files against the run's secret values.
set -euo pipefail
. "$(dirname "$0")/env.sh"
k get pods -A -o json | jq -r '.items[].spec.containers[].image' | sort -u >"$ev/images.txt"
k -n "$ns" logs deployment/bronzeward -c server >"$ev/server.log"
if [ -e "$W/ctl/no-scope/token.json" ]; then # only where that context signed in during this run
	python3 -I "$L/aud.py" "$W/ctl/no-scope/token.json" "$W/ctl/h-recovery/token.json" | tee "$ev/token-audiences.txt"
fi
for f in objectstore.yaml pg-restored.yaml barman-target; do
	[ ! -e "$W/$f" ] || cp "$W/$f" "$ev/"
done
# The values a log or evidence file must not hold: the generated passwords, keys and tokens.
pat=$W/secrets/patterns
(
	umask 077
	{
		# One pattern per line: these files end without a newline.
		for f in db-password admin-password seal-key idp-password s3-secret; do
			cat "$W/secrets/$f"
			echo
		done
		cat "$W/idp/seed.pat" # the identity provider's seed token
		echo
		for f in "$W"/secrets/init*.json; do jq -r '.root_token, .recovery_keys_b64[]?' "$f"; done
		find "$W/ctl" -name token.json -exec jq -r '.. | strings | select(length > 20 and (startswith("https://") | not))' {} +
	} | sed '/^.\{0,11\}$/d' >"$pat"
)
echo "patterns: $(wc -l <"$pat"), files scanned: $(find "$ev" "$W/up.log" "$W/create.log" -type f | wc -l)"
printf '%s\n' "$(cat "$W/secrets/admin-password")" >"$ev/.control"
hits=$(grep -rlF -f "$pat" "$ev/.control" | wc -l)
rm "$ev/.control"
echo "control hits: $hits"
[ "$hits" = 1 ] || die "the scan does not find a planted value"
if grep -rlF -f "$pat" "$ev" "$W/up.log" "$W/create.log"; then die "a secret value is in a kept file"; fi
ok "no secret value in the kept files"

# What renewing an OpenBao token can and cannot do

Investigation for [ginsys/bronzeward#1603](https://github.com/ginsys/bronzeward/issues/1603).

## 1. Question

The owner decided on 23 December 2026 that Bronzeward renews its own file tokens. Can renewal keep a
token alive past its maximum lifetime, which grant does it need, and what does OpenBao answer when it
refuses?

## 2. Pinned inputs and reproduction

- OpenBao 2.6.1, `ghcr.io/openbao/openbao:2.6.1@sha256:5b2486ab0fb90bbc788cc345b0a08616dfb375873ee8be5df3a2fd4d378a67e0`,
  in development mode (in memory, unsealed), root namespace.
- Synthetic tokens only, all created by the script. It prints lifetimes and refusals, never a token.
- Lifetimes of seconds stand for the real ones of days.

Start the server, run the script below in it, and remove it:

```sh
image=ghcr.io/openbao/openbao:2.6.1@sha256:5b2486ab0fb90bbc788cc345b0a08616dfb375873ee8be5df3a2fd4d378a67e0
docker run -d --name bao-renewal "$image" server -dev -dev-root-token-id=synthetic-root
docker exec -i bao-renewal sh -s < renewal.sh
docker rm -f bao-renewal
```

`renewal.sh`:

```sh
export BAO_ADDR=http://127.0.0.1:8200 BAO_TOKEN=synthetic-root
until bao status >/dev/null 2>&1; do sleep 1; done

bao policy write bw-token-self - >/dev/null <<'EOF'
path "auth/token/lookup-self" { capabilities = ["read"] }
path "auth/token/renew-self" { capabilities = ["update"] }
EOF
bao policy write none - >/dev/null <<'EOF'
path "secret/data/x" { capabilities = ["read"] }
EOF

new() { bao token create -orphan -no-default-policy -field=token "$@" 2>/dev/null; }
renew() { # renew <token> <label>: the granted lifetime in seconds, or the refusal
	out=$(BAO_TOKEN=$1 bao write -force -format=json auth/token/renew-self 2>&1) &&
		echo "$2 lease=$(echo "$out" | sed -n 's/.*"lease_duration": *\([0-9]*\).*/\1/p' | tail -1)" ||
		echo "$2 $(echo "$out" | sed -n 's/.*Code: \([0-9]*\).*/refused \1/p')"
}
every() { # every <seconds> <times> <token>
	i=1
	while [ $i -le $2 ]; do sleep $1; renew "$3" "  t+$((i * $1))s"; i=$((i + 1)); done
}

echo "1. no grant"
t=$(new -policy=none -ttl=1h)
BAO_TOKEN=$t bao token lookup 2>&1 | sed -n 's/.*Code: \([0-9]*\).*/  lookup-self refused \1/p'
renew "$t" "  renew-self"

echo "2. ordinary token, ttl 10s, explicit maximum 20s"
every 6 4 "$(new -policy=bw-token-self -ttl=10s -explicit-max-ttl=20s)"

echo "3. ordinary token, ttl 20s, token mount maximum 30s"
bao auth tune -default-lease-ttl=20s -max-lease-ttl=30s token/ >/dev/null
every 9 4 "$(new -policy=bw-token-self -ttl=20s)"

echo "4. periodic token, period 20s, the same 30s maximum"
every 9 8 "$(new -policy=bw-token-self -period=20s)"

echo "5. periodic token, period 45s, above the maximum"
renew "$(new -policy=bw-token-self -period=45s)" "  renew-self"

echo "6. periodic token, period 20s, explicit maximum 30s"
bao auth tune -default-lease-ttl=768h -max-lease-ttl=768h token/ >/dev/null
every 9 4 "$(new -policy=bw-token-self -period=20s -explicit-max-ttl=30s)"

echo "7. periodic token asked for by a creator without sudo"
bao policy write creator - >/dev/null <<'EOF'
path "auth/token/create" { capabilities = ["update"] }
EOF
c=$(new -policy=creator -ttl=1h)
BAO_TOKEN=$c bao write auth/token/create policies=creator no_default_policy=true period=1h 2>&1 | sed -n 's/^\* /  /p'

echo "8. by accessor, by a privileged token: renewal, then revocation"
a=$(bao token create -orphan -no-default-policy -policy=none -ttl=1h -field=token_accessor)
bao token renew -accessor "$a" >/dev/null 2>&1 && echo "  renewed" || echo "  refused"
bao token revoke -accessor "$a" >/dev/null 2>&1 && echo "  revoked" || echo "  refused"
bao token lookup -accessor "$a" >/dev/null 2>&1 && echo "  still there" || echo "  gone"

fields() { # fields <token>: the lookup-self fields renewal reads, never the token
	BAO_TOKEN=$1 bao read -format=json auth/token/lookup-self |
		sed -n '/"data": {/,/^  }/p' | # the data object only: the envelope has its own "renewable"
		sed -nE 's/^ *"(period|explicit_max_ttl|creation_ttl|renewable|expire_time)": *"?([^",]*)"?,?$/  \1=\2/p' |
		sed 's/expire_time=2.*/expire_time=(a time)/'
}

echo "9. what lookup-self answers"
t=$(new -policy=bw-token-self -period=1h -explicit-max-ttl=2h)
fields "$t"
[ "$(BAO_TOKEN=$t bao read -field=id auth/token/lookup-self)" = "$t" ] && echo "  id is the token itself"

echo "10. non-renewable token"
t=$(new -policy=bw-token-self -ttl=1h -renewable=false)
fields "$t"
BAO_TOKEN=$t bao write -force auth/token/renew-self 2>&1 | sed -n 's/.*Code: \([0-9]*\).*/  renew-self refused \1/p; s/^\* /  /p'

echo "11. expired token"
t=$(new -policy=bw-token-self -ttl=2s)
sleep 4
BAO_TOKEN=$t bao read auth/token/lookup-self 2>&1 | sed -n 's/.*Code: \([0-9]*\).*/  lookup-self refused \1/p'
renew "$t" "  renew-self"

echo "12. root token"
fields "$BAO_TOKEN"
```

## 3. Observed

Lifetimes are what the renewal granted, in seconds. A second or two either way varies between
runs.

| Case | Observed |
| --- | --- |
| 1. No grant | `lookup-self` and `renew-self` both `403` |
| 2. Ordinary, explicit maximum | 10, 8, 2, then `403` |
| 3. Ordinary, mount maximum | 20, 12, 3, then `403` |
| 4. Periodic, past the mount maximum | 20 at each of eight renewals, to 72 s under a 30 s maximum |
| 5. Periodic, period above the maximum | 30: the period is cut to the maximum |
| 6. Periodic with an explicit maximum | 20, 12, 3, then `403` |
| 7. Periodic, creator without `sudo` | refused: `root or sudo privileges required to create periodic token` |
| 8. By accessor | renewed, revoked, gone |
| 9. `lookup-self` | `period`, `explicit_max_ttl`, `creation_ttl`, `renewable`, `expire_time`, and the token itself as `id` |
| 10. Non-renewable | `renewable` false, no `period`; `renew-self` `400 lease is not renewable` |
| 11. Expired | `lookup-self` and `renew-self` both `403`, the status a policy refusal gets |
| 12. Root token | `expire_time` null |

## 4. What this decides

- Renewal alone does not end the stop at the maximum lifetime (32 days by default). Only a periodic
  token without an explicit maximum outlives it, so the owner's choice of renewal needs periodic
  tokens. The alternatives are in [compilation §16](../../spec/compilation.md#16-choices-for-owner-review),
  choice §16.51.
- The two self paths are all the grant renewal needs.
- The status does not say why, so an expired token is told from a refused one only by the expiry
  time learnt earlier.

## 5. Limits

Development mode only: no seal, no restart, no standby node. Lifetimes of seconds, not days.

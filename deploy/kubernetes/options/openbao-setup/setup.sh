#!/bin/sh
# Fills an OpenBao for Bronzeward (docs/spec/kubernetes-deployment.md §6): the namespace, the secret/
# (KV v2) and transit/ mounts, the four Transit keys, the Kubernetes auth method, and one policy and
# role per identity. It creates what is missing and rewrites the policies and roles, so it can be run
# again, after a run that stopped half way too. The policies are the .hcl files beside this script.
#
# By hand:  export BAO_TOKEN (a root token), sh setup.sh, then revoke the token yourself.
# The Job:  BW_ROOT_TOKEN_FILE names a file holding the root token. The script waits until OpenBao is
#           initialised and unsealed, and revokes that token when everything else is done.
#
# BAO_ADDR, BAO_CACERT     the OpenBao
# BW_KUBERNETES_NAMESPACE  the namespace of ServiceAccount bronzeward (required)
# BW_KUBERNETES_HOST       set: point the auth method at this API server, with OpenBao's own token and
#                          CA. Unset: configure the auth method yourself (an OpenBao outside the cluster)
# BW_BAO_NAMESPACE         the OpenBao namespace (bronzeward; empty is the root namespace)
# BW_AUTH_MOUNT            kubernetes
# BW_AUDIENCE              bronzeward-openbao
# BW_KEY_BASELINE, _STAGING, _DIGEST, _ARTIFACT  bw-baseline, bw-staging, bw-digest, bw-artifact. The
#                          policies name the keys: with other names, bring policies that name them
# BW_SIGNER true, BW_PRESENCE true, BW_REPORT false  which optional identities get a role. The role
#                          and policy of one that is switched off are removed
set -eu

die() {
  echo "setup: $*" >&2
  exit 1
}
say() { echo "setup: $*"; }
boolean() { # <name> <value>
  case $2 in
  true | false) ;;
  *) die "$1 is '$2': want true or false" ;;
  esac
}

dir=$(dirname "$0")
[ -n "${BW_KUBERNETES_NAMESPACE:-}" ] || die "BW_KUBERNETES_NAMESPACE is not set: the namespace of ServiceAccount bronzeward"
# One namespace: a role would read * or a list as more than one.
one_namespace="BW_KUBERNETES_NAMESPACE is '$BW_KUBERNETES_NAMESPACE': want the name of one Kubernetes namespace"
case $BW_KUBERNETES_NAMESPACE in
*[!a-z0-9-]* | -* | *-) die "$one_namespace" ;;
esac
[ "${#BW_KUBERNETES_NAMESPACE}" -le 63 ] || die "$one_namespace"
# Four different names, each one that OpenBao takes and Bronzeward loads.
keys=
for key in "${BW_KEY_BASELINE:-bw-baseline}" "${BW_KEY_STAGING:-bw-staging}" \
  "${BW_KEY_DIGEST:-bw-digest}" "${BW_KEY_ARTIFACT:-bw-artifact}"; do
  no_name="'$key' is no Transit key name: letters, digits and '_', with '.' and '-' only inside, at most 227"
  case $key in
  [!A-Za-z0-9_]* | *[!A-Za-z0-9_] | *[!A-Za-z0-9_.-]*) die "$no_name" ;;
  esac
  [ "${#key}" -le 227 ] || die "$no_name"
  case " $keys " in
  *" $key "*) die "the four Transit keys need four different names: $key is there twice" ;;
  esac
  keys="$keys $key"
done
namespace=${BW_BAO_NAMESPACE-bronzeward}
mount=${BW_AUTH_MOUNT:-kubernetes}
audience=${BW_AUDIENCE:-bronzeward-openbao}
signer=${BW_SIGNER:-true}
presence=${BW_PRESENCE:-true}
report=${BW_REPORT:-false}
boolean BW_SIGNER "$signer"
boolean BW_PRESENCE "$presence"
boolean BW_REPORT "$report"

identities="ingestion compiler metadata executor"
[ "$signer" = false ] || identities="$identities signer"
[ "$presence" = false ] || identities="$identities presence"
[ "$report" = false ] || identities="$identities orphan-report"
for identity in $identities; do
  [ -f "$dir/bw-$identity.hcl" ] || die "no policy $dir/bw-$identity.hcl"
done

if [ -n "${BW_ROOT_TOKEN_FILE:-}" ]; then
  # Exit 0 only when initialised and unsealed. No deadline: a failed Job would not run again.
  waited=0
  until status=$(bao status 2>&1); do
    if [ $((waited % 60)) -eq 0 ]; then
      say "waiting for OpenBao at ${BAO_ADDR:-} to be initialised and unsealed"
      printf '%s\n' "$status"
    fi
    sleep 5
    waited=$((waited + 5))
  done
  BAO_TOKEN=$(cat "$BW_ROOT_TOKEN_FILE")
  export BAO_TOKEN
fi

unset BAO_NAMESPACE
if ! answer=$(bao token lookup 2>&1); then
  printf '%s\n' "$answer" >&2
  # OpenBao's own refusal: "permission denied" alone is also what an unreadable CA file gives.
  case $answer in
  *'Code: 403'*) die "the token is refused: setup already finished (set setup: manual), or the token is wrong" ;;
  *) die "could not look up the token: run again when OpenBao answers" ;;
  esac
fi

# Nested names, as ops/bronzeward, one level at a time.
parent=
for part in $(printf '%s' "$namespace" | tr / ' '); do
  if ! BAO_NAMESPACE=$parent bao namespace lookup "$part" >/dev/null 2>&1; then
    BAO_NAMESPACE=$parent bao namespace create "$part" >/dev/null
    say "created namespace ${parent:+$parent/}$part"
  fi
  parent=${parent:+$parent/}$part
done
export BAO_NAMESPACE="$namespace"

case $(bao read -field=type sys/mounts/secret 2>/dev/null || true) in
'') bao secrets enable -path=secret -version=2 kv >/dev/null ;;
kv)
  case $(bao read -field=options sys/mounts/secret) in
  *version:2*) ;;
  *) die "secret/ is a KV version 1 mount; Bronzeward needs version 2" ;;
  esac
  ;;
*) die "secret/ holds another kind of engine; Bronzeward needs KV version 2 there" ;;
esac

case $(bao read -field=type sys/mounts/transit 2>/dev/null || true) in
'') bao secrets enable transit >/dev/null ;;
transit) ;;
*) die "transit/ holds another kind of engine" ;;
esac

for key in $keys; do
  bao read "transit/keys/$key" >/dev/null 2>&1 || bao write -f "transit/keys/$key" >/dev/null
  # A derived key wants a context Bronzeward never sends; never replace a key, it may hold data.
  derived=$(bao read -field=derived "transit/keys/$key") || die "could not read transit/keys/$key"
  encrypts=$(bao read -field=supports_encryption "transit/keys/$key") || die "could not read transit/keys/$key"
  if [ "$derived" != false ] || [ "$encrypts" != true ]; then
    die "transit/keys/$key is derived or cannot encrypt, so Bronzeward cannot use it; it is left as it is"
  fi
done

case $(bao read -field=type "sys/auth/$mount" 2>/dev/null || true) in
'') bao auth enable -path="$mount" kubernetes >/dev/null ;;
kubernetes) ;;
*) die "auth/$mount is another auth method" ;;
esac
if [ -n "${BW_KUBERNETES_HOST:-}" ]; then
  bao write "auth/$mount/config" kubernetes_host="$BW_KUBERNETES_HOST" >/dev/null
fi

for identity in $identities; do
  name=bw-$identity
  bao policy write "$name" "$dir/$name.hcl" >/dev/null
  bao write "auth/$mount/role/$name" \
    bound_service_account_names=bronzeward \
    bound_service_account_namespaces="$BW_KUBERNETES_NAMESPACE" \
    audience="$audience" token_policies="$name" token_no_default_policy=true \
    token_ttl=1h token_max_ttl=1h >/dev/null
done
# Deleting what is not there succeeds.
for identity in signer presence orphan-report; do
  case " $identities " in
  *" $identity "*) ;;
  *)
    bao delete "auth/$mount/role/bw-$identity" >/dev/null
    bao policy delete "bw-$identity" >/dev/null
    ;;
  esac
done
say "OpenBao holds the mounts, the keys and a policy and role for: $identities"

if [ -n "${BW_ROOT_TOKEN_FILE:-}" ]; then
  unset BAO_NAMESPACE
  bao token revoke -self >/dev/null
  if answer=$(bao token lookup 2>&1); then
    die "the root token still works after its revocation: revoke it by hand"
  fi
  case $answer in
  *'Code: 403'*) ;;
  *)
    printf '%s\n' "$answer" >&2
    die "could not confirm that the root token is revoked"
    ;;
  esac
  say "the root token is revoked: delete Secret bronzeward-openbao-root"
fi

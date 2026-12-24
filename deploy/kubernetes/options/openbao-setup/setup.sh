#!/bin/sh
# Fills an OpenBao for Bronzeward (docs/spec/kubernetes-deployment.md §6): the namespace, the secret/
# (KV v2) and transit/ mounts, the four Transit keys, the Kubernetes auth method, and one policy and
# role per identity. It creates what is missing and rewrites the policies and roles, so it can be run
# again, after a run that stopped half way too. The policies are the .hcl files beside this script.
#
# By hand:  sign in first (bao login, or BAO_TOKEN), then sh setup.sh --dry-run and sh setup.sh. It
#           revokes nothing. deploy/kubernetes/options/openbao-setup/operator-rights.hcl lists the
#           rights the token needs.
# The Job:  BW_ROOT_TOKEN_FILE names a file holding the root token. The script waits until OpenBao is
#           initialised and unsealed, and revokes that token when everything else is done.
# --dry-run reads and says what a run would create, rewrite or remove. It writes nothing and does not
#           check that the token may write.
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
# What bao answers for a thing that is not there, read from OpenBao 2.6.6. A refusal exits with the
# same status, so only the text tells them apart: any other answer ends the script.
present() { # <bao arguments>..., the thing last: 0 it is there, 1 it is not
  answer=$(bao "$@" 2>&1) && return 0
  for thing; do :; done
  # The one answer that means "not there" for this call: a failure may quote any of them. An API answer
  # is compared whole from its first "Code: " on.
  said=$answer
  case "$1 $thing" in
  'namespace '*) absent='Namespace not found' ;;
  'policy '*) absent="No policy named: $thing" ;;
  'read sys/mounts/'*)
    said=${answer#*'Code: '}
    absent="400. Errors:

* No secret engine mount at ${thing#sys/mounts/}/"
    ;;
  'read sys/auth/'*)
    said=${answer#*'Code: '}
    absent="400. Errors:

* No auth engine at ${thing#sys/auth/}/"
    ;;
  *) absent="No value found at $thing" ;;
  esac
  [ "$said" != "$absent" ] || return 1
  die "could not read (bao $*): $answer"
}
# Every write goes through here; a dry run only says it.
change() { # <what it does> <bao arguments>...
  if [ -n "$dry" ]; then
    say "would $1"
    return 0
  fi
  shift
  bao "$@" >/dev/null
}
kept() { [ -z "$dry" ] || say "$1 is present"; }

dry=
case $# in
0) ;;
*)
  [ "$*" = --dry-run ] || die "unknown argument '$*': the only one is --dry-run"
  [ -z "${BW_ROOT_TOKEN_FILE:-}" ] || die "--dry-run is for a run by hand: unset BW_ROOT_TOKEN_FILE"
  dry=1
  ;;
esac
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

# In a dry run, nothing is read under a namespace or mount that a run has still to make.
no_namespace=
no_transit=
no_auth=
# Nested names, as ops/bronzeward, one level at a time.
parent=
for part in $(printf '%s' "$namespace" | tr / ' '); do
  export BAO_NAMESPACE="$parent"
  full=${parent:+$parent/}$part
  if [ -z "$no_namespace" ] && present namespace lookup "$part"; then
    kept "namespace $full"
  else
    change "create namespace $full" namespace create "$part"
    no_namespace=$dry
    [ -n "$dry" ] || say "created namespace $full"
  fi
  parent=$full
done
export BAO_NAMESPACE="$namespace"

type=
if [ -z "$no_namespace" ] && present read -field=type sys/mounts/secret; then
  type=$(bao read -field=type sys/mounts/secret)
fi
case $type in
'') change "enable secret/ (KV version 2)" secrets enable -path=secret -version=2 kv ;;
kv)
  case $(bao read -field=options sys/mounts/secret) in
  *version:2*) kept secret/ ;;
  *) die "secret/ is a KV version 1 mount; Bronzeward needs version 2" ;;
  esac
  ;;
*) die "secret/ holds another kind of engine; Bronzeward needs KV version 2 there" ;;
esac

type=
if [ -z "$no_namespace" ] && present read -field=type sys/mounts/transit; then
  type=$(bao read -field=type sys/mounts/transit)
fi
case $type in
'')
  change "enable transit/" secrets enable transit
  no_transit=$dry
  ;;
transit) kept transit/ ;;
*) die "transit/ holds another kind of engine" ;;
esac

for key in $keys; do
  if [ -z "$no_transit" ] && present read "transit/keys/$key"; then
    kept "key $key"
  else
    change "create key $key" write -f "transit/keys/$key"
    [ -z "$dry" ] || continue
  fi
  # A derived key wants a context Bronzeward never sends; never replace a key, it may hold data.
  derived=$(bao read -field=derived "transit/keys/$key") || die "could not read transit/keys/$key"
  encrypts=$(bao read -field=supports_encryption "transit/keys/$key") || die "could not read transit/keys/$key"
  if [ "$derived" != false ] || [ "$encrypts" != true ]; then
    die "transit/keys/$key is derived or cannot encrypt, so Bronzeward cannot use it; it is left as it is"
  fi
done

type=
if [ -z "$no_namespace" ] && present read -field=type "sys/auth/$mount"; then
  type=$(bao read -field=type "sys/auth/$mount")
fi
case $type in
'')
  change "enable auth/$mount (kubernetes)" auth enable -path="$mount" kubernetes
  no_auth=$dry
  ;;
kubernetes) kept "auth/$mount" ;;
*) die "auth/$mount is another auth method" ;;
esac
if [ -n "${BW_KUBERNETES_HOST:-}" ]; then
  verb='write'
  if [ -n "$dry" ] && [ -z "$no_auth" ] && present read "auth/$mount/config"; then verb=replace; fi
  change "$verb auth/$mount/config: kubernetes_host=$BW_KUBERNETES_HOST" \
    write "auth/$mount/config" kubernetes_host="$BW_KUBERNETES_HOST"
fi

for identity in $identities; do
  name=bw-$identity
  verb=create
  if [ -n "$dry" ] && [ -z "$no_namespace" ] && present policy read "$name"; then verb=rewrite; fi
  change "$verb policy $name" policy write "$name" "$dir/$name.hcl"
  verb=create
  if [ -n "$dry" ] && [ -z "$no_auth" ] && present read "auth/$mount/role/$name"; then verb=rewrite; fi
  change "$verb role $name" write "auth/$mount/role/$name" \
    bound_service_account_names=bronzeward \
    bound_service_account_namespaces="$BW_KUBERNETES_NAMESPACE" \
    audience="$audience" token_policies="$name" token_no_default_policy=true \
    token_ttl=1h token_max_ttl=1h
done
# Deleting what is not there succeeds; a dry run names only what is there.
for identity in signer presence orphan-report; do
  case " $identities " in
  *" $identity "*) ;;
  *)
    name=bw-$identity
    if [ -z "$dry" ] || { [ -z "$no_auth" ] && present read "auth/$mount/role/$name"; }; then
      change "remove role $name" delete "auth/$mount/role/$name"
    fi
    if [ -z "$dry" ] || { [ -z "$no_namespace" ] && present policy read "$name"; }; then
      change "remove policy $name" policy delete "$name"
    fi
    ;;
  esac
done
if [ -n "$dry" ]; then
  say "dry run: nothing was written"
  exit 0
fi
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

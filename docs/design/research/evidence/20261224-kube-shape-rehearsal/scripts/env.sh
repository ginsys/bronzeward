# shellcheck shell=bash
# Sourced by the lab scripts of the rehearsal (ginsys/bronzeward#1612). Synthetic values only.
# shellcheck disable=SC2034 # the variables are read by the scripts that source this file
S=${LAB_DIR:?set it to an empty directory for the run}
B=$S
L=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd) # these scripts
W=$B/work
DL=$B/dl
ev=$W/evidence
repo=${REPO:?set it to a bronzeward checkout}
tag=v0.1.0-alpha.1
name=rehearsal
subnet=10.73.0.0/24
cp_ip=10.73.0.2
app_ip=10.73.0.200
bao_ip=10.73.0.201
idp_ip=10.73.0.100
idpdb_ip=10.73.0.101
groups_ip=10.73.0.102
app_host=bronzeward.rehearsal.test
bao_host=openbao.rehearsal.test
idp_host=idp.rehearsal.test
issuer=https://$idp_host:8443
ns=bronzeward
export KUBECONFIG=$W/kubeconfig TALOSCONFIG=$W/talosconfig KUBECTL_KUBERC=false

cd "$repo" || exit 1 # the tool versions are read there

say() { echo "== $(date +%H:%M:%S) $*"; }
ok() { echo "ok - $1"; }
die() {
	echo "not ok - $1" >&2
	exit 1
}
k() { kubectl --kubeconfig "$W/kubeconfig" "$@"; }
t() { "$DL/talosctl" "$@"; }
pin() { # <file at the tag> <name>
	git -C "$repo" show "$tag:$1" | sed -n "s/^$2=//p"
}
leaf() { # <file> <subjectAltName>, signed by the run's authority
	(
		cd "$W/pki" || exit 1
		umask 077
		openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj "/CN=$1" \
			-keyout "$1.key" -out "$1.csr" 2>/dev/null
		printf 'subjectAltName=%s\nbasicConstraints=CA:FALSE\nextendedKeyUsage=serverAuth\n' "$2" >"$1.san"
		openssl x509 -req -in "$1.csr" -CA ca.crt -CAkey ca.key -CAcreateserial -days 3 -extfile "$1.san" \
			-out "$1.crt" 2>/dev/null
	)
}
curl_lab() { # curl with the run's authority and the lab's names
	curl -sS --noproxy '*' --cacert "$W/pki/ca.crt" \
		--resolve "$app_host:443:$app_ip" --resolve "$app_host:80:$app_ip" \
		--resolve "$bao_host:8200:$bao_ip" --resolve "$idp_host:8443:$idp_ip" "$@"
}

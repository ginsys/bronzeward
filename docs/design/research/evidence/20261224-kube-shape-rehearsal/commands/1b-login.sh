jq -j .root_token init.json | bao login -no-print -
bao policy write bw-setup-rights bronzeward/deploy/kubernetes/options/openbao-setup/operator-rights.hcl
bao auth enable userpass
bao write auth/userpass/users/admin password=- token_policies=bw-setup-rights <admin-password
printf 'path "sys/storage/raft/snapshot" { capabilities = ["read"] }\n' | bao policy write bw-snapshot -
bao write auth/userpass/users/backup password=- token_policies=bw-snapshot <admin-password
bao token revoke -self
rm init.json
bao login -no-print -method=userpass username=admin password=- <admin-password

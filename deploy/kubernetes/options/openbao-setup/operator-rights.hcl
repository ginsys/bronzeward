# The rights a token needs to run setup.sh by hand, with the OpenBao namespace and auth mount at their
# defaults. scripts/test/openbao-setup-test.sh runs the script with exactly these.
#
# The paths are those of a policy in the root namespace: a rule for sys/*, auth/* or transit/* there
# does not reach into the namespace bronzeward. `read` on the config, policy and role paths is for
# --dry-run only. The token also needs to look itself up, which the default policy allows.
path "sys/namespaces/bronzeward" {
  capabilities = ["read", "update"]
}

path "bronzeward/sys/mounts/secret" {
  capabilities = ["read", "update"]
}

path "bronzeward/sys/mounts/transit" {
  capabilities = ["read", "update"]
}

path "bronzeward/transit/keys/*" {
  capabilities = ["read", "update"]
}

path "bronzeward/sys/auth/kubernetes" {
  capabilities = ["read", "update", "sudo"]
}

path "bronzeward/auth/kubernetes/config" {
  capabilities = ["read", "update"]
}

path "bronzeward/sys/policies/acl/bw-*" {
  capabilities = ["read", "update", "delete"]
}

path "bronzeward/auth/kubernetes/role/bw-*" {
  capabilities = ["read", "create", "update", "delete"]
}

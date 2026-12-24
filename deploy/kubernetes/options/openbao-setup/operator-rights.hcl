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

# A key by its name, not what is below it, as rotate.
path "bronzeward/transit/keys/+" {
  capabilities = ["read", "update"]
}

path "bronzeward/sys/auth/kubernetes" {
  capabilities = ["read", "update", "sudo"]
}

path "bronzeward/auth/kubernetes/config" {
  capabilities = ["read", "update"]
}

# The script's own seven names. Only the three it can switch off may be deleted.
path "bronzeward/sys/policies/acl/bw-ingestion" { capabilities = ["read", "update"] }
path "bronzeward/sys/policies/acl/bw-compiler" { capabilities = ["read", "update"] }
path "bronzeward/sys/policies/acl/bw-metadata" { capabilities = ["read", "update"] }
path "bronzeward/sys/policies/acl/bw-executor" { capabilities = ["read", "update"] }
path "bronzeward/sys/policies/acl/bw-signer" { capabilities = ["read", "update", "delete"] }
path "bronzeward/sys/policies/acl/bw-presence" { capabilities = ["read", "update", "delete"] }
path "bronzeward/sys/policies/acl/bw-orphan-report" { capabilities = ["read", "update", "delete"] }

path "bronzeward/auth/kubernetes/role/bw-ingestion" { capabilities = ["read", "create", "update"] }
path "bronzeward/auth/kubernetes/role/bw-compiler" { capabilities = ["read", "create", "update"] }
path "bronzeward/auth/kubernetes/role/bw-metadata" { capabilities = ["read", "create", "update"] }
path "bronzeward/auth/kubernetes/role/bw-executor" { capabilities = ["read", "create", "update"] }
path "bronzeward/auth/kubernetes/role/bw-signer" { capabilities = ["read", "create", "update", "delete"] }
path "bronzeward/auth/kubernetes/role/bw-presence" { capabilities = ["read", "create", "update", "delete"] }
path "bronzeward/auth/kubernetes/role/bw-orphan-report" { capabilities = ["read", "create", "update", "delete"] }

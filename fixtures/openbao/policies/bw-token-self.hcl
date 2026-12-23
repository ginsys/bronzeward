# Renewal of a file token (docs/spec/compilation.md §1.1.1, choice §16.52): each token Bronzeward
# reads from a file holds this policy beside its identity's one. Both paths act only on the token
# that calls them. bin/up writes this file as bw-token-self; internal/baotest writes it under a test
# name.
path "auth/token/lookup-self" { capabilities = ["read"] }
path "auth/token/renew-self" { capabilities = ["update"] }

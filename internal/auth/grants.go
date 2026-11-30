package auth

// Stored grants (persistence-api.md §10.6): which grant gives a role, and how its role joins the
// mapped ones. A revoked or denied subject is refused before either is asked.

// StoredRolesSQL is the roles that the active installation-wide grants of the human principal $1
// give, comma-separated, or "" for none; i is the installation_state row of the same statement, so
// the grants and the epoch they are judged in are one reading. A grant of an earlier epoch, one
// with an end and one of clusters give nothing installation-wide.
const StoredRolesSQL = `(SELECT coalesce(string_agg(g.role, ','), '') FROM role_grant g
	WHERE g.subject = $1 AND g.installation AND g.epoch = i.epoch
		AND NOT EXISTS (SELECT FROM role_grant_end e WHERE e.role_grant = g.id))`

// WithStored is the effective roles of a human whose token maps to mapped and whose grants give
// stored (StoredRolesSQL): neither source removes what the other grants.
func WithStored(mapped []Role, stored string) []Role {
	has := map[Role]bool{}
	for _, r := range append(ParseRoles(stored), mapped...) {
		has[r] = true
	}
	return effective(has)
}

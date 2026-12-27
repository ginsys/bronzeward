package auth

import "strings"

// Stored grants (persistence-api.md §10.6): which grant gives a role, and how its role joins the
// mapped ones. A revoked or denied subject is refused before either is asked.

// StoredRolesSQL is the roles that the active installation-wide grants of the human principal $1
// give, comma-separated, or "" for none. A grant outlasts a recovery entry, as the backup had it
// (§10.6 "Recovery mode and restore"). One of an epoch that an earlier version's entry ended, one
// with an end and one of clusters give nothing installation-wide.
const StoredRolesSQL = `(SELECT coalesce(string_agg(g.role, ','), '') FROM role_grant g
	WHERE g.subject = $1 AND g.installation
		AND NOT EXISTS (SELECT FROM lapsed_epoch l WHERE l.epoch = g.epoch)
		AND NOT EXISTS (SELECT FROM role_grant_end e WHERE e.role_grant = g.id))`

// StoredClusterRolesSQL is the roles that the active grants of clusters of the human principal $1
// give, as "<cluster> <role>" pairs, comma-separated, or "" for none.
const StoredClusterRolesSQL = `(SELECT coalesce(string_agg(c.cluster || ' ' || g.role, ','), '') FROM role_grant g
	CROSS JOIN LATERAL unnest(g.clusters) AS c(cluster)
	WHERE g.subject = $1 AND NOT g.installation
		AND NOT EXISTS (SELECT FROM lapsed_epoch l WHERE l.epoch = g.epoch)
		AND NOT EXISTS (SELECT FROM role_grant_end e WHERE e.role_grant = g.id))`

// ClusterRoles is the effective roles (effective) on each cluster that StoredClusterRolesSQL's
// pairs give, nil for none. A cluster identifier holds no space or comma.
func ClusterRoles(stored string) map[string][]Role {
	if stored == "" {
		return nil
	}
	has := map[string]map[Role]bool{}
	for _, pair := range strings.Split(stored, ",") {
		cluster, role, ok := strings.Cut(pair, " ")
		if !ok {
			continue
		}
		if has[cluster] == nil {
			has[cluster] = map[Role]bool{}
		}
		has[cluster][Role(role)] = true
	}
	out := make(map[string][]Role, len(has))
	for cluster, granted := range has {
		out[cluster] = effective(granted)
	}
	return out
}

// MergeClusterRoles is the effective roles on each cluster that two sources give together, as the
// mapped and the stored ones are on a request (persistence-api.md §10.6 "A request's roles"):
// neither removes what the other grants. It changes neither argument and answers nil for none.
func MergeClusterRoles(mapped, stored map[string][]Role) map[string][]Role {
	if len(mapped) == 0 && len(stored) == 0 {
		return nil
	}
	out := make(map[string][]Role, len(mapped)+len(stored))
	for _, from := range []map[string][]Role{mapped, stored} {
		for cluster, roles := range from {
			has := rolesSet(out[cluster], roles)
			out[cluster] = effective(has)
		}
	}
	return out
}

// WithStored is the effective roles of a human whose token maps to mapped and whose grants give
// stored (StoredRolesSQL): neither source removes what the other grants.
func WithStored(mapped []Role, stored string) []Role {
	has := map[Role]bool{}
	for _, r := range append(ParseRoles(stored), mapped...) {
		has[r] = true
	}
	return effective(has)
}

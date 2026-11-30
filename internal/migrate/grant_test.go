package migrate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// PA §10.6 "Records" and "A revoked grant ends the subject's rules": what a stored grant, its end
// and a rule end by a revoked grant refuse from a writer that bypasses the API. Each grant and each
// end is immutable, and a grant takes one end.
func TestRoleGrantConstraints(t *testing.T) {
	db, _ := installed(t)
	r := releaseRows(t, db)
	var epoch string
	if err := db.QueryRow(`SELECT epoch FROM installation_state`).Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	service := id.New(id.Principal)
	mustExec(t, db, `INSERT INTO principal (id, kind, name, responsible, created_at) VALUES ($1, 'service', 'ci', $2, now())`,
		service, r.human)
	act := func(actID string) stmt {
		return stmt{insertActAs, []any{actID, r.human, "admin", "grant", r.human, id.New(id.Request)}}
	}
	toolAct := func(actID string) stmt {
		return stmt{`INSERT INTO act (id, principal, principal_kind, via, action, subjects, epoch, at)
			SELECT $1, $2, 'human', 'tool', 'grant.create', '{}', epoch, now() FROM installation_state`, []any{actID, r.human}}
	}
	clusters := func(n int) string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = id.New(id.Cluster)
		}
		return "{" + strings.Join(ids, ",") + "}"
	}
	at := time.Now()
	grant := func(grantID, actID string) record {
		return newRecord("role_grant", "id", grantID, "subject", r.human, "role", "warden", "installation", true, "clusters", nil,
			"reason", "on call", "granted_by", r.human, "granted_role", "admin", "epoch", epoch, "at", at, "act", actID)
	}
	ok := func(name string, kv ...any) {
		t.Helper()
		a := id.New(id.Act)
		accepted(t, db, name, grant(id.New(id.Grant), a).with(kv...).stmt(), act(a))
	}
	no := func(name, want string, kv ...any) {
		t.Helper()
		a := id.New(id.Act)
		refused(t, db, name, want, grant(id.New(id.Grant), a).with(kv...).stmt(), act(a))
	}
	for _, role := range []string{"viewer", "author", "publisher", "warden", "admin"} {
		ok("an installation-wide "+role, "role", role)
	}
	ok("a warden of 256 clusters", "installation", false, "clusters", clusters(256))
	ok("a viewer of one cluster", "role", "viewer", "installation", false, "clusters", clusters(1))
	a := id.New(id.Act)
	accepted(t, db, "the tool's admin, under no role", grant(id.New(id.Grant), a).with("role", "admin", "granted_role", nil).stmt(),
		toolAct(a))
	no("the tool's warden", "23514", "granted_role", nil)
	no("another prefix", "23514", "id", id.New(id.Approval))
	no("another role", "23514", "role", "approver")
	no("granted by another role", "23514", "granted_role", "warden")
	no("both scopes", "23514", "clusters", clusters(1))
	no("neither scope", "23514", "installation", false)
	no("no cluster", "23514", "installation", false, "clusters", "{}")
	no("257 clusters", "23514", "installation", false, "clusters", clusters(257))
	no("a null cluster", "23514", "installation", false, "clusters", "{NULL}")
	no("an admin of one cluster", "23514", "role", "admin", "installation", false, "clusters", clusters(1))
	no("a service subject", "23503", "subject", service)
	no("a service grantor", "23503", "granted_by", service)
	no("a blank reason", "23514", "reason", "  ")
	no("a long reason", "23514", "reason", strings.Repeat("a", 1025))
	no("no act", "23503", "act", id.New(id.Act))

	// Two grants of one subject, role and scope stand, each with its own end.
	kept, twin := id.New(id.Grant), id.New(id.Grant)
	keptAct, twinAct := id.New(id.Act), id.New(id.Act)
	commitRows(t, db, grant(kept, keptAct).stmt(), act(keptAct), grant(twin, twinAct).stmt(), act(twinAct))
	end := func(grantID, actID string) record {
		return newRecord("role_grant_end", "role_grant", grantID, "revoked_by", r.human, "role", "admin", "reason", "left",
			"epoch", epoch, "at", at, "act", actID)
	}
	endNo := func(name, want string, kv ...any) {
		t.Helper()
		a := id.New(id.Act)
		refused(t, db, name, want, end(kept, a).with(kv...).stmt(), act(a))
	}
	endNo("an end of no grant", "23503", "role_grant", id.New(id.Grant))
	endNo("an end by another role", "23514", "role", "warden")
	endNo("an end by a service", "23503", "revoked_by", service)
	endNo("a blank end reason", "23514", "reason", " ")
	for _, column := range []string{"revoked_by", "role", "reason", "act"} {
		endNo("an end without "+column, "23502", column, nil)
	}
	endAct := id.New(id.Act)
	commitRows(t, db, end(kept, endAct).stmt(), act(endAct))
	endNo("a second end", "23505")

	// A rule end by a revoked grant names a grant that has its end, and no person, role, reason or act.
	rule, ruleAct := id.New(id.ApprovalRule), id.New(id.Act)
	commitRows(t, db, newRecord("approval_rule", "id", rule, "cluster", r.cluster, "operation", "adopt",
		"content", "{"+id.New(id.FragmentRevision)+"}", "all_workers", true, "machines", nil, "expires_at", at.Add(time.Hour),
		"reason", "routine", "author", r.human, "role", "warden", "epoch", epoch, "act", ruleAct, "at", at).stmt(),
		stmt{insertActAs, []any{ruleAct, r.human, "warden", "approval-rule", r.cluster, id.New(id.Request)}})
	ruleEnd := newRecord("approval_rule_end", "rule", rule, "cause", "author-grant-revoked", "revoked_by", nil, "role", nil,
		"reason", nil, "act", nil, "epoch", epoch, "at", at, "role_grant", kept)
	accepted(t, db, "a rule end by a revoked grant", ruleEnd.stmt())
	refused(t, db, "a rule end by a revoked grant naming none", "23514", ruleEnd.with("role_grant", nil).stmt())
	refused(t, db, "a rule end by a grant with no end", "23503", ruleEnd.with("role_grant", twin).stmt())
	refused(t, db, "a lost role naming a grant", "23514", ruleEnd.with("cause", "author-role-lost").stmt())
	refused(t, db, "a rule end by a revoked grant with a person", "23514", ruleEnd.with("revoked_by", r.human).stmt())

	for _, stmt := range []string{
		"UPDATE role_grant SET reason = reason", "DELETE FROM role_grant", "TRUNCATE role_grant CASCADE",
		"UPDATE role_grant_end SET reason = reason", "DELETE FROM role_grant_end", "TRUNCATE role_grant_end CASCADE",
	} {
		if _, err := db.Exec(stmt); sqlState(err) != ImmutableSQLState {
			t.Errorf("%s: %v; want SQLSTATE %s", stmt, err, ImmutableSQLState)
		}
	}

	// A plan the ended rule approved can be written revoked with that reason. The constraint alone is
	// probed, on a copy of plan_state that keeps its CHECKs.
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, q := range []string{
		`CREATE TEMPORARY TABLE probe_plan_state (LIKE plan_state INCLUDING CONSTRAINTS)`,
		`ALTER TABLE probe_plan_state ALTER COLUMN plan DROP NOT NULL, ALTER COLUMN updated_at DROP NOT NULL, ALTER COLUMN revision DROP NOT NULL`,
	} {
		if _, err := conn.ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	for reason, want := range map[string]string{"author-grant-revoked": "", "author-grant-ended": "23514"} {
		_, err := conn.ExecContext(context.Background(),
			`INSERT INTO probe_plan_state (state, approval, reason) VALUES ('revoked', 'a', $1)`, reason)
		if sqlState(err) != want || (want == "" && err != nil) {
			t.Errorf("plan reason %s: %v; want SQLSTATE %q", reason, err, want)
		}
	}
}

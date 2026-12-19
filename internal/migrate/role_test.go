package migrate

import (
	"slices"
	"testing"
)

// persistence-api.md §10.3.4 "Stored rows and the schema": every constraint on a role column takes
// the roles an act of that kind records under the ladder, and no old name. Each column is probed on
// a copy of its table that keeps the CHECK constraints and drops NOT NULL, so the role decides
// alone. The control is that each allowed role is accepted.
func TestSchemaRoleConstraints(t *testing.T) {
	db, _ := migrated(t)
	db.SetMaxOpenConns(1) // the probe tables are temporary: one session holds them
	five := []string{"viewer", "author", "publisher", "warden", "admin"}
	warden, admin, publisher := []string{"warden"}, []string{"admin"}, []string{"publisher"}
	columns := []struct {
		table, column string
		// with and values are the other columns a constraint over the role also reads.
		with, values string
		allowed      []string
	}{
		{table: "automation_token", column: "roles", allowed: []string{"viewer", "author", "publisher"}},
		{table: "act", column: "role", with: "via, request_id", values: "'api', 'req_aaaaaaaaaaaaaaaaaaaaaaaaaa'", allowed: five},
		{table: "operation", column: "created_role", with: "kind, state, draft, draft_revision, created_by, created_by_kind",
			values: "'publish', 'queued', 'd', 1, 'p', 'human'", allowed: five},
		{table: "machine_freeze", column: "role", with: "frozen", values: "true", allowed: []string{"author"}},
		{table: "machine_freeze", column: "role", with: "frozen", values: "false", allowed: warden},
		{table: "approval", column: "role", with: "approver, act", values: "'p', 'a'", allowed: warden},
		{table: "approval_revocation", column: "role", allowed: warden},
		{table: "apply_start", column: "role", allowed: warden},
		{table: "approval_rule", column: "role", allowed: warden},
		{table: "approval_rule_end", column: "role", with: "cause, revoked_by, reason, act", values: "'revocation', 'p', 'r', 'a'", allowed: warden},
		{table: "plan_cancellation", column: "role", with: "cancelled_by_kind", values: "'human'", allowed: []string{"publisher", "warden"}},
		{table: "import_copy_hide", column: "role", with: "revision, reason", values: "'i', 'r'", allowed: warden},
		{table: "identity_revocation", column: "role", allowed: admin},
		{table: "cluster_deletion", column: "role", allowed: admin},
		{table: "attempt_accounting", column: "role", with: "basis, decided_by, act, start_observation, end_observation, facts",
			values: "'decision', 'p', 'a', 'o', 'o', '{}'", allowed: admin},
		{table: "scope_accounting", column: "role", allowed: admin},
		{table: "scope_release", column: "role", allowed: admin},
		{table: "recovery_exit", column: "role", allowed: admin},
		{table: "release", column: "published_role", allowed: publisher},
		{table: "plan", column: "created_role", allowed: publisher},
		{table: "role_grant", column: "role", with: "installation, granted_role", values: "true, 'admin'", allowed: five},
		{table: "role_grant", column: "granted_role", with: "role, installation", values: "'viewer', true", allowed: admin},
		{table: "role_grant_end", column: "role", allowed: admin},
	}

	// A role column the table above does not name is one nobody probes.
	rows, err := db.Query(`SELECT table_name || '.' || column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND column_name IN ('role', 'roles', 'created_role', 'published_role', 'granted_role')`)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		found = append(found, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	var probed []string
	for _, c := range columns {
		probed = append(probed, c.table+"."+c.column)
	}
	slices.Sort(found)
	slices.Sort(probed)
	if !slices.Equal(found, slices.Compact(probed)) {
		t.Fatalf("role columns %v; this test probes %v", found, slices.Compact(probed))
	}

	exec := func(q string) error {
		_, err := db.Exec(q)
		return err
	}
	for _, c := range columns {
		probe := "probe_" + c.table
		if err := exec("CREATE TEMPORARY TABLE IF NOT EXISTS " + probe + " (LIKE " + c.table + " INCLUDING CONSTRAINTS)"); err != nil {
			t.Fatal(err)
		}
		if err := exec(`DO $$ DECLARE col text; BEGIN
			FOR col IN SELECT attname FROM pg_attribute WHERE attrelid = '` + probe + `'::regclass AND attnum > 0 AND attnotnull
			LOOP EXECUTE format('ALTER TABLE ` + probe + ` ALTER COLUMN %I DROP NOT NULL', col); END LOOP; END $$`); err != nil {
			t.Fatal(err)
		}
		for _, role := range append(slices.Clone(five), "approver", "recovery-admin") {
			names, values := c.column, "'"+role+"'"
			if c.column == "roles" {
				values = "ARRAY['" + role + "']::text[]"
			}
			if c.with != "" {
				names, values = names+", "+c.with, values+", "+c.values
			}
			err := exec("INSERT INTO " + probe + " (" + names + ") VALUES (" + values + ")")
			switch want := slices.Contains(c.allowed, role); {
			case want && err != nil:
				t.Errorf("%s.%s %s %s: refused: %v", c.table, c.column, c.values, role, err)
			case !want && sqlState(err) != "23514":
				t.Errorf("%s.%s %s %s: %v; want a check violation", c.table, c.column, c.values, role, err)
			}
		}
	}
}

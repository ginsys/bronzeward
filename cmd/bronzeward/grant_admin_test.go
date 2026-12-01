package main

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/dbtest"
)

var grantLine = regexp.MustCompile(`^grt_[a-z2-7]{26}\n$`)

// §10.6 "The first admin": grant-admin writes an installation-wide admin grant to the subject, with
// the operator as who granted it and no role, and its act by the tool; it works whatever grants
// exist, and running it twice writes two grants.
func TestGrantAdminCommand(t *testing.T) {
	db, dsn := dbtest.New(t)
	cfg := configFile(t, dsn)
	if err := runMigrate([]string{"-config", cfg}, io.Discard); err != nil {
		t.Fatal(err)
	}
	grant := func(subject, operator string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if err := runGrantAdmin([]string{"-config", cfg, "-subject", subject, "-reason", "the first admin", "-operator", operator},
			&out, &errb); err != nil {
			t.Fatalf("grant-admin: %v; %s", err, errb.String())
		}
		if !grantLine.MatchString(out.String()) {
			t.Fatalf("stdout %q; want exactly the grant's identifier", out.String())
		}
		return strings.TrimSpace(out.String())
	}
	written := func(g, subject, operator string) {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM role_grant r JOIN principal s ON s.id = r.subject
				JOIN principal o ON o.id = r.granted_by JOIN act a ON a.id = r.act JOIN installation_state i ON i.epoch = r.epoch
			WHERE r.id = $1 AND s.iss = 'https://idp.test' AND s.sub = $2 AND o.sub = $3 AND r.role = 'admin' AND r.installation
				AND r.clusters IS NULL AND r.granted_role IS NULL AND r.reason = 'the first admin' AND a.via = 'tool'
				AND a.role IS NULL AND a.action = 'grant.create' AND a.principal = o.id AND a.epoch = r.epoch
				AND a.subjects = ARRAY[r.id, r.subject]`, g, subject, operator).Scan(&n); err != nil || n != 1 {
			t.Fatalf("grant %s: %d rows, %v", g, n, err)
		}
	}
	first := grant("h-first", "h-operator")
	written(first, "h-first", "h-operator")
	again := grant("h-first", "h-operator")
	written(again, "h-first", "h-operator")
	if first == again {
		t.Fatal("the second run answered the first grant")
	}
	written(grant("h-operator", "h-operator"), "h-operator", "h-operator")
}

// The tool refuses a subject or an operator that is revoked or listed in deniedSubjects, and takes
// no role, scope or revocation.
func TestGrantAdminCommandRefusals(t *testing.T) {
	db, dsn := dbtest.New(t)
	cfg := configFile(t, dsn)
	if err := runMigrate([]string{"-config", cfg}, io.Discard); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	listing := strings.Replace(string(body), "    audience: bronzeward\n",
		"    audience: bronzeward\n  deniedSubjects:\n    - {iss: https://idp.test, sub: h-listed}\n", 1)
	listed := configFile(t, dsn)
	if err := os.WriteFile(listed, []byte(listing), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO principal (id, kind, iss, sub, revoked, created_at)
		VALUES ('idn_aaaaaaaaaaaaaaaaaaaaaaaaaa', 'human', 'https://idp.test', 'h-revoked', true, now())`); err != nil {
		t.Fatal(err)
	}
	args := func(config, subject, reason, operator string) []string {
		return []string{"-config", config, "-subject", subject, "-reason", reason, "-operator", operator}
	}
	full := args(cfg, "h-new", "r", "h-operator")
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"a revoked subject":     {args(cfg, "h-revoked", "r", "h-operator"), "revoked"},
		"a revoked operator":    {args(cfg, "h-new", "r", "h-revoked"), "revoked"},
		"a listed subject":      {args(listed, "h-listed", "r", "h-operator"), "deniedSubjects"},
		"a listed operator":     {args(listed, "h-new", "r", "h-listed"), "deniedSubjects"},
		"a blank reason":        {args(cfg, "h-new", "  ", "h-operator"), "reason"},
		"a long reason":         {args(cfg, "h-new", strings.Repeat("r", 1025), "h-operator"), "reason"},
		"no subject":            {[]string{"-config", cfg, "-reason", "r", "-operator", "h-operator"}, "missing -subject"},
		"no reason":             {[]string{"-config", cfg, "-subject", "h-new", "-operator", "h-operator"}, "missing -reason"},
		"no operator":           {[]string{"-config", cfg, "-subject", "h-new", "-reason", "r"}, "missing -operator"},
		"no config":             {[]string{"-subject", "h-new", "-reason", "r", "-operator", "h-operator"}, "missing -config"},
		"a role":                {append(full, "-role", "warden"), "flag provided but not defined"},
		"a scope":               {append(full, "-clusters", "cl_aaaaaaaaaaaaaaaaaaaaaaaaaa"), "flag provided but not defined"},
		"a revocation argument": {append(full, "revoke"), "unexpected arguments"},
	} {
		var out bytes.Buffer
		err := runGrantAdmin(c.args, &out, io.Discard)
		if err == nil || !strings.Contains(err.Error(), c.want) || out.Len() != 0 {
			t.Errorf("%s: error %v, stdout %q; want one naming %q", name, err, out.String(), c.want)
		}
	}
	var grants, acts, listedRows int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM role_grant), (SELECT count(*) FROM act),
		(SELECT count(*) FROM principal WHERE sub = 'h-listed')`).Scan(&grants, &acts, &listedRows); err != nil {
		t.Fatal(err)
	}
	if grants != 0 || acts != 0 || listedRows != 0 {
		t.Fatalf("refused runs left %d grants, %d acts and %d rows of the listed subject", grants, acts, listedRows)
	}
}

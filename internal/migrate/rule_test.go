package migrate

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// PA §10.3.3: what the standing approval rule and its end refuse from a writer that bypasses the
// API, and that a rule takes one end.
func TestApprovalRuleConstraints(t *testing.T) {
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
		return stmt{insertActAs, []any{actID, r.human, "warden", "approval-rule", r.cluster, id.New(id.Request)}}
	}
	list := func(p id.Prefix, n int) string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = id.New(p)
		}
		return "{" + strings.Join(ids, ",") + "}"
	}
	at := time.Now()
	rule := func(ruleID, actID string) record {
		return newRecord("approval_rule", "id", ruleID, "cluster", r.cluster, "operation", "adopt",
			"content", list(id.FragmentRevision, 1), "all_workers", true, "machines", nil, "expires_at", at.Add(720*time.Hour),
			"reason", "routine", "author", r.human, "role", "warden", "epoch", epoch, "act", actID, "at", at)
	}
	named := func(ruleID, actID string) record {
		return rule(ruleID, actID).with("operation", "apply-config", "content", list(id.ProfileRevision, 256),
			"all_workers", false, "machines", list(id.Machine, 256))
	}
	base := func(name, want string, kv ...any) {
		t.Helper()
		a := id.New(id.Act)
		refused(t, db, name, want, rule(id.New("rul"), a).with(kv...).stmt(), act(a))
	}
	a := id.New(id.Act)
	accepted(t, db, "a rule for every worker", rule(id.New("rul"), a).stmt(), act(a))
	a = id.New(id.Act)
	accepted(t, db, "a rule for named machines", named(id.New("rul"), a).stmt(), act(a))
	base("another prefix", "23514", "id", id.New(id.Approval))
	base("another operation", "23514", "operation", "upgrade")
	base("no content", "23514", "content", "{}")
	base("257 content items", "23514", "content", list(id.FragmentRevision, 257))
	base("a null content item", "23514", "content", "{NULL}")
	base("both selectors", "23514", "machines", list(id.Machine, 1))
	base("neither selector", "23514", "all_workers", false)
	base("no machine", "23514", "all_workers", false, "machines", "{}")
	base("257 machines", "23514", "all_workers", false, "machines", list(id.Machine, 257))
	base("a null machine", "23514", "all_workers", false, "machines", "{NULL}")
	base("an expiry at the writing", "23514", "expires_at", at)
	base("an expiry past 30 days", "23514", "expires_at", at.Add(720*time.Hour+time.Second))
	base("a blank reason", "23514", "reason", "  ")
	base("a reason of tabs and line breaks", "23514", "reason", "\t\r\n")
	// What the API's blank test (strings.TrimSpace) counts as space beyond ASCII: U+0085, U+00A0
	// and the separators of the Z categories.
	for _, space := range []string{"\u0085", " ", " ", " ", " ", " ", " ", " ", " ", "　"} {
		base(fmt.Sprintf("a reason of %U alone", []rune(space)[0]), "23514", "reason", space)
	}
	a = id.New(id.Act)
	accepted(t, db, "a reason with spaces around text", rule(id.New("rul"), a).with("reason", " u　").stmt(), act(a))
	base("a long reason", "23514", "reason", strings.Repeat("a", 1025))
	base("another role", "23514", "role", "author")
	base("a service author", "23503", "author", service)
	base("another cluster", "23503", "cluster", id.New(id.Cluster))
	base("no act", "23503", "act", id.New(id.Act))

	// A window is three columns, all or none, of a rule that applies a configuration, a time of day
	// that differs at its two ends in a zone the database knows.
	windowed := func(kv ...any) record {
		// with replaces columns a record already has, so the window's are added here.
		w := named(id.New("rul"), "")
		w.cols = append(slices.Clone(w.cols), "window_from", "window_until", "window_zone")
		return w.with("window_from", "02:00", "window_until", "04:00", "window_zone", "Europe/Brussels").with(kv...)
	}
	windowedRefused := func(name, want string, kv ...any) {
		t.Helper()
		a := id.New(id.Act)
		refused(t, db, name, want, windowed(kv...).with("act", a).stmt(), act(a))
	}
	a = id.New(id.Act)
	accepted(t, db, "a rule with a window", windowed("act", a).stmt(), act(a))
	a = id.New(id.Act)
	accepted(t, db, "a window across midnight", windowed("act", a, "window_from", "22:00", "window_until", "04:00").stmt(), act(a))
	windowedRefused("a window with no zone", "23514", "window_zone", nil)
	windowedRefused("a window with no start", "23514", "window_from", nil)
	windowedRefused("a window with no end", "23514", "window_until", nil)
	windowedRefused("a zone alone", "23514", "window_from", nil, "window_until", nil)
	windowedRefused("a window that starts when it ends", "23514", "window_until", "02:00")
	windowedRefused("a window on an adopt rule", "23514", "operation", "adopt", "content", list(id.FragmentRevision, 1),
		"all_workers", true, "machines", nil)
	windowedRefused("an unknown zone", "22023", "window_zone", "Mars/Olympus")

	kept, keptAct := id.New("rul"), id.New(id.Act)
	commitRows(t, db, rule(kept, keptAct).stmt(), act(keptAct))
	endAct := id.New(id.Act)
	revocation := newRecord("approval_rule_end", "rule", kept, "cause", "revocation", "revoked_by", r.human, "role", "warden",
		"reason", "no longer wanted", "act", endAct, "epoch", epoch, "at", at)
	lost := newRecord("approval_rule_end", "rule", kept, "cause", "author-role-lost", "revoked_by", nil, "role", nil,
		"reason", nil, "act", nil, "epoch", epoch, "at", at)
	end := func(name, want string, r record) {
		t.Helper()
		refused(t, db, name, want, r.stmt(), act(endAct))
	}
	accepted(t, db, "a revocation", revocation.stmt(), act(endAct))
	accepted(t, db, "a lost role", lost.stmt())
	end("another cause", "23514", lost.with("cause", "expired"))
	for _, column := range []string{"revoked_by", "role", "reason", "act"} {
		end("a revocation without "+column, "23514", revocation.with(column, nil))
		end("a lost role with "+column, "23514", lost.with(column, revocation.vals[column]))
	}
	end("a blank revocation reason", "23514", revocation.with("reason", " "))
	end("a revocation reason of tabs and line breaks", "23514", revocation.with("reason", "\t\r\n"))
	end("a revocation reason of U+00A0 alone", "23514", revocation.with("reason", " "))
	end("a revocation reason of U+3000 alone", "23514", revocation.with("reason", "　"))
	end("a revocation by another role", "23514", revocation.with("role", "admin"))
	end("a revocation by a service", "23503", revocation.with("revoked_by", service))
	end("an end of no rule", "23503", lost.with("rule", id.New("rul")))
	commitRows(t, db, lost.stmt())
	end("a second end", "23505", revocation)

	for _, stmt := range []string{
		"UPDATE approval_rule SET reason = reason", "DELETE FROM approval_rule", "TRUNCATE approval_rule CASCADE",
		"UPDATE approval_rule_end SET cause = cause", "DELETE FROM approval_rule_end", "TRUNCATE approval_rule_end",
	} {
		if _, err := db.Exec(stmt); sqlState(err) != ImmutableSQLState {
			t.Errorf("%s: %v; want SQLSTATE %s", stmt, err, ImmutableSQLState)
		}
	}
}

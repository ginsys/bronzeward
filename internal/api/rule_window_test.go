package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A standing rule may carry an apply window (ginsys/bronzeward#1528): a time of day in a named time
// zone, every day. The plans the rule approves are sent only inside it; a rule without one means now.

// ruleWindowSeen is a rule's window as a client reads it.
type ruleWindowSeen struct {
	From     string `json:"from"`
	Until    string `json:"until"`
	TimeZone string `json:"timeZone"`
}

// clockIn is the database's clock, offset by d, as the HH:MM of zone: a window that holds now, or one
// that does not, with no waiting.
func clockIn(t *testing.T, db *sql.DB, zone string, d time.Duration) string {
	t.Helper()
	var s string
	if err := db.QueryRow(`SELECT to_char((clock_timestamp() + make_interval(secs => $2)) AT TIME ZONE $1, 'HH24:MI')`,
		zone, d.Seconds()).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func windowIn(from, until, zone string) string {
	return fmt.Sprintf(`{"from":%q,"until":%q,"timeZone":%q}`, from, until, zone)
}

// aroundNow is a window in UTC that holds the database's clock; elsewhere is one that does not open for
// two hours.
func aroundNow(t *testing.T, db *sql.DB) string {
	return windowIn(clockIn(t, db, "UTC", -time.Hour), clockIn(t, db, "UTC", time.Hour), "UTC")
}

func windowAway(t *testing.T, db *sql.DB, opensIn time.Duration) string {
	return windowIn(clockIn(t, db, "UTC", opensIn), clockIn(t, db, "UTC", opensIn+time.Hour), "UTC")
}

// applyWindowOf is the applyWindow member of a plan as it is read; nil when it is null.
func applyWindowOf(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	w, present := doc["applyWindow"]
	if !present {
		t.Fatalf("no applyWindow member in %v", doc)
	}
	if w == nil {
		return nil
	}
	return w.(map[string]any)
}

// A plan a windowed rule approved is no candidate and is not committed while the window is closed,
// with nothing recorded, and says when it will be sent; while the window is open it is both.
func TestRuleWindowGatesCommitment(t *testing.T) {
	t.Parallel()
	const records = `SELECT (SELECT count(*) FROM operation) + (SELECT count(*) FROM machine_event WHERE kind = 'refusal')`
	t.Run("outside", func(t *testing.T) {
		t.Parallel()
		m := newMatchEnv(t, true)
		rule := m.rule(t, "h-approver", "apply-config", m.content, map[string]string{"window": windowAway(t, m.db, 2*time.Hour),
			"expiresInSeconds": "259200"})
		b := m.apply(t)
		m.wantRuled(t, b, rule.ID)
		// The answer to the creation says the same as a read of the plan.
		if b.ApplyWindow == nil || b.ApplyWindow.State != "before" {
			t.Fatalf("the created plan carries its window as %v, want state before", b.ApplyWindow)
		}
		before := count(t, m.db, records)
		ce, err := m.commit(t, b)
		if !errors.Is(err, errApplyOutsideWindow) {
			t.Fatalf("commitment outside the window: %v", err)
		}
		if n := ce.candidates(t); n != 0 {
			t.Errorf("%d candidates outside the window", n)
		}
		if n := count(t, m.db, records) - before; n != 0 {
			t.Fatalf("%d operations and refusal entries outside the window", n)
		}
		doc := ce.readPlan(t, b.ID)
		w := applyWindowOf(t, doc)
		if w == nil || w["state"] != "before" {
			t.Fatalf("the plan reads its window as %v, want state before", w)
		}
		from, _ := time.Parse(time.RFC3339Nano, w["from"].(string))
		until, _ := time.Parse(time.RFC3339Nano, w["until"].(string))
		if now := dbNow(t, m.db); !from.After(now.Add(time.Hour)) || !until.Equal(from.Add(time.Hour)) {
			t.Fatalf("the plan names its window %v to %v at %v", from, until, now)
		}
		if doc["state"] != "approved" || doc["applyStart"] != nil {
			t.Fatalf("plan state %v, applyStart %v", doc["state"], doc["applyStart"])
		}
		ce.wantStep(t, ce.machine, "awaiting-window", ce.pid, "")
	})
	t.Run("inside", func(t *testing.T) {
		t.Parallel()
		m := newMatchEnv(t, true)
		rule := m.rule(t, "h-approver", "apply-config", m.content, map[string]string{"window": aroundNow(t, m.db)})
		b := m.apply(t)
		m.wantRuled(t, b, rule.ID)
		ce, err := m.commit(t, b)
		if err != nil {
			t.Fatalf("commitment inside the window: %v", err)
		}
		if n := ce.candidates(t); n != 0 {
			t.Errorf("%d candidates once the plan is committed", n)
		}
		if n := count(t, m.db, `SELECT count(*) FROM operation WHERE plan = $1`, b.ID); n != 1 {
			t.Fatalf("%d operations of the plan", n)
		}
	})
	t.Run("a candidate while it is open", func(t *testing.T) {
		t.Parallel()
		m := newMatchEnv(t, true)
		rule := m.rule(t, "h-approver", "apply-config", m.content, map[string]string{"window": aroundNow(t, m.db)})
		b := m.apply(t)
		m.wantRuled(t, b, rule.ID)
		ce := &commitEnv{planEnv: m.planEnv, pid: b.ID, a: observer(t, m.env, &fakeExecutor{}, options{})}
		ce.evidence(t, ce.pid, nil)
		if n := ce.candidates(t); n != 1 {
			t.Fatalf("%d candidates inside the window", n)
		}
		w := applyWindowOf(t, ce.readPlan(t, b.ID))
		if w == nil || w["state"] != "open" {
			t.Fatalf("the plan reads its window as %v, want state open", w)
		}
		ce.wantStep(t, ce.machine, "awaiting-dispatch", ce.pid, "")
	})
}

// A plan a windowed rule approved that cannot be sent before it expires, or before its rule ends, is
// left unsent: it stays approved and its window reads closed.
func TestRuleWindowClosedState(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	rule := m.rule(t, "h-approver", "apply-config", m.content, map[string]string{"window": windowAway(t, m.db, 3*time.Hour),
		"expiresInSeconds": "3600"})
	b := m.apply(t)
	m.wantRuled(t, b, rule.ID)
	const records = `SELECT (SELECT count(*) FROM operation) + (SELECT count(*) FROM machine_event WHERE kind = 'refusal')`
	before := count(t, m.db, records)
	ce, err := m.commit(t, b)
	if !errors.Is(err, errApplyOutsideWindow) {
		t.Fatalf("commitment with the window closed for good: %v", err)
	}
	if n := count(t, m.db, records) - before; n != 0 {
		t.Fatalf("%d operations and refusal entries", n)
	}
	doc := ce.readPlan(t, b.ID)
	if w := applyWindowOf(t, doc); w == nil || w["state"] != "closed" {
		t.Fatalf("the plan reads its window as %v, want state closed", w)
	}
	if doc["state"] != "approved" {
		t.Fatalf("plan state %v", doc["state"])
	}
	ce.wantStep(t, ce.machine, "window-closed", ce.pid, "")
}

// A rule with no window, or a null one, means now, as before: its plan is a candidate at once and reads no
// window, and so does the rule.
func TestRuleWithoutWindowSendsAtOnce(t *testing.T) {
	t.Parallel()
	for name, extra := range map[string]map[string]string{"absent": nil, "null": {"window": "null"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMatchEnv(t, true)
			rule := m.rule(t, "h-approver", "apply-config", m.content, extra)
			if rule.Window != nil {
				t.Fatalf("the rule reads window %+v", rule.Window)
			}
			if n := count(t, m.db, `SELECT count(*) FROM approval_rule WHERE window_from IS NULL AND window_until IS NULL AND window_zone IS NULL`); n != 1 {
				t.Fatalf("%d rules with no window", n)
			}
			b := m.apply(t)
			m.wantRuled(t, b, rule.ID)
			ce := &commitEnv{planEnv: m.planEnv, pid: b.ID, a: observer(t, m.env, &fakeExecutor{}, options{})}
			ce.evidence(t, ce.pid, nil)
			if n := ce.candidates(t); n != 1 {
				t.Fatalf("%d candidates of a plan its windowless rule approved", n)
			}
			if applyWindowOf(t, ce.readPlan(t, b.ID)) != nil {
				t.Fatal("the plan of a windowless rule reads a window")
			}
			if _, err := ce.a.commitPlan(t.Context(), ce.pid); err != nil {
				t.Fatalf("commitment: %v", err)
			}
		})
	}
}

// A rule is written with its window, and every read gives it back as written; one without says null.
func TestRuleWindowWrittenAndRead(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	win := windowIn("22:00", "04:30", "Europe/Brussels")
	rec := r.write(r.api, r.human("h-approver"), r.key(), r.body(map[string]string{"operation": `"apply-config"`, "window": win}))
	got := decode[ruleSeen](t, rec, http.StatusCreated)
	want := ruleWindowSeen{From: "22:00", Until: "04:30", TimeZone: "Europe/Brussels"}
	if got.Window == nil || *got.Window != want {
		t.Fatalf("the answer's window %+v, want %+v: %s", got.Window, want, rec.Body)
	}
	if read := r.read(r.api, r.human("h-viewer"), got.ID); read.Window == nil || *read.Window != want {
		t.Fatalf("the read's window %+v", read.Window)
	}
	plain := r.write(r.api, r.human("h-approver"), r.key(), r.body(nil))
	if decode[ruleSeen](t, plain, http.StatusCreated).Window != nil || !strings.Contains(plain.Body.String(), `"window":null`) {
		t.Fatalf("a rule without a window: %s", plain.Body)
	}
	list := decode[listPage[ruleSeen]](t, r.do(r.api, call{method: "GET", path: prefix + "/approval-rules", token: r.human("h-viewer")}), http.StatusOK)
	seen := 0
	for _, it := range list.Items {
		if it.ID == got.ID {
			seen++
			if it.Window == nil || *it.Window != want {
				t.Fatalf("the list's window %+v", it.Window)
			}
		}
	}
	if seen != 1 {
		t.Fatalf("%d listed rules of the windowed one", seen)
	}
	// The window is part of the rule, as written: it can be midnight-crossing, and any time of day.
	for _, w := range []string{windowIn("00:00", "23:59", "UTC"), windowIn("23:59", "00:00", "Asia/Kolkata")} {
		decode[ruleSeen](t, r.write(r.api, r.human("h-approver"), r.key(), r.body(map[string]string{"operation": `"apply-config"`, "window": w})),
			http.StatusCreated)
	}
}

// An invalid window is refused with 422 validation-failed, and nothing is written.
func TestRuleWindowRefusals(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	apply := func(w string) map[string]string { return map[string]string{"operation": `"apply-config"`, "window": w} }
	for name, extra := range map[string]map[string]string{
		"an empty window":               apply(`{}`),
		"no time zone":                  apply(`{"from":"02:00","until":"04:00"}`),
		"no from":                       apply(`{"until":"04:00","timeZone":"UTC"}`),
		"no until":                      apply(`{"from":"02:00","timeZone":"UTC"}`),
		"a null from":                   apply(`{"from":null,"until":"04:00","timeZone":"UTC"}`),
		"a null until":                  apply(`{"from":"02:00","until":null,"timeZone":"UTC"}`),
		"a null time zone":              apply(`{"from":"02:00","until":"04:00","timeZone":null}`),
		"a blank time zone":             apply(windowIn("02:00", "04:00", "")),
		"a blank from":                  apply(windowIn("", "04:00", "UTC")),
		"a time with no leading zero":   apply(windowIn("2:00", "04:00", "UTC")),
		"hour 24":                       apply(windowIn("24:00", "04:00", "UTC")),
		"minute 60":                     apply(windowIn("02:60", "04:00", "UTC")),
		"seconds":                       apply(windowIn("02:00:30", "04:00", "UTC")),
		"a time in words":               apply(windowIn("2am", "4am", "UTC")),
		"a zero length":                 apply(windowIn("02:00", "02:00", "UTC")),
		"an unknown time zone":          apply(windowIn("02:00", "04:00", "Mars/Olympus")),
		"a misspelt time zone":          apply(windowIn("02:00", "04:00", "Europe/Brussles")),
		"a time zone in lower case":     apply(windowIn("02:00", "04:00", "europe/brussels")),
		"an offset for a time zone":     apply(windowIn("02:00", "04:00", "UTC+1")),
		"a window that is a string":     apply(`"nightly"`),
		"a window that is a list":       apply(`[]`),
		"a window on an adopt rule":     {"operation": `"adopt"`, "window": windowIn("02:00", "04:00", "UTC")},
		"a window of numbers":           apply(`{"from":200,"until":400,"timeZone":"UTC"}`),
		"a time zone that is a number":  apply(`{"from":"02:00","until":"04:00","timeZone":1}`),
		"a time zone of the wrong case": apply(windowIn("02:00", "04:00", "Utc")),
	} {
		// A member of the wrong JSON type is a malformed request, as everywhere else; every other
		// invalid window is a validation failure that names what is wrong.
		want := "validation-failed"
		switch name {
		case "a window that is a string", "a window that is a list", "a window of numbers", "a time zone that is a number":
			want = "invalid-request"
		}
		got, doc := problem(t, r.write(r.api, r.human("h-approver"), r.key(), r.body(extra)))
		if got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
		if detail := fmt.Sprint(doc["detail"]); want == "validation-failed" && !strings.Contains(detail, "window") {
			t.Errorf("%s: the answer does not name the window: %q", name, detail)
		}
	}
	if n := count(t, r.db, `SELECT count(*) FROM approval_rule`); n != 0 {
		t.Fatalf("%d rules written by refused requests", n)
	}
}

// rule_window gives the occurrence of a daily window that is open at t, else the next to open, judged on
// the wall clock of its zone: the two clock changes of Europe/Brussels, a window across midnight, a zone
// with a half hour offset, and the instant a window closes (which is closed).
func TestRuleWindowOccurrences(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		name, zone, from, until string
		t                       string
		opens, closes           string // UTC; "" for no occurrence
	}{
		{"across the spring change, before", "Europe/Brussels", "01:00", "05:00", "2027-03-27 12:00", "2027-03-28 00:00", "2027-03-28 03:00"},
		{"across the spring change, inside", "Europe/Brussels", "01:00", "05:00", "2027-03-28 00:30", "2027-03-28 00:00", "2027-03-28 03:00"},
		{"the day after the spring change", "Europe/Brussels", "01:00", "05:00", "2027-03-28 12:00", "2027-03-28 23:00", "2027-03-29 03:00"},
		{"a window inside the skipped hour is shifted", "Europe/Brussels", "02:30", "02:45", "2027-03-27 23:00", "2027-03-28 01:30", "2027-03-28 01:45"},
		{"a window that ends in the skipped hour is skipped that day", "Europe/Brussels", "02:30", "03:00", "2027-03-27 23:00", "2027-03-29 00:30", "2027-03-29 01:00"},
		{"the day before the skipped one, after that day's window closed", "Europe/Brussels", "02:30", "03:00", "2027-03-27 12:00", "2027-03-29 00:30", "2027-03-29 01:00"},
		{"across the autumn change", "Europe/Brussels", "01:30", "03:30", "2026-10-24 12:00", "2026-10-24 23:30", "2026-10-25 02:30"},
		{"a window inside the repeated hour is read at the offset after the change", "Europe/Brussels", "02:30", "02:45", "2026-10-24 23:00", "2026-10-25 01:30", "2026-10-25 01:45"},
		{"across midnight, inside", "Europe/Brussels", "22:00", "04:00", "2027-01-10 01:00", "2027-01-09 21:00", "2027-01-10 03:00"},
		{"across midnight, the instant it closes", "Europe/Brussels", "22:00", "04:00", "2027-01-10 03:00", "2027-01-10 21:00", "2027-01-11 03:00"},
		{"a zone of a half hour offset", "Asia/Kolkata", "02:00", "04:00", "2027-01-10 00:00", "2027-01-10 20:30", "2027-01-10 22:30"},
		{"the instant it opens", "UTC", "02:00", "04:00", "2027-01-10 02:00", "2027-01-10 02:00", "2027-01-10 04:00"},
		{"a minute before it opens", "UTC", "02:00", "04:00", "2027-01-10 01:59", "2027-01-10 02:00", "2027-01-10 04:00"},
	} {
		var opens, closes time.Time
		err := r.db.QueryRow(`SELECT opens, closes FROM rule_window($1::timestamptz, $2, $3::time, $4::time)`, at(c.t), c.zone, c.from, c.until).
			Scan(&opens, &closes)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !opens.Equal(at(c.opens)) || !closes.Equal(at(c.closes)) {
			t.Errorf("%s: %s to %s, want %s to %s", c.name, opens.UTC().Format("2006-01-02 15:04"), closes.UTC().Format("2006-01-02 15:04"),
				c.opens, c.closes)
		}
	}
}

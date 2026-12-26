package api

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/talos"
)

// splitRule is the one entry of the list these tests move from the import base into a fragment. Talos
// appends lists on a merge, so a base that still holds it beside the fragment composes it twice.
const splitRule = "BWSYNTH-rule"

const splitPath = "doc[0]/machine/udev"

// splitEnv is a machine adopted from an import base that holds a list.
type splitEnv struct {
	*buildEnv
	first    string // the adopted release
	root     string // its import base
	text     string // the configuration it was imported from
	compiled []byte // the configuration of the last release built
}

func newSplitEnv(t *testing.T) *splitEnv {
	t.Helper()
	s := &splitEnv{buildEnv: newBuildEnv(t)}
	text := generatedConfig(t, "1.37.1")
	with := strings.Replace(text, "\nmachine:\n", "\nmachine:\n    udev:\n        rules:\n            - "+splitRule+"\n", 1)
	if with == text || strings.Contains(text, "udev") {
		t.Fatal("the generated configuration has no machine mapping, or holds the list already")
	}
	s.ibr = s.importBase(s.machine, with)
	s.root, s.text = s.ibr, with
	s.held.onEncrypt = func(b []byte) { s.compiled = slices.Clone(b) }
	s.emptyAssignment()
	rel, digest := s.published()
	s.first = rel
	s.adopted(rel, digest)
	if n := s.rules(); n != 1 {
		t.Fatalf("control: the adopted release holds the rule %d times", n)
	}
	return s
}

// rules is how often the last release built holds the rule.
func (s *splitEnv) rules() int { return strings.Count(string(s.compiled), splitRule) }

// thin makes the draft's import base of the machine one derived from root without the paths.
func (s *splitEnv) thin(root string, paths ...string) string {
	s.t.Helper()
	tx, err := s.db.Begin()
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var document string
	if err := tx.QueryRow(`SELECT document FROM import_base_revision WHERE id = $1`, root).Scan(&document); err != nil {
		s.t.Fatal(err)
	}
	decl, role, err := importBaseDeclarations(s.t.Context(), tx, root)
	if err != nil {
		s.t.Fatal(err)
	}
	thinned, err := ingest.Thin([]byte(document), decl, paths)
	if err != nil {
		s.t.Fatal(err)
	}
	q := &request{}
	q.principal.ID = s.seed
	rev, err := writeThinned(s.t.Context(), tx, q, lockedDraft{id: s.draft, cluster: s.cluster}, s.machine, root, role, thinned)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		s.t.Fatal(err)
	}
	return rev
}

// assign makes the draft's assignment of the machine one that selects the named cluster fragments.
func (s *splitEnv) assign(names ...string) {
	s.t.Helper()
	s.entry("assignment", "", s.assignmentRevision(s.machine, "cluster", names...))
	mustExec(s.t, s.db, `UPDATE draft_source_entry SET base = (SELECT head_revision FROM assignment WHERE machine = $2)
		WHERE draft = $1 AND kind = 'assignment'`, s.draft, s.machine)
}

// base is the import base a release records for the machine.
func (s *splitEnv) base(release string) string {
	s.t.Helper()
	var v string
	if err := s.db.QueryRow(`SELECT import_base_revision FROM release_machine WHERE release = $1 AND machine = $2`, release, s.machine).Scan(&v); err != nil {
		s.t.Fatal(err)
	}
	return v
}

// state moves the machine's state as an apply or an adoption record does: column is desired or applied_release.
func (s *splitEnv) state(column, release string) {
	s.t.Helper()
	mustExec(s.t, s.db, `UPDATE machine_state SET `+column+` = $2 WHERE machine = $1`, s.machine, release)
}

// imported publishes another configuration of the machine, as an import does, and returns its release and import base.
func (s *splitEnv) imported(k string) (release, base string) {
	s.t.Helper()
	release = s.republish(k, func() { base = s.importBase(s.machine, s.text+"# BWSYNTH another\n") })
	return release, base
}

// split publishes the split: the list leaves the import base and a fragment carries it.
func (s *splitEnv) split() (release, thinned string) {
	s.t.Helper()
	release = s.republish("k-split-0123456789abcdef", func() {
		thinned = s.thin(s.root, splitPath)
		s.fragment("udev", "cluster", "machine:\n  udev:\n    rules:\n      - "+splitRule+"\n")
		s.assign("udev")
	})
	if n := s.rules(); n != 1 {
		s.t.Fatalf("control: the split's own release holds the rule %d times", n)
	}
	return release, thinned
}

// another publishes a change that has nothing to do with the split.
func (s *splitEnv) another() string {
	s.t.Helper()
	return s.republish("k-another-0123456789abcd", func() {
		s.fragment("note", "cluster", "machine:\n  sysctls:\n    vm.max_map_count: \"262144\"\n")
		s.assign("udev", "note")
	})
}

// A published split counts for the next publication though nothing applied it (ginsys/bronzeward#1687): the
// list it moved into a fragment is composed once, the comparison with the Applied release names the second
// change alone, and the machine still waits.
func TestUnappliedSplitSurvivesTheNextPublication(t *testing.T) {
	t.Parallel()
	t.Run("applied", func(t *testing.T) { // the control: an applied split is the Applied release's base
		t.Parallel()
		s := newSplitEnv(t)
		rel, thinned := s.split()
		s.state("applied_release", rel)
		if next := s.another(); s.rules() != 1 || s.base(next) != thinned {
			t.Fatalf("the next release holds the rule %d times, want 1", s.rules())
		}
	})
	t.Run("not applied", func(t *testing.T) {
		t.Parallel()
		s := newSplitEnv(t)
		s.readableBase(s.root)
		_, thinned := s.split()
		next := s.another()
		if n, base := s.rules(), s.base(next); n != 1 || base != thinned {
			t.Fatalf("the next release holds the rule %d times, want 1; its import base is the split's %v, the adopted one %v",
				n, base == thinned, base == s.root)
		}
		code, got, raw := s.equivalence(s.human("h-author"), next)
		if code != http.StatusOK || got.Verdict != "not-same" || !reflect.DeepEqual(got.Differences, []differenceBody{{Path: "/machine/sysctls"}}) {
			t.Fatalf("the comparison with the Applied release: %d %s", code, raw)
		}
		if m := s.machineRead(); !m.PendingConvergence {
			t.Fatal("the machine does not read pending")
		}
	})
}

// PA §3.2: the import base of a publication whose draft carries none, as Applied and Desired move.
func TestImportBaseInUse(t *testing.T) {
	t.Parallel()
	s := newSplitEnv(t)
	n := 0
	want := func(base, state string) {
		t.Helper()
		n++
		if got := s.base(s.republish(fmt.Sprintf("k-base-%d-0123456789abcd", n), func() {})); got != base {
			t.Fatalf("%s: the release's import base is %s, want %s", state, got, base)
		}
	}
	want(s.root, "no split")
	other, otherBase := s.imported("k-imported-0123456789ab")
	if s.base(other) != otherBase {
		t.Fatal("control: the import's release is not on its own import base")
	}
	want(s.root, "Desired on an import base nothing adopted")
	_, thinned := s.split()
	want(thinned, "a split nothing applied")
	want(thinned, "the release after it")
	var second string
	s.republish("k-second-split-012345678", func() { second = s.thin(s.root, splitPath) })
	if second == thinned {
		t.Fatal("control: the second split is the first")
	}
	want(second, "a second split")
	s.imported("k-import-over-0123456789") // published over the split and not adopted: Desired names no split any more
	want(s.root, "a split, then a published import")
	s.republish("k-third-split-0123456789", func() { second = s.thin(s.root, splitPath) })
	want(second, "control: a third split")
	s.state("applied_release", other) // the import's apply completes: the splits are of a base no longer applied
	want(otherBase, "a split, then an apply of another configuration")
	s.state("applied_release", s.first)
	s.republish("k-split-again-0123456789", func() { second = s.thin(s.root, splitPath) })
	want(second, "control: a split again")
	s.state("applied_release", other) // the adoption record sets both
	s.state("desired", other)
	want(otherBase, "a split, then an adoption of another configuration")
}

// PA §4.2: a change of Applied or Desired between the snapshot and the commit that changes the import base in
// use is refused, never lost.
func TestImportBaseInUseMovesBeforeTheCommit(t *testing.T) {
	t.Parallel()
	for _, column := range []string{"", "desired", "applied_release"} {
		t.Run("moved "+column, func(t *testing.T) {
			t.Parallel()
			s := newSplitEnv(t)
			rel, thinned := s.split()
			s.state("desired", s.first)
			if ref := s.drafted("k-race-0123456789abcdef", func() {}); ref != nil {
				t.Fatal(ref, ref.extra)
			}
			if column == "" { // the control
				if rel, ref := s.commit(); ref != nil || s.base(rel) != s.root {
					t.Fatalf("nothing moved: %v", ref)
				}
				return
			}
			s.state(column, rel)
			wantConflicts(t, s.refused(http.StatusConflict, "stale-input"), map[string]any{"machine": s.machine, "expected": s.root, "actual": thinned})
		})
	}
}

// PA §3.2.2 "Taking effect": a release that inherits a split reads pending for its import base alone, with the
// Applied digest its own. The control is an ordinary release, on the Applied import base.
func TestInheritedSplitIsPending(t *testing.T) {
	t.Parallel()
	s := newSplitEnv(t)
	_, thinned := s.split()
	pending := func(rel string) bool {
		t.Helper()
		mustExec(t, s.db, `UPDATE machine_state SET applied_digest = (SELECT configuration_digest FROM release_machine
			WHERE release = $2 AND machine = $1) WHERE machine = $1`, s.machine, rel)
		return s.machineRead().PendingConvergence
	}
	inherits := s.republish("k-inherits-0123456789abc", func() {})
	if s.base(inherits) != thinned || !pending(inherits) {
		t.Fatal("a release that inherits the split, of the Applied digest, does not read pending")
	}
	s.state("desired", s.first)
	if pending(s.republish("k-ordinary-0123456789abc", func() {})) {
		t.Fatal("control: an ordinary release of the Applied digest reads pending")
	}
}

// approved is an approved apply of the release to the machine, with its evidence, not yet committed.
func (s *splitEnv) approved(release string) *commitEnv {
	s.t.Helper()
	ce := &commitEnv{planEnv: &planEnv{draftEnv: s.draftEnv}, a: observer(s.t, s.env, &fakeExecutor{}, options{})}
	ce.pid = decode[planBody](s.t, ce.plan(ce.robot, "k-apply-split-0123456789", applyBody(release, s.machine, "")), http.StatusCreated).ID
	ce.ready(s.t)
	return ce
}

// PA §3.2.2 "While an apply runs", §4.2: in each state that holds the machine, a draft that thins its import base
// is not published, though it changes no assignment, and stays open. Once the apply has ended it publishes, or is
// refused as stale where the apply made the split the applied configuration.
func TestSplitWaitsForARunningApply(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"committed", "sending", "verifying", "unresolved"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			s := newSplitEnv(t)
			split, _ := s.split()
			ae := &attemptEnv{commitEnv: s.approved(split)}
			op, err := ae.a.commitPlan(t.Context(), ae.pid)
			if err != nil {
				t.Fatal(err)
			}
			ae.op = op.Operation
			set := func(to, problem string) {
				mustExec(t, s.db, `UPDATE operation SET state = $2, error = nullif($3, '')::jsonb WHERE id = $1`, op.Operation, to, problem)
			}
			var sent attempted
			if state == "unresolved" { // after an answered attempt
				ae.reach(t, "verifying")
				set(state, "")
			} else {
				sent = ae.reach(t, state)
			}
			if got, _, _ := ae.state(t); got != state {
				t.Fatalf("control: the apply is %s", got)
			}
			s.republish("k-ordinary-0123456789abc", func() {}) // the control: a draft with no import base of the machine
			if ref := s.drafted("k-held-0123456789abcdefg", func() { s.thin(s.root, splitPath) }); ref != nil {
				t.Fatal(ref, ref.extra)
			}
			ref := s.refused(http.StatusConflict, "scope-busy")
			if ref.extra["scope"] != s.machine || ref.extra["operation"] != op.Operation || !strings.Contains(ref.detail, "Wait until it has ended, then publish again. If that apply changed the applied imported configuration, publishing is refused,") {
				t.Fatalf("refusal %q %v", ref.detail, ref.extra)
			}
			if n := s.count(`SELECT count(*) FROM draft WHERE id = $1 AND state = 'open' AND revision = 1`, s.draft); n != 1 {
				t.Fatal("the refused draft is not open as it was")
			}
			switch state {
			case "committed": // nothing was sent
				set("unresolved", "")
				set("cancelled", "")
			case "sending":
				if _, err := ae.a.recordResponse(t.Context(), sent.Attempt, answer(talos.ClassAccepted)); err != nil {
					t.Fatal(err)
				}
				fallthrough
			default:
				set("failed", "{}")
			}
			s.publishing()
			s.state("applied_release", split) // as the split's own apply does when it succeeds
			if _, ref := s.build(); ref == nil || ref.code != "stale-input" {
				t.Fatalf("the split is applied: %v; want stale-input", ref)
			}
			s.state("applied_release", s.first) // the apply ended without a change
			if s.unit, ref = s.build(); ref != nil {
				t.Fatal(ref, ref.extra)
			}
			if _, ref := s.commit(); ref != nil || s.rules() != 1 {
				t.Fatalf("the apply has ended: %v; the release holds the rule %d times", ref, s.rules())
			}
		})
	}
}

// PA §3.2.2 "While an apply runs": an apply that has not started when another split is published never starts,
// because its plan binds the first split's release as the Desired one. The control is the same plan with nothing
// published.
func TestSplitStopsAnApplyThatHasNotStarted(t *testing.T) {
	t.Parallel()
	for name, another := range map[string]bool{"the control": false, "another split": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSplitEnv(t)
			split, _ := s.split()
			ce := s.approved(split)
			if another {
				s.republish("k-second-0123456789abcde", func() { s.thin(s.root, splitPath) })
			}
			_, err := ce.a.commitPlan(t.Context(), ce.pid)
			if !another {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "the machine's Desired release changed") {
				t.Fatalf("the plan of the first split: %v", err)
			}
		})
	}
}

// PA §10.3.3 condition 7: once a release on another import base was published over the applied one, no standing rule
// approves an apply, though the release is on the Applied import base again: the settings a split moved can be in
// neither. A person's apply ends that. The control is an ordinary next release.
func TestNoRuleApprovesAnApplyPastAnotherImportBase(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		applied, imported bool // the split is applied; an import that selects none of its fragments is published over it
		stepped           bool // the clock steps back after the split is published
		rules             int  // how often the next release holds the split's list
		state             string
	}{
		"the control":                        {applied: true, rules: 1, state: "approved"},
		"an import over an applied split":    {applied: true, imported: true, rules: 0, state: "proposed"},
		"an import over a split not applied": {imported: true, rules: 1, state: "proposed"},
		"the clock stepped back in between":  {applied: true, imported: true, stepped: true, rules: 0, state: "proposed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSplitEnv(t)
			var note, udev string
			split := s.republish("k-split-0123456789abcdef", func() {
				s.thin(s.root, splitPath)
				udev = s.fragment("udev", "cluster", "machine:\n  udev:\n    rules:\n      - "+splitRule+"\n")
				note = s.fragment("note", "cluster", "machine:\n  sysctls:\n    vm.max_map_count: \"262144\"\n")
				s.assign("udev", "note")
			})
			applied := func(release string) { // as a succeeded apply records it (settle.go)
				t.Helper()
				mustExec(t, s.db, `UPDATE machine_state SET applied_release = $2, applied_source = 'operation', revision = revision + 1,
					baseline_revision = COALESCE(baseline_revision, 0) + 1, applied_digest = (SELECT configuration_digest FROM release_machine
						WHERE release = $2 AND machine = $1) WHERE machine = $1`, s.machine, release)
			}
			if c.applied {
				applied(split)
			}
			if c.stepped {
				s.ahead(split)
			}
			if c.imported {
				s.republish("k-import-0123456789abcde", func() { s.importBase(s.machine, s.text+"# BWSYNTH another\n"); s.assign("note") })
			}
			rules := &ruleEnv{draftEnv: s.draftEnv}
			rules.rule("h-approver", map[string]string{"operation": `"apply-config"`, "content": `["` + note + `","` + udev + `"]`})
			planned := func(k string) (release, state string) {
				t.Helper()
				release = s.republish(k, func() {})
				if n := s.rules(); n != c.rules {
					t.Fatalf("the release holds the rule %d times, want %d", n, c.rules)
				}
				for _, table := range []string{"import_base_revision", "release_machine"} { // the generated configuration is a control plane's
					mustExec(t, s.db, `ALTER TABLE `+table+` DISABLE TRIGGER immutable_rows`)
					mustExec(t, s.db, `UPDATE `+table+` SET machine_role = 'worker' WHERE machine = $1`, s.machine)
					mustExec(t, s.db, `ALTER TABLE `+table+` ENABLE TRIGGER immutable_rows`)
				}
				return release, decode[planBody](t, s.plan(s.robot, k+"-plan", applyBody(release, s.machine, "")), http.StatusCreated).State
			}
			next, state := planned("k-next-0123456789abcdefg")
			if state != c.state {
				t.Fatalf("the next release's plan is %s, want %s", state, c.state)
			}
			applied(next) // a person approved it
			if _, state := planned("k-later-0123456789abcdef"); state != "approved" {
				t.Fatalf("after that apply the plan is %s, want approved by the rule", state)
			}
		})
	}
}

// ahead gives a release a time in the future, as if the clock stepped back since.
func (s *splitEnv) ahead(release string) {
	s.t.Helper()
	mustExec(s.t, s.db, `ALTER TABLE release DISABLE TRIGGER immutable_rows`)
	mustExec(s.t, s.db, `UPDATE release SET published_at = published_at + interval '5 minutes' WHERE id = $1`, release)
	mustExec(s.t, s.db, `ALTER TABLE release ENABLE TRIGGER immutable_rows`)
}

// The rule match compares releases by the time they were published: a publication that started first and waited for
// the machines' locks has the later time (PA §5 rule 4).
func TestReleaseTimeIsReadAfterTheMachineLocks(t *testing.T) {
	t.Parallel()
	s := newSplitEnv(t)
	if ref := s.drafted("k-waits-0123456789abcdef", func() { s.importBase(s.machine, s.text+"# BWSYNTH another\n") }); ref != nil {
		t.Fatal(ref, ref.extra)
	}
	lock, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Rollback() })
	var holder int
	if err := lock.QueryRow(`SELECT pg_backend_pid() FROM machine_state WHERE machine = $1 FOR UPDATE`, s.machine).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	var rel string
	var ref *refusal
	done := make(chan struct{})
	go func() {
		defer close(done)
		rel, ref, err = s.a.publishCommit(t.Context(), s.job, s.unit)
	}()
	waitBlockedBy(t, s.db, holder)
	var waited time.Time // another release's time, published before the lock is free
	if err := lock.QueryRow(`SELECT clock_timestamp()`).Scan(&waited); err != nil {
		t.Fatal(err)
	}
	if err := lock.Commit(); err != nil {
		t.Fatal(err)
	}
	<-done
	if err != nil || ref != nil {
		t.Fatal(err, ref)
	}
	if count(t, s.db, `SELECT count(*) FROM release WHERE id = $1 AND published_at > $2`, rel, waited) != 1 {
		t.Fatal("the release that became Desired last has the earlier time")
	}
	if count(t, s.db, `SELECT count(*) FROM operation_event e JOIN release r ON r.operation = e.operation
		WHERE r.id = $1 AND e.entry->>'type' = 'succeeded' AND e.at > r.published_at`, rel) != 1 {
		t.Fatal("the publication succeeded before its release was published")
	}
	s.ahead(rel)
	next := s.republish("k-stepped-0123456789abcd", func() {})
	if count(t, s.db, `SELECT count(*) FROM release a, release b WHERE a.id = $1 AND b.id = $2 AND b.published_at > a.published_at`, rel, next) != 1 {
		t.Fatal("after the clock stepped back, the next release has the earlier time")
	}
}

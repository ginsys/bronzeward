package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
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

// thin makes the draft's import base of the machine one derived from root without the paths; with none, the
// copy that undoes a split.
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
	thinned, err := ingest.Stored(document, decl)
	if len(paths) > 0 {
		thinned, err = ingest.Thin([]byte(document), decl, paths)
	}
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

// PA §3.2.2 "Undoing": a thinning of no place publishes on the Applied import base again, so the machine reads
// as an ordinary later release with the same sources would, which is the control; and the release after it
// holds no split either.
func TestUndoneSplitReadsAsAnOrdinaryRelease(t *testing.T) {
	t.Parallel()
	s := newSplitEnv(t)
	s.readableBase(s.root)
	reads := func() [3]bool {
		m := s.machineRead()
		return [3]bool{m.PendingConvergence, m.FormOnly, m.ContentEqual}
	}
	s.republish("k-ordinary-0123456789abc", func() { s.assign() })
	ordinary := reads()
	if ordinary != [3]bool{true, true, false} {
		t.Fatalf("control: the ordinary release reads %v, want pending in form only", ordinary)
	}
	s.split()
	if split := reads(); split != [3]bool{true, false, false} {
		t.Fatalf("control: the split reads %v", split)
	}
	undone := s.republish("k-undo-0123456789abcdefg", func() { s.thin(s.root); s.assign() })
	if n := s.rules(); n != 1 || s.base(undone) != s.root {
		t.Fatalf("the undone release holds the rule %d times, on the applied import base: %v", n, s.base(undone) == s.root)
	}
	if got := reads(); got != ordinary {
		t.Fatalf("the undone machine reads %v, the ordinary release %v", got, ordinary)
	}
	if code, got, raw := s.equivalence(s.human("h-author"), undone); code != http.StatusOK || got.Verdict != "same" {
		t.Fatalf("the undone release against the Applied one: %d %s", code, raw)
	}
	if next := s.republish("k-after-0123456789abcdef", func() {}); s.base(next) != s.root {
		t.Fatal("the release after the undo is not on the applied import base")
	}
}

// PA §3.2.2 "Taking effect": a release that inherits a split reads pending for its import base alone, with the
// Applied digest its own. The control is the undone split, whose release is on the Applied import base.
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
	if pending(s.republish("k-undo-0123456789abcdefg", func() { s.thin(s.root); s.assign() })) {
		t.Fatal("control: the undone release of the Applied digest reads pending")
	}
}

// PA §3.2.2 "Publication": an undo holds only while the configuration it was made from is the one applied, as a
// thinning does, though its document is its parent's.
func TestUndoneSplitIsStaleWhenAppliedMoved(t *testing.T) {
	t.Parallel()
	s := newSplitEnv(t)
	other, otherBase := s.imported("k-imported-0123456789ab")
	conflict := map[string]any{"machine": s.machine, "parent": s.root, "root": otherBase}
	if ref := s.drafted("k-undo-commit-0123456789", func() { s.thin(s.root) }); ref != nil {
		t.Fatal(ref, ref.extra)
	}
	s.state("applied_release", other)
	wantConflicts(t, s.refused(http.StatusConflict, "stale-input"), conflict)
	s.state("applied_release", s.first)
	ref := s.drafted("k-undo-snapshot-01234567", func() { s.thin(s.root); s.state("applied_release", other) })
	if ref == nil || ref.status != http.StatusConflict || ref.code != "stale-input" {
		t.Fatalf("the snapshot: %v", ref)
	}
	wantConflicts(t, ref, conflict)
}

// approved is an approved apply of the release to the machine, with its evidence, not yet committed.
func (s *splitEnv) approved(release string) *commitEnv {
	s.t.Helper()
	ce := &commitEnv{planEnv: &planEnv{draftEnv: s.draftEnv}, a: observer(s.t, s.env, &fakeExecutor{}, options{})}
	ce.pid = decode[planBody](s.t, ce.plan(ce.robot, "k-apply-split-0123456789", applyBody(release, s.machine, "")), http.StatusCreated).ID
	ce.ready(s.t)
	return ce
}

// PA §3.2.2 "Undoing", §4.2: while an apply runs on the machine, a draft that thins its import base or undoes a
// split is not published, though it changes no assignment: the apply's end would put the split under a release
// that no longer has its fragments. The draft stays open. Once the apply has ended it publishes, or, where the
// apply made the split the applied configuration, is refused as stale.
func TestSplitWaitsForARunningApply(t *testing.T) {
	t.Parallel()
	for name, remove := range map[string][]string{"an undo": nil, "a second split": {splitPath}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSplitEnv(t)
			split, _ := s.split()
			ce := s.approved(split)
			op, err := ce.a.commitPlan(t.Context(), ce.pid)
			if err != nil {
				t.Fatal(err)
			}
			s.republish("k-ordinary-0123456789abc", func() {}) // the control: a draft with no import base of the machine
			if ref := s.drafted("k-held-0123456789abcdefg", func() {
				s.thin(s.root, remove...)
				s.fragment("udev", "cluster", "machine:\n  sysctls:\n    vm.max_map_count: \"262144\"\n")
			}); ref != nil {
				t.Fatal(ref, ref.extra)
			}
			ref := s.refused(http.StatusConflict, "scope-busy")
			if ref.extra["scope"] != s.machine || ref.extra["operation"] != op.Operation || !strings.Contains(ref.detail, "Wait until it has ended, then publish again. If that apply changed the applied imported configuration, publishing is refused,") {
				t.Fatalf("refusal %q %v", ref.detail, ref.extra)
			}
			if n := s.count(`SELECT count(*) FROM draft WHERE id = $1 AND state = 'open' AND revision = 1`, s.draft); n != 1 {
				t.Fatal("the refused draft is not open as it was")
			}
			again := func() (ref *refusal) { // the same draft, published again
				s.publishing()
				s.unit, ref = s.build()
				return ref
			}
			mustExec(t, s.db, `UPDATE operation SET state = 'unresolved' WHERE id = $1`, op.Operation)
			if ref := again(); ref != nil {
				t.Fatal(ref, ref.extra)
			}
			s.refused(http.StatusConflict, "scope-busy")
			mustExec(t, s.db, `UPDATE operation SET state = 'cancelled' WHERE id = $1`, op.Operation)
			s.state("applied_release", split)                            // as the split's own apply does when it succeeds
			if ref := again(); ref == nil || ref.code != "stale-input" { // its publication stays running, so the next build is of it
				t.Fatalf("the split is applied: %v; want stale-input", ref)
			}
			s.state("applied_release", s.first) // the apply ended without a change
			var none *refusal
			if s.unit, none = s.build(); none != nil {
				t.Fatal(none, none.extra)
			}
			if _, ref := s.commit(); ref != nil {
				t.Fatalf("the apply has ended: %v %v", ref, ref.extra)
			}
		})
	}
}

// PA §3.2.2 "Undoing": an apply that has not started when an undo is published never starts, because its plan
// binds the split's release as the Desired one. The control is the same plan with nothing published.
func TestUndoneSplitStopsAnApplyThatHasNotStarted(t *testing.T) {
	t.Parallel()
	for name, undo := range map[string]bool{"the control": false, "an undo": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSplitEnv(t)
			split, _ := s.split()
			ce := s.approved(split)
			if undo {
				s.republish("k-undo-0123456789abcdefg", func() { s.thin(s.root) })
			}
			_, err := ce.a.commitPlan(t.Context(), ce.pid)
			if !undo {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "the machine's Desired release changed") {
				t.Fatalf("the plan of the undone split: %v", err)
			}
		})
	}
}

// thinPlaces writes the draft's thinning through the route, as the warden does; with no place, the undo.
func (s *splitEnv) thinPlaces(k string, places ...string) *httptest.ResponseRecorder {
	s.t.Helper()
	body, err := json.Marshal(map[string][]string{"remove": append([]string{}, places...)})
	if err != nil {
		s.t.Fatal(err)
	}
	return s.do(s.api, call{method: "PUT", path: prefix + "/drafts/" + s.draft + "/import-bases/" + s.machine, token: s.human("h-approver"),
		key: k, ifMatch: s.draftTag(), body: string(body)})
}

func (s *splitEnv) draftTag() string {
	s.t.Helper()
	return s.do(s.api, call{method: "GET", path: prefix + "/drafts/" + s.draft, token: s.human("h-author")}).Header().Get("ETag")
}

// publish publishes the draft as it is; a refused publication is over, so that the draft can change again.
func (s *splitEnv) publish() *refusal {
	s.t.Helper()
	s.publishing()
	u, ref := s.build()
	if ref == nil {
		s.unit = u
		_, ref = s.commit()
	}
	if ref != nil {
		mustExec(s.t, s.db, `UPDATE operation SET state = 'failed', error = '{}', owner = NULL, owner_epoch = NULL, lease_until = NULL
			WHERE id = $1 AND state = 'running'`, s.job.op)
	}
	return ref
}

// PA §3.2.2 "Undoing": the undo in every state of the machine, by a person who follows the texts. Where the undo
// is written, they take back the fragments of the splits that are not applied and publish, waiting for an apply
// that runs; where it is refused, they leave the fragments and discard the draft. Each setting that a split moved
// is then in the machine's next release once.
func TestUndoInEachMachineState(t *testing.T) {
	t.Parallel()
	const (
		quota      = "diskQuotaSupport: true"
		quotaPath  = "doc[0]/machine/features"
		quotaShare = "machine:\n  features:\n    diskQuotaSupport: true\n"
		ruleShare  = "machine:\n  udev:\n    rules:\n      - " + splitRule + "\n"
		plain      = "machine:\n  sysctls:\n    vm.max_map_count: \"262144\"\n"
	)
	// The first split moves the rule into the fragment udev, the second the quota into the fragment quota.
	first := func(s *splitEnv) string {
		rel, _ := s.split()
		return rel
	}
	second := func(s *splitEnv, root string, paths ...string) {
		s.republish("k-second-0123456789abcde", func() {
			s.thin(root, paths...)
			s.fragment("quota", "cluster", quotaShare)
			s.assign("udev", "quota")
		})
	}
	set := func(s *splitEnv, op, state string) {
		mustExec(s.t, s.db, `UPDATE operation SET state = $2, result = CASE WHEN $2 = 'completed' THEN '{}'::jsonb END,
			error = CASE WHEN $2 = 'failed' THEN '{}'::jsonb END WHERE id = $1`, op, state)
	}
	apply := func(s *splitEnv, release string, states ...string) string {
		mustExec(s.t, s.db, `ALTER TABLE operation DISABLE TRIGGER attempted`) // no node was sent anything
		ce := s.approved(release)
		op, err := ce.a.commitPlan(s.t.Context(), ce.pid)
		if err != nil {
			s.t.Fatal(err)
		}
		for _, state := range states {
			set(s, op.Operation, state)
		}
		return op.Operation
	}
	type row struct {
		name    string
		reach   func(*splitEnv) (op string) // op is the apply that still runs
		written bool
		back    []string // the fragments the person takes back
		ends    string   // how the running apply ends
	}
	rows := []row{
		{name: "no split", reach: func(*splitEnv) string { return "" }},
		{name: "a split published", written: true, back: []string{"udev"}, reach: func(s *splitEnv) string { first(s); return "" }},
		{name: "two splits published", written: true, back: []string{"udev", "quota"}, reach: func(s *splitEnv) string {
			first(s)
			second(s, s.root, splitPath, quotaPath)
			return ""
		}},
		{name: "the split applied", reach: func(s *splitEnv) string {
			s.state("applied_release", first(s))
			return ""
		}},
		{name: "a split applied and a second one published", written: true, back: []string{"quota"}, reach: func(s *splitEnv) string {
			rel, thinned := s.split()
			s.state("applied_release", rel)
			second(s, thinned, quotaPath)
			return ""
		}},
		{name: "the split undone", reach: func(s *splitEnv) string {
			first(s)
			s.republish("k-undone-0123456789abcde", func() { s.thin(s.root); s.fragment("udev", "cluster", plain) })
			return ""
		}},
		{name: "an import published and not applied", reach: func(s *splitEnv) string { s.imported("k-import-0123456789abcde"); return "" }},
		{name: "another import adopted", reach: func(s *splitEnv) string {
			rel, base := s.imported("k-import-0123456789abcde")
			s.readableBase(base)
			s.state("applied_release", rel)
			return ""
		}},
		{name: "the apply cancelled", written: true, back: []string{"udev"}, reach: func(s *splitEnv) string {
			apply(s, first(s), "unresolved", "cancelled")
			return ""
		}},
		{name: "the apply failed", written: true, back: []string{"udev"}, reach: func(s *splitEnv) string {
			apply(s, first(s), "sending", "verifying", "failed")
			return ""
		}},
	}
	for _, states := range [][]string{{"committed"}, {"committed", "sending"}, {"committed", "sending", "verifying"}, {"committed", "unresolved"}} {
		for _, ends := range []string{"failed", "completed"} {
			rows = append(rows, row{name: "the apply " + states[len(states)-1] + ", then " + ends, written: true, back: []string{"udev"}, ends: ends,
				reach: func(s *splitEnv) string { return apply(s, first(s), states[1:]...) }})
		}
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			s := newSplitEnv(t)
			s.readableBase(s.root)
			op := r.reach(s)
			s.draft = s.secondDraft("k-undo-draft-0123456789a")
			refused := func(k string) { // the undo is refused: leave the fragments, discard the draft
				t.Helper()
				p := wantProblem(t, s.thinPlaces(k), http.StatusConflict, "conflict")
				if p["rule"] != "no-split" || p["machine"] != s.machine || !strings.Contains(p["detail"].(string), "leave its fragments as they are and discard this draft") {
					t.Fatalf("the refusal: %v", p)
				}
				if rec := s.do(s.api, call{method: "POST", path: prefix + "/drafts/" + s.draft + "/discard", token: s.human("h-author"),
					key: k + "-discard", ifMatch: s.draftTag(), body: "{}"}); rec.Code != http.StatusOK {
					t.Fatalf("the discard: %d %s", rec.Code, rec.Body)
				}
				s.republish("k-next-0123456789abcdefg", func() {})
			}
			if !r.written {
				before := s.count(`SELECT count(*) FROM import_base_revision`)
				refused("k-undo-0123456789abcdefg")
				if n := s.count(`SELECT count(*) FROM import_base_revision`); n != before {
					t.Fatal("the refused undo wrote a revision")
				}
			} else {
				if rec := s.thinPlaces("k-undo-0123456789abcdefg"); rec.Code != http.StatusOK {
					t.Fatalf("the undo: %d %s", rec.Code, rec.Body)
				}
				for _, name := range r.back {
					s.fragment(name, "cluster", plain)
				}
				ref := s.publish()
				if op != "" {
					if ref == nil || ref.code != "scope-busy" {
						t.Fatalf("an apply runs: %v; want scope-busy", ref)
					}
					if s.count(`SELECT count(*) FROM operation WHERE id = $1 AND state <> 'unresolved'`, op) == 1 {
						set(s, op, "unresolved")
					}
					set(s, op, r.ends)
					if r.ends == "completed" {
						mustExec(t, s.db, `UPDATE machine_state SET applied_release = desired WHERE machine = $1`, s.machine)
					}
					ref = s.publish()
				}
				if r.ends == "completed" {
					if ref == nil || ref.code != "stale-input" {
						t.Fatalf("the split is applied: %v; want stale-input", ref)
					}
					refused("k-undo-again-0123456789a") // the clients say to write the thinning again
				} else if ref != nil {
					t.Fatal(ref, ref.extra)
				}
			}
			if rule, q := s.rules(), strings.Count(string(s.compiled), quota); rule != 1 || q != 1 {
				t.Fatalf("the next release holds the rule %d times and the quota %d times, want 1 and 1", rule, q)
			}
		})
	}
}

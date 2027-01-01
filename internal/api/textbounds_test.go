package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// A stored text over the size or nesting bound (compilation.md §2.3): no read and no publication
// ends in a 500 over it, and what names it quotes none of it.

const overMarker = "qzx-over-the-bound"

// oversized is a text of 7 KiB that writes out to about 600 KiB.
func oversized() string {
	var b strings.Builder
	b.WriteString("machine:\n  sysctls:\n    a: &a " + overMarker + strings.Repeat("x", 6000) + "\n")
	for i := range 100 {
		fmt.Fprintf(&b, "    b%d: *a\n", i)
	}
	return b.String()
}

// overwrite stores document as the revision's text, as one that was stored before the bounds.
func overwrite(t *testing.T, b *buildEnv, table, revision, document string) {
	t.Helper()
	mustExec(t, b.db, `ALTER TABLE `+table+` DISABLE TRIGGER USER`)
	mustExec(t, b.db, `UPDATE `+table+` SET document = $2 WHERE id = $1`, revision, document)
	mustExec(t, b.db, `ALTER TABLE `+table+` ENABLE TRIGGER USER`)
}

func noneOf(t *testing.T, answer string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(answer, p) {
			t.Errorf("the answer holds %q: %.300s", p, answer)
		}
	}
}

func TestOverBoundTextReads(t *testing.T) {
	e := newPlaceEnv(t)
	e.api = e.buildWith(deps{ing: &fakeIngester{latest: 1}}, options{}) // the change writes
	e.text("wide", "global", label("tier", "a"))
	big := e.text("big", "override", label("zone", "north"))
	cp := e.joins("cp1", "controlplane", true, "global/wide")
	w := e.joins("w1", "worker", true, "global/wide", "override/big")
	overwrite(t, e.buildEnv, "fragment_revision", big, oversized())

	read := func(machine, token string) configurationBody {
		t.Helper()
		rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/configuration?machine=" + machine, token: token})
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %.300s", rec.Code, rec.Body)
		}
		noneOf(t, rec.Body.String(), overMarker)
		var b configurationBody
		if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	unread := func(what string, b configurationBody) {
		t.Helper()
		if b.Readable == nil || *b.Readable || b.Reason == nil || *b.Reason != unreadText || b.OwnText == nil {
			t.Errorf("%s: %s", what, reading(b))
		}
	}
	readable := func(what string, b configurationBody) {
		t.Helper()
		// An answer without the own text says readable only where it says not.
		if b.Reason != nil || len(b.Settings) == 0 {
			t.Errorf("%s: %s", what, reading(b))
		}
	}
	viewer, author := e.human("h-viewer"), e.human("h-author")
	unread("a fragment of the machine", read(w, viewer))
	readable("a machine that does not get it", read(cp, viewer))

	all := e.at("all")
	if all.Readable || len(all.NotRead) != 1 || len(all.NotRead[0].Fragments) != 1 ||
		all.NotRead[0].Fragments[0] != (configurationFragment{"big", "override", big}) || !slices.Equal(all.NotRead[0].Machines, []string{w}) {
		t.Errorf("the place read: %+v", all)
	}
	if b := e.at("controlplane"); !b.Readable {
		t.Errorf("a place that does not hold it: %+v", b)
	}

	// A change write reads every text that counts for its place.
	write := func(k, place string) *httptest.ResponseRecorder {
		return e.do(e.api, call{method: "POST", path: prefix + "/clusters/" + e.cluster + "/changes", token: author,
			key: k, body: set(place, "", "/machine/env/BW_X", "one")})
	}
	rec := write("k-over-change-all-0001", "all")
	if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["rule"] != string(ingest.RuleTextTooLarge) {
		t.Errorf("a change at all: %v", p)
	}
	noneOf(t, rec.Body.String(), overMarker, "big", big)
	rec = write("k-over-change-cp-00001", "controlplane")
	if rec.Code != http.StatusCreated {
		t.Errorf("a change where the text does not count: %d %s", rec.Code, rec.Body)
	}

	// The machine's own text, for a caller who reads it and for one who does not: to the second it is a
	// text that cannot be read as settings (persistence-api §3.1.2), which changes nothing in the
	// answer where no release shows a key of it.
	notRead := func(machine string) string {
		t.Helper()
		rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/configuration?machine=" + machine, token: viewer})
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %.300s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	before := notRead(cp)
	var own string
	if err := e.db.QueryRow(`SELECT id FROM import_base_revision WHERE machine = $1`, cp).Scan(&own); err != nil {
		t.Fatal(err)
	}
	overwrite(t, e.buildEnv, "import_base_revision", own, oversized())
	if after := notRead(cp); after != before || !strings.Contains(after, "tier") {
		t.Errorf("own text, not read:\n%s\nwith a text that can be read:\n%s", after, before)
	}
	overwrite(t, e.buildEnv, "import_base_revision", e.ibr, oversized())
	e.readableBase(e.ibr)
	unread("own text, read", read(e.machine, author))
	readable("another machine", read(e.joins("cp2", "controlplane", true, "global/wide"), viewer))
}

// A place read names every text that cannot be read, the one over a bound and the one beside it.
func TestOverBoundTextBesideAnUnreadableOne(t *testing.T) {
	e := newPlaceEnv(t)
	big := e.text("big", "override", label("zone", "north"))
	odd := e.text("odd", "override", label("tier", "a"))
	e.joins("w1", "worker", true, "override/big", "override/odd")
	e.joins("w2", "worker", true, "override/big", "override/odd")
	overwrite(t, e.buildEnv, "fragment_revision", big, oversized())
	overwrite(t, e.buildEnv, "fragment_revision", odd, "machine:\n  sysctls: {$patch: replace, vm.x: \"1\"}\n")
	b := e.at("all")
	var named []string
	for _, n := range b.NotRead {
		for _, f := range n.Fragments {
			named = append(named, fmt.Sprintf("%s at %d", f.Fragment, len(n.Machines)))
		}
	}
	slices.Sort(named)
	if !slices.Equal(named, []string{"big at 2", "odd at 2"}) {
		t.Errorf("not read: %v", named)
	}
}

// Where one text holds a reference at the setting and another is over a bound, the answer is the
// reference's every time: the texts are read in one order and a reference wins.
func TestOverBoundTextBesideAReference(t *testing.T) {
	e := newPlaceEnv(t)
	e.api = e.buildWith(deps{ing: &fakeIngester{latest: 1}}, options{})
	big := e.text("big", "override", label("zone", "north"))
	e.text("held", "global", buildFragment("  env:\n    BW_COPY: *secret\n"))
	e.joins("w1", "worker", true, "global/held", "override/big")
	overwrite(t, e.buildEnv, "fragment_revision", big, oversized())
	author := e.human("h-author")
	for i := range 8 {
		rec := e.do(e.api, call{method: "POST", path: prefix + "/clusters/" + e.cluster + "/changes", token: author,
			key: fmt.Sprintf("k-over-beside-%08d", i), body: set("all", "", "/machine/env/BW_COPY", "one")})
		if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["rule"] != "secret-not-here" {
			t.Fatalf("write %d: %v", i, p)
		}
	}
}

// A publication refuses it, naming the source; saving the text again repairs it.
func TestOverBoundTextPublication(t *testing.T) {
	b := newBuildEnv(t)
	refused := func(source string, want map[string]any) {
		t.Helper()
		_, ref := b.build()
		if ref == nil || ref.status != http.StatusUnprocessableEntity {
			t.Fatalf("%+v", ref)
		}
		want["rule"], want["source"] = string(ingest.RuleTextTooLarge), source
		for k, v := range want {
			if ref.extra[k] != v {
				t.Errorf("%s: %v, want %v in %v", k, ref.extra[k], v, ref.extra)
			}
		}
		noneOf(t, fmt.Sprint(ref.detail, ref.extra), overMarker)
	}
	overwrite(t, b, "fragment_revision", b.network, oversized())
	refused(b.network, map[string]any{"fragment": "network", "layer": "site"})
	n, report := b.checkLibrary()
	if n.Refused != 1 || n.NotChecked != 0 || !strings.Contains(report, string(ingest.RuleTextTooLarge)) || strings.Contains(report, overMarker) {
		t.Errorf("the library check: %s", report)
	}
	b.network = b.fragment("network", "site", buildFragment(""))
	if _, ref := b.build(); ref != nil {
		t.Fatalf("after the fragment is saved again: %v %v", ref, ref.extra)
	}

	overwrite(t, b, "import_base_revision", b.ibr, oversized())
	refused(b.ibr, map[string]any{"machine": b.machine})
	b.importBase(b.machine, generatedConfig(t, "1.37.1"))
	if _, ref := b.build(); ref != nil {
		t.Fatalf("after the machine is imported again: %v %v", ref, ref.extra)
	}
}

// An adopted machine's import is judged on its own also where a fragment is over a bound.
func TestOverBoundTextAdoptedLibraryCheck(t *testing.T) {
	b := newBuildEnv(t)
	b.network = b.fragment("network", "site", "machine:\n  sysctls:\n    vm.a: \"1\"\n")
	rel, base := b.published()
	b.adopted(rel, base)
	overwrite(t, b, "fragment_revision", b.network, oversized())
	n, report := b.checkLibrary()
	if n.Checked != 3 || n.Refused != 1 || n.NotChecked != 0 {
		t.Errorf("%+v: %s", n, report)
	}
}

// The text that a machine was imported with is named as its machine's, not as a fragment.
func TestOverBoundRootNamesItsMachine(t *testing.T) {
	s := snapshot{machines: []snapshotMachine{{machine: "mch_a", importBase: "ibr_now", root: "ibr_first"}},
		sources: map[string]storedSource{"ibr_first": {}}}
	ref := sourceRefusal(s, "ibr_first", &ingest.Refusal{Rule: ingest.RuleTextTooLarge}, pinned{})
	if ref.extra["machine"] != "mch_a" || ref.extra["fragment"] != nil {
		t.Errorf("%v", ref.extra)
	}
}

func TestOverBoundTextComparison(t *testing.T) {
	b := newBuildEnv(t)
	// The fixture's fragment places one reference twice, which the comparison does not take.
	b.network = b.fragment("network", "site", "machine:\n  sysctls:\n    vm.a: \"1\"\n")
	rel, base := b.published()
	b.adopted(rel, base)
	b.readableBase(b.ibr)
	author := b.human("h-author")
	if code, got, raw := b.equivalence(author, rel); code != http.StatusOK || got.Verdict != "same" {
		t.Fatalf("the control: %d %s", code, raw)
	}
	overwrite(t, b, "fragment_revision", b.network, oversized())
	if code, got, raw := b.equivalence(author, rel); code != http.StatusOK || got.Verdict != "cannot-decide" || got.Reason != "not-composed" {
		t.Errorf("%d %.300s", code, raw)
	}
}

// The machine whose fragment is over the bound has no verdict; the others are judged, and the list
// is the one an acceptance reads.
func TestOverBoundTextProposals(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	before := p.proposals()
	var note string
	if err := p.db.QueryRow(`SELECT fragment_revision FROM release_source WHERE release = $1 AND kind = 'fragment' AND name = 'own-note'`,
		p.rel).Scan(&note); err != nil {
		t.Fatal(err)
	}
	overwrite(t, p.buildEnv, "fragment_revision", note, oversized())
	now := p.proposals()
	if now.Fingerprint != before.Fingerprint || len(now.Proposals) == 0 {
		t.Fatalf("%d proposals, not offered %+v", len(now.Proposals), now.NotOffered)
	}
	var out []leftOutBody
	for _, pr := range now.Proposals {
		out = append(out, pr.LeftOut...)
	}
	for _, n := range now.NotOffered {
		out = append(out, n.LeftOut...)
	}
	if len(out) == 0 || slices.ContainsFunc(out, func(l leftOutBody) bool { return l.Machine != p.machine || l.Reason != "not-composed" }) {
		t.Errorf("left out: %+v", out)
	}

	overwrite(t, p.buildEnv, "import_base_revision", p.bases[p.machine], oversized())
	now = p.proposals()
	if !slices.ContainsFunc(now.LeftOut, func(l leftOutBody) bool { return l.Machine == p.machine && l.Reason == "not-composed" }) ||
		len(now.Proposals) == 0 {
		t.Errorf("the base over the bound: %+v, %d proposals", now.LeftOut, len(now.Proposals))
	}
}

func TestOverBoundTextThinning(t *testing.T) {
	e := newThinEnv(t)
	e.readable()
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER USER`)
	mustExec(t, e.db, `UPDATE import_base_revision SET document = $2, embedded = '[]' WHERE machine = $1`, e.machine, oversized())
	rec := e.thin(e.warden, "k-thin-over-0123456789", "doc[0]/machine/sysctls/b1")
	if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["rule"] != string(ingest.RuleTextTooLarge) {
		t.Errorf("%v", p)
	}
	noneOf(t, rec.Body.String(), overMarker)
}

// Hiding an import's copy and removing the cluster read no stored text as settings.
func TestOverBoundTextLeavesHideAndRemoval(t *testing.T) {
	p := newPlanEnv(t)
	mustExec(t, p.db, `ALTER TABLE import_base_revision DISABLE TRIGGER USER`)
	mustExec(t, p.db, `UPDATE import_base_revision SET document = $2 WHERE id = $1`, p.applied.ibr, oversized())
	mustExec(t, p.db, `ALTER TABLE import_base_revision ENABLE TRIGGER USER`)
	p.hide(p.applied.ibr)
	admin := p.human("h-recovery")
	decode[deletionPreviewBody](t, p.deletionPreview(admin, p.cluster), http.StatusOK)
	decode[clusterDeletionBody](t, p.deletion(admin, "k-delete-over-01234567", p.cluster), http.StatusCreated)
}

// Every route that stores a text refuses one over either bound and stores nothing of it, and takes an
// ordinary one with aliases. Thinning takes no text of its own: there the base it reads is over.
func TestOverBoundTextWrites(t *testing.T) {
	deep := "machine:\n  sysctls:\n    a: " + strings.Repeat("[", 130) + overMarker + strings.Repeat("]", 130) + "\n"
	// The controls: ordinary aliases, and no alias at the length of the text that is refused.
	plain := func(tail string) string {
		const head = "machine:\n  sysctls:\n    a: "
		return head + strings.Repeat("x", len(oversized())-len(head)-len(tail)-1) + "\n" + tail
	}
	controls := []string{"machine:\n  sysctls:\n    a: &a x\n    b: *a\n", plain("")}
	over := map[ingest.Rule]string{ingest.RuleTextTooLarge: oversized(), ingest.RuleTextTooDeep: deep}
	stored := func(db *sql.DB) (rows string) {
		t.Helper()
		if err := db.QueryRow(`SELECT concat_ws(' ', (SELECT count(*) FROM fragment), (SELECT count(*) FROM fragment_revision),
			(SELECT count(*) FROM import_base_revision), (SELECT count(*) FROM draft_entry),
			(SELECT count(*) FROM draft_source_entry), (SELECT sum(revision) FROM draft))`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	refused := func(t *testing.T, db *sql.DB, want ingest.Rule, write func() (rule any, answer string)) {
		t.Helper()
		before := stored(db)
		rule, answer := write()
		if rule != string(want) || stored(db) != before {
			t.Errorf("%s: rule %v, stored %s, before %s: %.300s", want, rule, stored(db), before, answer)
		}
		noneOf(t, answer, overMarker)
	}
	// answered is the rule of a refusal, none for an answer with the status of an accepted write.
	answered := func(t *testing.T, rec *httptest.ResponseRecorder, accepted int) (any, string) {
		t.Helper()
		var p map[string]any
		if rec.Code != accepted {
			p = wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
		}
		return p["rule"], rec.Body.String()
	}

	t.Run("import", func(t *testing.T) {
		ie := newIngestEnv(t, options{})
		imported := func(text string) opRow {
			t.Helper()
			op, j := ie.startJob(t, map[string]any{"document": text})
			ie.runWith(t, options{}, j)
			return readOp(t, ie.db, op)
		}
		for rule, text := range over {
			refused(t, ie.db, rule, func() (any, string) {
				r := imported(text)
				return r.error["rule"], fmt.Sprint(r.state, r.error)
			})
		}
		for _, text := range controls {
			if r := imported(text); r.state != "succeeded" {
				t.Errorf("the control: %s %v", r.state, r.error)
			}
		}
	})
	t.Run("cluster fragment", func(t *testing.T) {
		ie := newFragmentEnv(t, options{})
		put := func(text, k string, want int) (any, string) {
			t.Helper()
			return answered(t, ie.putFragment("wide", fragmentPut(t, "global", text, []string{}, nil), ie.etag, k), want)
		}
		for rule, text := range over {
			refused(t, ie.db, rule, func() (any, string) { return put(text, "k-over-"+string(rule), http.StatusOK) })
		}
		for i, text := range controls {
			ie.etag = ie.currentETag(t) // the write before moved the draft
			if rule, answer := put(text, fmt.Sprintf("k-over-control-fragment-%d", i), http.StatusOK); rule != nil {
				t.Errorf("the control %d: %.300s", i, answer)
			}
		}
	})
	t.Run("library fragment", func(t *testing.T) {
		ie := newFragmentEnv(t, options{})
		save := func(text, k string, want int) (any, string) {
			t.Helper()
			return answered(t, ie.save(ie.human("h-author"), "wide", saveBody(t, text, "v1.14", ""), k), want)
		}
		for rule, text := range over {
			refused(t, ie.db, rule, func() (any, string) { return save(text, "k-library-"+string(rule), http.StatusCreated) })
		}
		for i, text := range controls {
			if rule, answer := answered(t, ie.save(ie.human("h-author"), fmt.Sprintf("control-%d", i), saveBody(t, text, "v1.14", ""),
				fmt.Sprintf("k-library-over-control-%d", i)), http.StatusCreated); rule != nil {
				t.Errorf("the control %d: %.300s", i, answer)
			}
		}
	})
	t.Run("machine's own text", func(t *testing.T) {
		e := newThinEnv(t)
		e.readable()
		e.thinned("k-thin-control-0123456", "doc[0]/BWSYNTH-removable") // its base holds aliases
		mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER USER`)
		for rule, text := range over {
			mustExec(t, e.db, `UPDATE import_base_revision SET document = $2, embedded = '[]' WHERE machine = $1`, e.machine, text)
			refused(t, e.db, rule, func() (any, string) {
				return answered(t, e.thin(e.warden, "k-thin-"+string(rule), "doc[0]/machine/sysctls/b1"), http.StatusOK)
			})
		}
	})
}

// deepText holds 21,000 list items a hundred levels down: a small text that is over the bound on what
// stands before its entries.
func deepText() string {
	return "machine:\n  sysctls:\n    a: " + strings.Repeat("[", 100) + overMarker + strings.Repeat(",1", 21000) + strings.Repeat("]", 100) + "\n"
}

// A fragment save refused for depth says what to change, on both routes, and a stored text of that
// shape is refused at publication as any text over a bound is.
func TestOverBoundDeepText(t *testing.T) {
	const said = "compilation refused the input: the text has too many settings or list items, or they stand too deep or under too long names, so split it in two texts or nest less"
	ie := newFragmentEnv(t, options{})
	for _, c := range []struct {
		name, detail string
		rec          func() *httptest.ResponseRecorder
	}{
		{"cluster", said + "; the claim is abandoned", func() *httptest.ResponseRecorder {
			return ie.putFragment("deep", fragmentPut(t, "global", deepText(), []string{}, nil), ie.etag, "k-deep-cluster-0123456")
		}},
		{"library", said, func() *httptest.ResponseRecorder {
			return ie.save(ie.human("h-author"), "deep", saveBody(t, deepText(), "v1.14", ""), "k-deep-library-0123456")
		}},
	} {
		rec := c.rec()
		p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
		if p["rule"] != string(ingest.RuleTextTooLarge) || p["detail"] != c.detail {
			t.Errorf("%s: %v", c.name, p)
		}
		noneOf(t, rec.Body.String(), overMarker)
	}

	b := newBuildEnv(t)
	overwrite(t, b, "fragment_revision", b.network, deepText())
	_, ref := b.build()
	if ref == nil || ref.status != http.StatusUnprocessableEntity || ref.extra["rule"] != string(ingest.RuleTextTooLarge) || ref.extra["source"] != b.network {
		t.Fatalf("%+v", ref)
	}
	noneOf(t, fmt.Sprint(ref.detail, ref.extra), overMarker)
}

// A save of a library profile that pins a text stored over a bound is refused and names the fragment.
func TestOverBoundTextProfile(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	a := ie.pinned(t, "a", "machine:\n  env:\n    A: x\n", "v1.14", "")
	b := ie.pinned(t, "b", "machine:\n  env:\n    B: y\n", "v1.14", "")
	mustExec(t, ie.db, `ALTER TABLE fragment_revision DISABLE TRIGGER USER`)
	mustExec(t, ie.db, `UPDATE fragment_revision SET document = $2 WHERE id = $1`, a, oversized())
	mustExec(t, ie.db, `ALTER TABLE fragment_revision ENABLE TRIGGER USER`)
	before := ie.rowsOf(t, "profile", "profile_revision", "profile_revision_fragment")
	rec := ie.saveProfile(ie.human("h-author"), "p", pinsBody(t, "", a, b), "k-library-over-bound-01")
	p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
	if p["rule"] != "profile-unreadable" || fmt.Sprint(p["fragments"]) != "[a]" {
		t.Errorf("%v", p)
	}
	noneOf(t, rec.Body.String(), overMarker)
	if after := ie.rowsOf(t, "profile", "profile_revision", "profile_revision_fragment"); !maps.Equal(before, after) {
		t.Error("a refusal stored a profile")
	}
}

// Detaching copies the shared revision that is followed into a new one, so it holds it to the bounds
// as a save does.
func TestOverBoundTextDetachment(t *testing.T) {
	d := newDraftEnv(t)
	p := &publishEnv{draftEnv: d}
	f := p.sharedFragment("ntp")
	p.adopt("fragment", "ntp", f.head, f.newer, 4)
	mustExec(t, d.db, `ALTER TABLE fragment_revision DISABLE TRIGGER USER`)
	mustExec(t, d.db, `UPDATE fragment_revision SET document = $2 WHERE id = $1`, f.newer, oversized())
	mustExec(t, d.db, `ALTER TABLE fragment_revision ENABLE TRIGGER USER`)
	rows := func() (n int) {
		t.Helper()
		if err := d.db.QueryRow(`SELECT (SELECT count(*) FROM fragment_revision) + (SELECT count(*) FROM draft_source_entry)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := rows()
	rec := d.detaches("fragments", "ntp", d.etag, d.key())
	if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["rule"] != string(ingest.RuleTextTooLarge) || p["name"] != "ntp" {
		t.Errorf("%v", p)
	}
	noneOf(t, rec.Body.String(), overMarker)
	if after := rows(); after != before {
		t.Errorf("rows %d, before %d", after, before)
	}
}

// The source that a publication names is redacted as its other refusals redact a fragment: its name
// is not said where it is a value of the composition.
func TestOverBoundFragmentNamedAsAValue(t *testing.T) {
	b := newBuildEnv(t)
	mustExec(t, b.db, `DELETE FROM operation WHERE id = $1`, b.job.op)
	value, err := provider.NewValue(provider.KindString, "network")
	if err != nil {
		t.Fatal(err)
	}
	for gen, held := range b.held.values {
		if s, err := held.Decode(); err == nil && s == buildHeld {
			b.held.values[gen] = value
		}
	}
	overwrite(t, b, "fragment_revision", b.network, oversized())
	life, stop := context.WithCancel(t.Context())
	a := b.worker("run-1/1/worker", life, idle)
	a.startPublisher()
	defer stopping(a, stop)
	op := decode[operationBody](t, b.publish(a, b.etag, b.key(), `{}`), http.StatusAccepted).ID
	if state, _, _ := b.ended(op); state != "failed" {
		t.Fatalf("operation %s", state)
	}
	rec := b.do(a, call{method: "GET", path: prefix + "/operations/" + op, token: b.human("h-viewer")})
	problem := decode[struct{ Error map[string]any }](t, rec, http.StatusOK).Error
	if problem["rule"] != string(ingest.RuleTextTooLarge) || problem["fragment"] == nil || problem["fragment"] == "network" {
		t.Errorf("%v", problem)
	}
}

// A secret that a text repeats past the bound fails the publication (compilation §2.3). Any role reads
// the failed operation: the rule and the source, and neither the value, a size nor a line.
func TestOverBoundSecretInAPublication(t *testing.T) {
	b := newBuildEnv(t)
	mustExec(t, b.db, `DELETE FROM operation WHERE id = $1`, b.job.op)
	var env strings.Builder
	env.WriteString("  env:\n")
	for i := range 100 {
		fmt.Fprintf(&env, "    BW_%d: *secret\n", i)
	}
	b.network = b.fragment("network", "site", buildFragment(env.String()))
	long, err := provider.NewValue(provider.KindString, overMarker+strings.Repeat("x", 8000))
	if err != nil {
		t.Fatal(err)
	}
	for gen, held := range b.held.values { // the value grew at the provider
		if s, err := held.Decode(); err == nil && s == buildHeld {
			b.held.values[gen] = long
		}
	}
	life, stop := context.WithCancel(t.Context())
	a := b.worker("run-1/1/worker", life, idle)
	a.startPublisher()
	defer stopping(a, stop)
	op := decode[operationBody](t, b.publish(a, b.etag, b.key(), `{}`), http.StatusAccepted).ID
	if state, _, _ := b.ended(op); state != "failed" {
		t.Fatalf("operation %s", state)
	}

	rec := b.do(a, call{method: "GET", path: prefix + "/operations/" + op, token: b.human("h-viewer")})
	// The operation's own times hold digits, so sizes are looked for in the error alone.
	read := decode[struct{ Error json.RawMessage }](t, rec, http.StatusOK)
	var problem map[string]any
	if err := json.Unmarshal(read.Error, &problem); err != nil {
		t.Fatal(err)
	}
	if problem["rule"] != string(ingest.RuleTextTooLarge) || problem["fragment"] != "network" || problem["layer"] != "site" {
		t.Errorf("%v", problem)
	}
	if paths, _ := problem["paths"].([]any); len(paths) != 0 {
		t.Errorf("paths %v", paths)
	}
	noneOf(t, string(read.Error), "line ", "800") // the value holds 8018 bytes
	noneOf(t, rec.Body.String(), overMarker)
	// The server writes no line for this refusal. The control shows that the log takes lines.
	b.logf("control")
	if !b.logged("control") || b.logged(overMarker) || b.logged(op) || b.logged(string(ingest.RuleTextTooLarge)) {
		b.mu.Lock()
		defer b.mu.Unlock()
		t.Errorf("the server log: %q", b.logs)
	}
}

// Where the release shows keys of the machine's own text, a caller who does not read it gets them
// with their "own" sides, and none once the text is over a bound (persistence-api §3.1.2).
func TestOverBoundOwnTextKeys(t *testing.T) {
	e := newConfigurationEnv(t, importedText(t, generatedConfig(t, "1.37.1"), label("tier", "mine")+"---\n"+label("own", "yes")),
		label("tier", "shared"), "")
	viewer := e.human("h-viewer")
	said := func() string {
		t.Helper()
		b := e.read(viewer)
		return reading(b) + " | " + b.line("KubeNodeConfig", "/labels/tier") + " | " + b.line("KubeNodeConfig", "/labels/own")
	}
	const before = "keys true null null | withheld -; sides machine  -withheld; sides all network shared | withheld -; sides machine  -withheld"
	if got := said(); got != before {
		t.Fatalf("control: %s", got)
	}
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER USER`)
	mustExec(t, e.db, `UPDATE import_base_revision SET document = $2, embedded = '[]' WHERE id = $1`, e.ibr, oversized())
	if got, want := said(), "keys true null null | place shared | "; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// A claim staged before the bounds can hold a document over one: the review and the resume answer
// the rule, not a server error.
func TestOverBoundStagedEnvelope(t *testing.T) {
	stageOver := func(t *testing.T, ie *ingestEnv, claim string) {
		t.Helper()
		ct, sum := ie.stagedPayload(t, claim)
		ie.f.mu.Lock()
		plain := ie.f.staged[ct]
		ie.f.mu.Unlock()
		st, err := ingest.Open(plain, [32]byte(sum))
		if err != nil {
			t.Fatal(err)
		}
		st.Sanitized, err = ingest.Rebuilt(string(st.Sanitized.Documents())+"\n---\n"+oversized(), st.Sanitized.Declarations())
		if err != nil {
			t.Fatal(err)
		}
		plain, over, err := st.Seal()
		if err != nil {
			t.Fatal(err)
		}
		if ct, err = ie.f.EncryptStaging(t.Context(), plain); err != nil {
			t.Fatal(err)
		}
		mustExec(t, ie.db, `UPDATE staging_claim SET payload = convert_to($2, 'UTF8'), payload_digest = $3 WHERE id = $1`,
			claim, string(ct), over[:])
	}
	t.Run("review", func(t *testing.T) {
		ie := newIngestEnv(t, options{})
		claim := ie.pausedReview(t)
		stageOver(t, ie, claim)
		rec := ie.refused(reviewCall(ie.human("h-importer"), claim))
		if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["rule"] != string(ingest.RuleTextTooLarge) {
			t.Errorf("%v", p)
		}
		noneOf(t, rec.Body.String(), overMarker)
	})
	t.Run("resume", func(t *testing.T) {
		ie := newIngestEnv(t, options{})
		op, j := ie.stagedJob(t)
		stageOver(t, ie, j.claim.ID)
		tk := ie.newTaker(options{})
		tk.runIngest(t.Context(), ie.takeOver(t, tk, "k-take-over-bound-1", j.claim.ID, op, 2))
		r := readOp(t, ie.db, op)
		if r.state != "failed" || r.error["rule"] != string(ingest.RuleTextTooLarge) {
			t.Errorf("%s %v", r.state, r.error)
		}
		noneOf(t, fmt.Sprint(r.error), overMarker)
	})
}

// The largest change that a write takes, a pointer of MaxSteps steps and a value MaxSteps deep, is
// saved, read back and changed once more: the bound on nesting leaves room for it.
func TestLargestChangeStaysWithinTheBounds(t *testing.T) {
	c := newChangeEnv(t, nil)
	author := c.human("h-author")
	pointer := "/machine/kubelet/extraConfig" + strings.Repeat("/a", ingest.MaxSteps-3)
	value := strings.Repeat("[", ingest.MaxSteps) + "1" + strings.Repeat("]", ingest.MaxSteps)
	held := decode[map[string]any](t, c.post(author, set("all", "", pointer, value)), http.StatusCreated)
	rows := c.list(author, "")
	if len(rows) != 1 || rows[0]["value"] == nil {
		t.Fatalf("%.300v", rows)
	}
	again := set("all", "", pointer, rows[0]["value"].(string), held["revision"].(float64))
	decode[map[string]any](t, c.post(author, again), http.StatusOK)
}

// Waiting values can each be inside the bounds and not all of them together: the comparison answers
// for the text that they make as for a too long one. The edges are in internal/places.
func TestComparisonEditedOverBound(t *testing.T) {
	list := "[" + strings.Repeat("a,", 9999) + "a]"
	var rows []waitingRow
	for _, p := range []string{
		"/machine/certSANs", "/cluster/apiServer/certSANs", "/machine/kubelet/clusterDNS",
		"/cluster/network/podSubnets", "/cluster/network/serviceSubnets", "/machine/time/servers",
		"/machine/network/nameservers", "/machine/network/searchDomains", "/cluster/extraManifests",
		"/cluster/etcd/advertisedSubnets", "/cluster/etcd/listenSubnets", "/machine/install/extraKernelArgs",
		"/machine/kubelet/nodeIP/validSubnets", "/machine/udev/rules",
	} {
		rows = append(rows, waiting(p, "machine", "set", p, list))
	}
	_, b := comparedUnit(t, storedShape{}, rows...)
	if *b.Compared || b.Reason != unreadLarge || b.Unreadable != unreadableChanges || len(b.Blocked) != 0 {
		t.Errorf("%v %q %q %v", *b.Compared, b.Reason, b.Unreadable, b.Blocked)
	}
}

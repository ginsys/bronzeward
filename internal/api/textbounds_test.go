package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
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

	// The machine's own text, for a caller who reads it and for one who does not.
	overwrite(t, e.buildEnv, "import_base_revision", e.ibr, oversized())
	unread("own text, not read", read(e.machine, viewer))
	e.readableBase(e.ibr)
	unread("own text, read", read(e.machine, author))
	readable("another machine", read(cp, viewer))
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
	if _, report := b.checkLibrary(); !strings.Contains(report, string(ingest.RuleTextTooLarge)) || strings.Contains(report, overMarker) {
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

package api

// A fragment saved with its profiles, and heldBy (persistence-api.md §3.1.3).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// held is a fragment head's answer with the members a save with profiles adds.
type held struct {
	ID       string  `json:"id"`
	Revision *string `json:"revision"`
	HeldBy   []struct {
		Profile          string  `json:"profile"`
		Cluster          *string `json:"cluster"`
		Name             string  `json:"name"`
		Revision         string  `json:"revision"`
		FragmentRevision string  `json:"fragmentRevision"`
		Number           int     `json:"number"`
	} `json:"heldBy"`
	Profiles []struct {
		Name     string `json:"name"`
		Revision string `json:"revision"`
		Number   int    `json:"number"`
	} `json:"profiles"`
}

// heldAs reads an answer without refusing members the test's struct does not name.
func heldAs(t *testing.T, rec *httptest.ResponseRecorder, status int) held {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("%d %s; want %d", rec.Code, rec.Body, status)
	}
	var h held
	if err := json.Unmarshal(rec.Body.Bytes(), &h); err != nil {
		t.Fatal(err)
	}
	return h
}

// names are the profiles of heldBy, in the answer's order.
func (h held) names() []string {
	out := []string{}
	for _, p := range h.HeldBy {
		out = append(out, p.Name)
	}
	return out
}

func withProfiles(t *testing.T, doc, base string, profiles ...holderInput) string {
	t.Helper()
	m := map[string]any{"document": doc, "profiles": append([]holderInput{}, profiles...)}
	if base != "" {
		m["baseRevision"] = base
	} else {
		m["contract"] = "v1.14"
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// profiled saves a new library profile over pins.
func (ie *ingestEnv) profiled(t *testing.T, name string, pins ...string) profileBody {
	t.Helper()
	return ie.savedProfile(t, ie.saveProfile(ie.human("h-author"), name, pinsBody(t, "", pins...), "k-library-held-profile-"+name), http.StatusCreated)
}

var heldTables = []string{"fragment", "fragment_revision", "profile", "profile_revision", "profile_revision_fragment", "act"}

// refused is a save that must answer status and change nothing; it returns the problem.
func (ie *ingestEnv) refusedWhole(t *testing.T, name, body, k string, status int, code string) map[string]any {
	t.Helper()
	before := ie.rowsOf(t, heldTables...)
	p := wantProblem(t, ie.save(ie.human("h-author"), name, body, k), status, code)
	for table, rows := range ie.rowsOf(t, heldTables...) {
		if rows != before[table] {
			t.Errorf("%s: a refused save changed %s", k, table)
		}
	}
	return p
}

const tierCore = "machine:\n  nodeLabels:\n    tier: core\n"

// Test 5's accepted half: one save moves three heads, each profile holding the new revision in the old
// one's place; the answer names them, and a replay is the same answer.
func TestLibrarySaveWithProfiles(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	zone := ie.pinned(t, "zone", zoneDoc, "v1.14", "")
	b := ie.profiled(t, "b-both", zone, tier)
	a := ie.profiled(t, "a-one", tier)
	other := ie.profiled(t, "c-other", tier)

	const k = "k-library-with-profiles"
	body := withProfiles(t, tierCore, tier, holderInput{"b-both", *b.Revision}, holderInput{"a-one", *a.Revision})
	rec := ie.save(author, "tier", body, k)
	got := heldAs(t, rec, http.StatusOK)
	frv := *got.Revision
	if frv == tier || len(got.Profiles) != 2 || got.Profiles[0].Name != "a-one" || got.Profiles[1].Name != "b-both" ||
		got.Profiles[0].Number != 2 || got.Profiles[1].Number != 2 {
		t.Fatalf("%s", rec.Body)
	}
	if pins := ie.pinsOf(t, got.Profiles[0].Revision); !slices.Equal(pins, []string{frv}) {
		t.Fatalf("a-one pins %v", pins)
	}
	if pins := ie.pinsOf(t, got.Profiles[1].Revision); !slices.Equal(pins, []string{zone, frv}) {
		t.Fatalf("b-both pins %v", pins)
	}
	// heldBy is by name: the two that moved hold the new revision, the third the old one.
	if !slices.Equal(got.names(), []string{"a-one", "b-both", "c-other"}) {
		t.Fatalf("heldBy %v", got.names())
	}
	for i, want := range []struct {
		revision, fragmentRevision string
		number                     int
	}{{got.Profiles[0].Revision, frv, 2}, {got.Profiles[1].Revision, frv, 2}, {*other.Revision, tier, 1}} {
		if h := got.HeldBy[i]; h.Revision != want.revision || h.FragmentRevision != want.fragmentRevision || h.Number != want.number || h.Cluster != nil {
			t.Errorf("heldBy[%d] %+v; want %+v", i, h, want)
		}
	}
	if n := count(t, ie.db, `SELECT count(*) FROM act WHERE action = 'library.fragment.save' AND cardinality(subjects) = 6
		AND $1 = ANY (subjects) AND $2 = ANY (subjects) AND $3 = ANY (subjects) AND $4 = ANY (subjects)`,
		a.ID, b.ID, got.Profiles[0].Revision, got.Profiles[1].Revision); n != 1 {
		t.Fatalf("%d acts naming every head and revision", n)
	}
	// The answer is the head as its GET gives it, with profiles.
	get := ie.do(ie.api, call{method: "GET", path: prefix + "/fragments/" + got.ID, token: author})
	var saved, read map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(get.Body.Bytes(), &read); err != nil {
		t.Fatal(err)
	}
	delete(saved, "profiles")
	if x, y := fmt.Sprint(saved), fmt.Sprint(read); x != y || rec.Header().Get("ETag") != get.Header().Get("ETag") {
		t.Fatalf("answered %s, the head reads %s", x, y)
	}
	before := ie.rowsOf(t, heldTables...)
	again := ie.save(author, "tier", body, k)
	if again.Code != http.StatusOK || again.Body.String() != rec.Body.String() || again.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay %d %s", again.Code, again.Body)
	}
	// The profiles are part of the request (§7.1).
	wantProblem(t, ie.save(author, "tier", withProfiles(t, tierCore, tier, holderInput{"a-one", *a.Revision}), k),
		http.StatusUnprocessableEntity, "idempotency-key-reused")
	for table, rows := range ie.rowsOf(t, heldTables...) {
		if rows != before[table] {
			t.Errorf("a repeat changed %s", table)
		}
	}
	// An empty list is as none, and the answer carries no profiles.
	empty := ie.save(author, "tier", withProfiles(t, tierDoc, frv), "k-library-empty-profiles")
	if empty.Code != http.StatusOK || strings.Contains(empty.Body.String(), `"profiles"`) {
		t.Fatalf("%d %s", empty.Code, empty.Body)
	}
	// Heads of lists carry no heldBy.
	if list := ie.do(ie.api, call{method: "GET", path: prefix + "/fragments", token: author}); strings.Contains(list.Body.String(), "heldBy") {
		t.Fatalf("list %s", list.Body)
	}
}

// Test 5's refused half and the order of refusals: beside a good profile, one that fails leaves the
// fragment and both unsaved.
func TestLibrarySaveWithProfilesRefused(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	zone := ie.pinned(t, "zone", zoneDoc, "v1.14", "")
	good := holderInput{"a-good", *ie.profiled(t, "a-good", tier).Revision}
	both := holderInput{"both", *ie.profiled(t, "both", tier, zone).Revision}
	zonal := holderInput{"zonal", *ie.profiled(t, "zonal", zone).Revision}
	gone := ie.takenOutProfile(t, "gone", tier)
	var goneRev string
	if err := ie.db.QueryRow(`SELECT r.id FROM profile_revision r JOIN profile p ON p.owner = r.owner AND p.name = r.name
		WHERE p.id = $1`, gone).Scan(&goneRev); err != nil {
		t.Fatal(err)
	}
	stale := func(n string) holderInput { return holderInput{n, id.New(id.ProfileRevision)} }
	// The new tier text speaks of the zone, which "both" also has from zone.
	clashing := "machine:\n  nodeLabels:\n    tier: core\n    zone: west\n"

	for _, c := range []struct {
		why, doc      string
		profiles      []holderInput
		status        int
		code, rule    string
		profile, name string
	}{
		{"stale profile", tierCore, []holderInput{good, stale("both")}, 409, "conflict", "stale-base", "both", "both"},
		{"taken-out profile", tierCore, []holderInput{good, {"gone", goneRev}}, 409, "conflict", "stale-base", "gone", "gone"},
		{"unknown profile", tierCore, []holderInput{good, stale("no-such")}, 409, "conflict", "stale-base", "no-such", "no-such"},
		{"not holding", tierCore, []holderInput{good, zonal}, 422, "validation-failed", "profile-not-holding", "zonal", ""},
		{"breaks the rule", clashing, []holderInput{good, both}, 422, "validation-failed", "profile-overlap", "both", ""},
		{"the first in name order answers: rule before stale", clashing, []holderInput{stale("zonal"), both}, 422, "validation-failed", "profile-overlap", "both", ""},
		{"the first in name order answers: stale before rule", clashing, []holderInput{both, stale("a-good")}, 409, "conflict", "stale-base", "a-good", "a-good"},
	} {
		k := "k-library-refused-" + strings.ReplaceAll(c.why, " ", "-")
		k = strings.ReplaceAll(strings.ReplaceAll(k, ":", ""), "'", "")
		p := ie.refusedWhole(t, "tier", withProfiles(t, c.doc, tier, c.profiles...), k, c.status, c.code)
		if p["rule"] != c.rule || p["profile"] != c.profile || c.name != "" && p["name"] != c.name {
			t.Errorf("%s: %v", c.why, p)
		}
	}
	// The fragment's own refusals come first: its text, its base and its contract.
	p := ie.refusedWhole(t, "tier", withProfiles(t, "machine:\n  type: [\n", tier, stale("both")), "k-library-own-text-0001", 422, "validation-failed")
	if p["profile"] != nil {
		t.Errorf("text: %v", p)
	}
	p = ie.refusedWhole(t, "tier", withProfiles(t, tierCore, zone, stale("both")), "k-library-own-base-0001", 409, "conflict")
	if p["rule"] != "stale-base" || p["name"] != "tier" || p["profile"] != nil {
		t.Errorf("base: %v", p)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(withProfiles(t, tierCore, tier, stale("both"))), &m); err != nil {
		t.Fatal(err)
	}
	m["contract"] = "v1.13"
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	p = ie.refusedWhole(t, "tier", string(body), "k-library-own-contract-1", 422, "validation-failed")
	if p["rule"] != "library-contract-fixed" {
		t.Errorf("contract: %v", p)
	}
	p = ie.refusedWhole(t, "fresh", withProfiles(t, tierDoc, "", good), "k-library-new-name-00001", 422, "validation-failed")
	if p["rule"] != "profile-not-holding" || p["profile"] != "a-good" {
		t.Errorf("new name: %v", p)
	}
	var many []holderInput
	for i := range 65 {
		many = append(many, stale(fmt.Sprintf("p-%d", i)))
	}
	for k, profiles := range map[string][]holderInput{
		"k-library-shape-twice-0001": {good, good},
		"k-library-shape-nobase-001": {{Name: "a-good"}},
		"k-library-shape-badbase-01": {{"a-good", tier}},
		"k-library-shape-badname-01": {stale("Not A Name")},
		"k-library-shape-many-00001": many,
	} {
		ie.refusedWhole(t, "tier", withProfiles(t, tierCore, tier, profiles...), k, 400, "invalid-request")
	}
	// Control: 64 names pass the shape and reach the first profile's check.
	ie.refusedWhole(t, "tier", withProfiles(t, tierCore, tier, many[:64]...), "k-library-shape-64-000001", 409, "conflict")
	// Control: the good profile alone is saved.
	if rec := ie.save(author, "tier", withProfiles(t, tierCore, tier, good), "k-library-good-alone-001"); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// A fragment taken out and saved again takes the place of the old revision a profile still holds.
func TestLibrarySaveWithProfilesAfterTakeOut(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	one := ie.profiled(t, "one", tier)
	if rec := ie.takeOut(author, "tier", tier, "k-library-held-takeout-1"); rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var frg string
	if err := ie.db.QueryRow(`SELECT id FROM fragment WHERE owner = 'library' AND name = 'tier'`).Scan(&frg); err != nil {
		t.Fatal(err)
	}
	gone := heldAs(t, ie.do(ie.api, call{method: "GET", path: prefix + "/fragments/" + frg, token: author}), http.StatusOK)
	if gone.Revision != nil || !slices.Equal(gone.names(), []string{"one"}) || gone.HeldBy[0].FragmentRevision != tier {
		t.Fatalf("taken out: %+v", gone)
	}
	body, err := json.Marshal(map[string]any{"document": tierCore, "profiles": []holderInput{{"one", *one.Revision}}})
	if err != nil {
		t.Fatal(err)
	}
	back := heldAs(t, ie.save(author, "tier", string(body), "k-library-held-back-0001"), http.StatusOK)
	if pins := ie.pinsOf(t, back.Profiles[0].Revision); !slices.Equal(pins, []string{*back.Revision}) {
		t.Fatalf("pins %v", pins)
	}
}

// Both limits of a save with profiles.
func TestLibrarySaveWithProfilesTooLarge(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	large := func(name string, size int) string {
		return fmt.Sprintf("machine:\n  env:\n    %s: %s\n", name, strings.Repeat("x", size))
	}
	big := ie.pinned(t, "big", large("BIG", 500<<10), "v1.14", "")
	var holders []holderInput
	for i := range 9 {
		n := fmt.Sprintf("h-%d", i)
		holders = append(holders, holderInput{n, *ie.profiled(t, n, big).Revision})
	}
	p := ie.refusedWhole(t, "big", withProfiles(t, large("BIG", 500<<10), big, holders...), "k-library-total-large-01", 422, "validation-failed")
	if p["rule"] != "profiles-too-large" || p["path"] != "profiles" || p["profile"] != "h-8" {
		t.Fatalf("%v", p)
	}
	pins := []string{ie.pinned(t, "small", tierDoc, "v1.14", "")}
	for i := range 8 {
		pins = append(pins, ie.pinned(t, fmt.Sprintf("fill-%d", i), large(fmt.Sprintf("V%d", i), 500<<10), "v1.14", ""))
	}
	full := holderInput{"full", *ie.profiled(t, "full", pins...).Revision}
	p = ie.refusedWhole(t, "small", withProfiles(t, large("SMALL", 200<<10), pins[0], full), "k-library-one-large-0001", 422, "validation-failed")
	if p["rule"] != "profile-too-large" || p["profile"] != "full" {
		t.Fatalf("%v", p)
	}
	// Control: eight of the holders together fit.
	rec := ie.save(ie.human("h-author"), "big", withProfiles(t, large("BIG", 500<<10), big, holders[:8]...), "k-library-total-fits-001")
	got := heldAs(t, rec, http.StatusOK)
	if len(got.Profiles) != 8 {
		t.Fatalf("%+v", got.Profiles)
	}
	// The limits count the saved text, never the one it replaces: nine holders of 500 KiB pins take a
	// small text in their place.
	for i, saved := range got.Profiles {
		holders[i].BaseRevision = saved.Revision
	}
	rec = ie.save(ie.human("h-author"), "big", withProfiles(t, large("BIG", 1), *got.Revision, holders...), "k-library-total-small-001")
	if got := heldAs(t, rec, http.StatusOK); len(got.Profiles) != 9 {
		t.Fatalf("%+v", got.Profiles)
	}
}

// Two saves that name one profile with one base: one is refused and its fragment is not saved. A
// fragment save with a profile beside a save of that profile alone, in both orders, the same.
func TestLibrarySaveWithProfilesConcurrent(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	zone := ie.pinned(t, "zone", zoneDoc, "v1.14", "")
	for i, c := range []string{"two fragments", "fragment first", "profile first"} {
		p := ie.profiled(t, fmt.Sprintf("p-%d", i), tier, zone)
		tx, err := ie.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback() })
		mustExec(t, tx, `SELECT 1 FROM profile WHERE id = $1 FOR UPDATE`, p.ID)
		revisions := count(t, ie.db, `SELECT count(*) FROM fragment_revision`)
		profiles := count(t, ie.db, `SELECT count(*) FROM profile_revision`)
		put := func(path, body, k string) func() *httptest.ResponseRecorder {
			return func() *httptest.ResponseRecorder {
				return ie.do(ie.api, call{method: "PUT", path: path, token: author, key: k, body: body})
			}
		}
		saveTier := put(libraryPath("tier"), withProfiles(t, tierCore, tier, holderInput{p.Name, *p.Revision}), fmt.Sprintf("k-library-pair-tier-%d", i))
		var second func() *httptest.ResponseRecorder
		if c == "two fragments" {
			second = put(libraryPath("zone"), withProfiles(t, "machine:\n  nodeLabels:\n    zone: south\n", zone, holderInput{p.Name, *p.Revision}),
				fmt.Sprintf("k-library-pair-zone-%d", i))
		} else {
			second = put(profilePath(p.Name), pinsBody(t, *p.Revision, zone), fmt.Sprintf("k-library-pair-alone-%d", i))
		}
		one, two := saveTier, second
		if c == "profile first" {
			one, two = second, saveTier
		}
		first, then := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
		go func() { first <- one() }()
		waitForLockWaits(t, ie.db, 1)
		go func() { then <- two() }()
		waitForLockWaits(t, ie.db, 2)
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		won, lost := <-first, <-then
		if won.Code != http.StatusOK {
			t.Fatalf("%s: the first %d %s", c, won.Code, won.Body)
		}
		if pr := wantProblem(t, lost, http.StatusConflict, "conflict"); pr["rule"] != "stale-base" || pr["name"] != p.Name {
			t.Fatalf("%s: %v", c, pr)
		}
		wantFragments := 1
		if c == "profile first" {
			wantFragments = 0
		}
		if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision`); n != revisions+wantFragments {
			t.Fatalf("%s: %d fragment revisions, were %d", c, n, revisions)
		}
		if n := count(t, ie.db, `SELECT count(*) FROM profile_revision`); n != profiles+1 {
			t.Fatalf("%s: %d profile revisions, were %d", c, n, profiles)
		}
		if ie.logged("deadlocked") {
			t.Fatalf("%s: a deadlock was retried", c)
		}
		// The next case starts from the newest heads.
		if err := ie.db.QueryRow(`SELECT head_revision_id FROM fragment WHERE owner = 'library' AND name = 'tier'`).Scan(&tier); err != nil {
			t.Fatal(err)
		}
		if err := ie.db.QueryRow(`SELECT head_revision_id FROM fragment WHERE owner = 'library' AND name = 'zone'`).Scan(&zone); err != nil {
			t.Fatal(err)
		}
	}
}

// A profile that keeps a pin stored over either bound is not saved with a fragment, as alone (§3.1.2).
func TestLibrarySaveWithProfilesOverBound(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	kept := ie.pinned(t, "a", "machine:\n  env:\n    A: x\n", "v1.14", "")
	p := ie.profiled(t, "one", tier, kept)
	body := withProfiles(t, tierCore, tier, holderInput{"one", *p.Revision})
	deep := "machine:\n  sysctls:\n    a: " + strings.Repeat("[", 130) + overMarker + strings.Repeat("]", 130) + "\n"
	mustExec(t, ie.db, `ALTER TABLE fragment_revision DISABLE TRIGGER USER`)
	for k, text := range map[string]string{"k-library-held-oversized-1": oversized(), "k-library-held-overdeep-01": deep} {
		mustExec(t, ie.db, `UPDATE fragment_revision SET document = $2 WHERE id = $1`, kept, text)
		pr := ie.refusedWhole(t, "tier", body, k, 422, "validation-failed")
		if pr["rule"] != "profile-unreadable" || pr["profile"] != "one" || fmt.Sprint(pr["fragments"]) != "[a]" {
			t.Errorf("%s: %v", k, pr)
		}
	}
}

// A duplicate whose identical twin commits between its key lookup and its base checks answers as the
// twin did (§7.2), never stale-base; another key with a stale base is refused as before.
func TestLibrarySaveWithProfilesDuplicateInFlight(t *testing.T) {
	var between func()
	ie := newFragmentEnv(t, options{beforeHolders: func() {
		if f := between; f != nil {
			between = nil
			f()
		}
	}})
	author := ie.human("h-author")
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	p := ie.profiled(t, "one", tier)
	body := withProfiles(t, tierCore, tier, holderInput{"one", *p.Revision})
	var twin *httptest.ResponseRecorder
	var rows [5]int
	between = func() {
		twin = ie.save(author, "tier", body, "k-library-inflight-00001")
		rows = ie.libraryRows(t)
	}
	dup := ie.save(author, "tier", body, "k-library-inflight-00001")
	if twin == nil || twin.Code != http.StatusOK {
		t.Fatalf("the twin %+v", twin)
	}
	if dup.Code != http.StatusOK || dup.Body.String() != twin.Body.String() {
		t.Fatalf("the duplicate %d %s, the twin %s", dup.Code, dup.Body, twin.Body)
	}
	if now := ie.libraryRows(t); now != rows {
		t.Fatalf("the duplicate stored more: %v, was %v", now, rows)
	}
	// Another key, the fragment's base current and the profile's stale.
	saved := heldAs(t, twin, http.StatusOK)
	pr := ie.refusedWhole(t, "tier", withProfiles(t, tierCore, *saved.Revision, holderInput{"one", *p.Revision}),
		"k-library-inflight-00002", 409, "conflict")
	if pr["rule"] != "stale-base" || pr["profile"] != "one" {
		t.Fatalf("%v", pr)
	}
}

// Test 10: each reader sees the library profiles and those of the clusters they may read, and no
// more of another cluster's, in a read or in an answer of a save.
func TestLibraryHeldByOneState(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	zone := ie.pinned(t, "zone", zoneDoc, "v1.14", "")
	without := ie.profiled(t, "one", zone)
	token := ie.human("h-author")
	ie.savedProfile(t, ie.saveProfile(token, "one", pinsBody(t, *without.Revision, tier), "k-library-one-state-0001"), http.StatusOK)
	var head string
	if err := ie.db.QueryRow(`SELECT id FROM fragment WHERE name = 'tier' AND cluster IS NULL`).Scan(&head); err != nil {
		t.Fatal(err)
	}
	// The read waits for the profile table after it has read the fragment; the holder moves meanwhile.
	writer, err := ie.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Rollback() }()
	if _, err := writer.Exec(`LOCK TABLE profile IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- ie.do(ie.api, call{method: "GET", path: prefix + "/fragments/" + head, token: token})
	}()
	waitForLockWaits(t, ie.db, 1)
	if _, err := writer.Exec(`UPDATE profile SET head_revision_id = $1 WHERE name = 'one'`, *without.Revision); err != nil {
		t.Fatal(err)
	}
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := heldAs(t, <-done, http.StatusOK); !slices.Equal(got.names(), []string{"one"}) {
		t.Fatalf("heldBy %v of the state the fragment was read in; want one", got.names())
	}
}

func TestLibraryHeldByScope(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	ie.profiled(t, "shared", tier)
	other := id.New(id.Cluster)
	mustExec(t, ie.db, `INSERT INTO cluster (id, name, endpoint, contract, talos_cluster_id, created_at)
		VALUES ($1, 'other', 'https://other.test:6443', 'v1.14', 'MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=', now())`, other)
	var author string
	if err := ie.db.QueryRow(`SELECT author FROM fragment_revision WHERE id = $1`, tier).Scan(&author); err != nil {
		t.Fatal(err)
	}
	pinning := func(cluster, name string) (prf string) {
		t.Helper()
		prv := id.New(id.ProfileRevision)
		prf = id.New(id.Profile)
		tx, err := ie.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		mustExec(t, tx, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, $3, $4, now())`, prv, cluster, name, author)
		mustExec(t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision, library)
			VALUES ($1, $2, 0, $3, true)`, prv, cluster, tier)
		mustExec(t, tx, `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
			VALUES ($1, $2, 'cluster', $3, $4, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, prf, cluster, name, prv)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return prf
	}
	ofA, ofB := pinning(ie.cluster, "only-a"), pinning(other, "only-b")
	var frg string
	if err := ie.db.QueryRow(`SELECT id FROM fragment WHERE owner = 'library' AND name = 'tier'`).Scan(&frg); err != nil {
		t.Fatal(err)
	}
	token := ie.roleless()
	sees := func(who string, rec *httptest.ResponseRecorder, want []string, hidden ...string) {
		t.Helper()
		if got := heldAs(t, rec, http.StatusOK).names(); !slices.Equal(got, want) {
			t.Errorf("%s sees %v, want %v", who, got, want)
		}
		for _, h := range hidden {
			if strings.Contains(rec.Body.String(), h) {
				t.Errorf("%s: the answer holds %s: %s", who, h, rec.Body)
			}
		}
	}
	get := func() *httptest.ResponseRecorder {
		return ie.do(ie.api, call{method: "GET", path: prefix + "/fragments/" + frg, token: token})
	}
	g := ie.grant("h-viewer", auth.Viewer, ie.cluster)
	sees("a reader of A", get(), []string{"only-a", "shared"}, ofB, "only-b")
	ie.endGrant(g)
	g = ie.grant("h-viewer", auth.Viewer, other)
	sees("a reader of B", get(), []string{"only-b", "shared"}, ofA, "only-a")
	ie.endGrant(g)
	g = ie.grant("h-viewer", auth.Author)
	all := []string{"only-a", "only-b", "shared"}
	sees("the whole installation", get(), all)
	// A save needs the whole installation, so its answer and its replay hold every profile; a person who
	// has only a role on A is refused the replay, and gets no name with the refusal.
	const k = "k-library-scope-save-001"
	body := withProfiles(t, tierCore, tier)
	rec := ie.save(token, "tier", body, k)
	sees("a save", rec, all)
	sees("its replay", ie.save(token, "tier", body, k), all)
	ie.endGrant(g)
	g = ie.grant("h-viewer", auth.Author, ie.cluster)
	defer ie.endGrant(g)
	refused := ie.save(token, "tier", body, k)
	wantProblem(t, refused, http.StatusForbidden, "forbidden")
	if s := refused.Body.String(); strings.Contains(s, ofB) || strings.Contains(s, "only-b") {
		t.Errorf("the refusal holds B's profile: %s", s)
	}
}

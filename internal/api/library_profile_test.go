package api

// Saving a library profile (persistence-api.md §3.1.3, "A profile").

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/staging"
)

func profilePath(name string) string { return prefix + "/library/profiles/" + name }

// pinsBody is a profile save's body; an empty base is left out.
func pinsBody(t *testing.T, base string, pins ...string) string {
	t.Helper()
	m := map[string]any{"fragments": pins}
	if base != "" {
		m["baseRevision"] = base
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (ie *ingestEnv) saveProfile(token, name, body, k string) *httptest.ResponseRecorder {
	rec := ie.do(ie.api, call{method: "PUT", path: profilePath(name), token: token, key: k, body: body})
	ie.bodies = append(ie.bodies, rec.Body.String())
	return rec
}

func (ie *ingestEnv) takeOutProfile(token, name, base, k string) *httptest.ResponseRecorder {
	p := profilePath(name)
	if base != "" {
		p += "?baseRevision=" + base
	}
	return ie.do(ie.api, call{method: "DELETE", path: p, token: token, key: k})
}

// savedProfile checks a save's answer: the head as its GET gives it, with its ETag.
func (ie *ingestEnv) savedProfile(t *testing.T, rec *httptest.ResponseRecorder, status int) profileBody {
	t.Helper()
	b := decode[profileBody](t, rec, status)
	get := ie.do(ie.api, call{method: "GET", path: prefix + "/profiles/" + b.ID, token: ie.human("h-author")})
	if get.Code != http.StatusOK || get.Body.String() != rec.Body.String() || get.Header().Get("ETag") != rec.Header().Get("ETag") ||
		rec.Header().Get("ETag") == "" || b.Scope != scopeLibrary || b.Cluster != nil || b.Revision == nil || b.RevisionNumber == nil {
		t.Fatalf("save answered %s (ETag %q); the head reads %d %s (ETag %q)", rec.Body, rec.Header().Get("ETag"),
			get.Code, get.Body, get.Header().Get("ETag"))
	}
	return b
}

// pinned saves a library fragment over base and returns the revision it wrote.
func (ie *ingestEnv) pinned(t *testing.T, name, doc, contract, base string) string {
	t.Helper()
	key := fmt.Sprintf("k-pin-%x", sha256.Sum256([]byte(name+"\x00"+doc+"\x00"+contract+"\x00"+base)))[:40]
	rec := ie.save(ie.human("h-author"), name, saveBody(t, doc, contract, base), key)
	if rec.Code >= 300 {
		t.Fatalf("save of fragment %s: %d %s", name, rec.Code, rec.Body)
	}
	return *decode[fragmentBody](t, rec, rec.Code).Revision
}

// pinsOf are the revisions a profile revision holds, in order.
func (ie *ingestEnv) pinsOf(t *testing.T, prv string) []string {
	t.Helper()
	var s string
	if err := ie.db.QueryRow(`SELECT string_agg(fragment_revision, ',' ORDER BY position) FROM profile_revision_fragment
		WHERE revision = $1`, prv).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return strings.Split(s, ",")
}

const (
	tierDoc = "machine:\n  nodeLabels:\n    tier: edge\n"
	zoneDoc = "machine:\n  nodeLabels:\n    zone: north\n"
)

// Test 1: a save moves the head and writes its revision, pins, act and record; no fragment head,
// draft, adoption, release or machine row changes, and the provider is not written to.
func TestLibraryProfileSave(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	zone := ie.pinned(t, "zone", zoneDoc, "v1.14", "")
	old, _ := seedShared(t, ie, "old", "v1.13", true, false) // pins made for two Talos versions are accepted
	others := []string{"cluster", "machine", "draft", "draft_entry", "draft_source_entry", "library_adoption", "release",
		"release_machine", "release_source", "staging_claim", "operation", "fragment", "fragment_revision"}
	before, written := ie.rowsOf(t, others...), ie.rowsOf(t, "profile", "profile_revision", "profile_revision_fragment")

	body := pinsBody(t, "", zone, tier, old)
	rec := ie.saveProfile(author, "edge", body, "k-library-profile-012345")
	first := ie.savedProfile(t, rec, http.StatusCreated)
	if first.Name != "edge" || *first.RevisionNumber != 1 || first.HeadRevision != 1 ||
		rec.Header().Get("Location") != prefix+"/profiles/"+first.ID {
		t.Fatalf("a new name %+v, Location %q", first, rec.Header().Get("Location"))
	}
	if got := ie.pinsOf(t, *first.Revision); !slices.Equal(got, []string{zone, tier, old}) {
		t.Fatalf("pins %v", got)
	}
	if n := count(t, ie.db, `SELECT count(*) FROM act WHERE action = 'library.profile.save' AND role = 'author'
		AND $1 = ANY (subjects) AND $2 = ANY (subjects)`, first.ID, *first.Revision); n != 1 {
		t.Fatalf("%d acts", n)
	}

	next := ie.saveProfile(author, "edge", pinsBody(t, *first.Revision, tier), "k-library-profile-next01")
	if b := ie.savedProfile(t, next, http.StatusOK); b.ID != first.ID || *b.RevisionNumber != 2 || b.HeadRevision != 2 ||
		next.Header().Get("ETag") == rec.Header().Get("ETag") {
		t.Fatalf("the next save %+v", b)
	}

	// A repeat answers the record and writes nothing, also where the save would now be refused: the
	// record is read before any check.
	revisions := count(t, ie.db, `SELECT count(*) FROM profile_revision`)
	again := ie.saveProfile(author, "edge", body, "k-library-profile-012345")
	if again.Code != http.StatusCreated || again.Body.String() != rec.Body.String() || again.Header().Get("Idempotent-Replayed") != "true" ||
		count(t, ie.db, `SELECT count(*) FROM profile_revision`) != revisions {
		t.Fatalf("replay %d %v %s", again.Code, again.Header(), again.Body)
	}
	// The same key with a body that a check would refuse is another request.
	wantProblem(t, ie.saveProfile(author, "edge", pinsBody(t, "", id.New(id.FragmentRevision)), "k-library-profile-012345"),
		http.StatusUnprocessableEntity, "idempotency-key-reused")

	for table, rows := range ie.rowsOf(t, others...) {
		if rows != before[table] {
			t.Errorf("a save changed %s", table)
		}
	}
	for table, rows := range ie.rowsOf(t, "profile", "profile_revision", "profile_revision_fragment") {
		if rows == written[table] {
			t.Errorf("control: %s did not change", table)
		}
	}
}

// Test 6 and the pins' own rules: each refusal names what it is about and no value, and writes
// nothing; each has an accepted save beside it.
func TestLibraryProfileRules(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	const value = "bw-synthetic-profile-canary"
	env := func(name, v string) string { return "machine:\n  env:\n    " + name + ": " + v + "\n" }
	a := ie.pinned(t, "a", env("A", value), "v1.14", "")
	b := ie.pinned(t, "b", env("A", "other-"+value), "v1.14", "")
	equal := ie.pinned(t, "equal", env("A", value), "v1.14", "")
	beside := ie.pinned(t, "beside", env("B", value), "v1.14", "")
	gone := ie.pinned(t, "gone", "machine:\n  env:\n    A:\n      $patch: delete\n", "v1.14", "")
	beta := ie.pinned(t, "beta", "version: v1beta1\nmachine:\n  env:\n    C: "+value+"\n", "v1.14", "")
	alpha := ie.pinned(t, "alpha", "version: v1alpha1\nmachine:\n  env:\n    D: "+value+"\n", "v1.14", "")
	older := ie.pinned(t, "moved", env("E", "one"), "v1.14", "")
	newer := ie.pinned(t, "moved", env("E", "two"), "", older)
	seedShared(t, ie, "drafted", "v1.14", false, false)
	var drafted string
	if err := ie.db.QueryRow(`SELECT id FROM fragment_revision WHERE name = 'drafted' AND cluster IS NULL`).Scan(&drafted); err != nil {
		t.Fatal(err)
	}
	own := id.New(id.FragmentRevision) // a revision of one cluster's fragment
	mustExec(t, ie.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		SELECT $1, $2, 'own', 'cluster', 'machine: {}', author, '[]', now() FROM fragment_revision WHERE id = $3`, own, ie.cluster, a)

	rows := func() map[string]string {
		return ie.rowsOf(t, "profile", "profile_revision", "profile_revision_fragment", "act", "idempotency_record")
	}
	refused := func(t *testing.T, i int, want map[string]any, pins ...string) {
		t.Helper()
		before := rows()
		rec := ie.saveProfile(author, "p", pinsBody(t, "", pins...), fmt.Sprintf("k-library-rule-%06d", i))
		p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
		for member, v := range want {
			got, err := json.Marshal(p[member])
			if err != nil {
				t.Fatal(err)
			}
			exp, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(exp) {
				t.Errorf("%s %s; want %s", member, got, exp)
			}
		}
		if strings.Contains(rec.Body.String(), value) || ie.logged(value) {
			t.Errorf("the answer or a log holds a value: %s", rec.Body)
		}
		for table, r := range rows() {
			if r != before[table] {
				t.Errorf("a refusal changed %s", table)
			}
		}
	}
	overlap := func(pointer string, fragments ...string) map[string]any {
		return map[string]any{"rule": "profile-overlap", "profile": "p",
			"settings": []any{map[string]any{"document": "", "pointer": pointer, "fragments": fragments}}}
	}
	for i, c := range []struct {
		name string
		pins []string
		want map[string]any
	}{
		{"different values", []string{a, b}, overlap("/machine/env/A", "a", "b")},
		{"equal values", []string{equal, beside, a}, overlap("/machine/env/A", "equal", "a")},
		{"a delete against a value", []string{a, gone}, overlap("/machine/env/A", "a", "gone")},
		{"two versions", []string{alpha, beside, beta}, map[string]any{"rule": "profile-unreadable", "profile": "p",
			"fragments": []string{"alpha", "beta"}}},
		{"an older revision", []string{older}, map[string]any{"rule": "pin-not-head", "path": "fragments[0]", "revision": older}},
		{"an unpublished draft's revision", []string{a, drafted}, map[string]any{"rule": "pin-not-head", "path": "fragments[1]"}},
		{"two pins of one fragment", []string{older, newer}, map[string]any{"rule": "library-pin-conflict", "path": "fragments[1]",
			"fragment": "moved"}},
		{"a cluster's own revision", []string{a, own}, map[string]any{"path": "fragments[1]", "revision": own}},
		{"no such revision", []string{id.New(id.FragmentRevision)}, map[string]any{"path": "fragments[0]"}},
	} {
		t.Run(c.name, func(t *testing.T) { refused(t, i, c.want, c.pins...) })
	}
	for i, pins := range [][]string{{}, make([]string, 257), {a, a}, {"frg_x"}} {
		for j := range pins {
			if pins[j] == "" {
				pins[j] = id.New(id.FragmentRevision)
			}
		}
		wantProblem(t, ie.saveProfile(author, "p", pinsBody(t, "", pins...), fmt.Sprintf("k-library-form-%06d", i)),
			http.StatusBadRequest, "invalid-request")
	}
	// Control: different keys of one document, and the newest of each name.
	ie.savedProfile(t, ie.saveProfile(author, "p", pinsBody(t, "", a, beside, newer, alpha), "k-library-rule-accepted"),
		http.StatusCreated)
}

// The pinned texts hold at most 4 MiB together, counted before one is read.
func TestLibraryProfileTooLarge(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	// Each fragment holds one setting of its own of nearly 500 KiB.
	const marker = "bw-synthetic-large-canary-"
	var pins []string
	for i := range 9 {
		doc := fmt.Sprintf("machine:\n  env:\n    V%d: %s\n", i, strings.Repeat(marker, (500<<10)/len(marker)))
		pins = append(pins, ie.pinned(t, fmt.Sprintf("big-%d", i), doc, "v1.14", ""))
	}
	rec := ie.saveProfile(author, "big", pinsBody(t, "", pins...), "k-library-toolarge-01234")
	p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
	if p["rule"] != "profile-too-large" || p["path"] != "fragments" || strings.Contains(rec.Body.String(), marker) {
		t.Fatalf("%v %v", p["rule"], p["path"])
	}
	ie.savedProfile(t, ie.saveProfile(author, "big", pinsBody(t, "", pins[:8]...), "k-library-large-0123456"), http.StatusCreated)
}

// A base that is not the head's revision is stale-base, for a save and a removal.
func TestLibraryProfileStale(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	first := ie.savedProfile(t, ie.saveProfile(author, "edge", pinsBody(t, "", tier), "k-library-first-012345"), http.StatusCreated)
	other := ie.savedProfile(t, ie.saveProfile(author, "other", pinsBody(t, "", tier), "k-library-other-012345"), http.StatusCreated)
	for i, c := range []struct{ name, base string }{
		{"edge", ""}, {"edge", *other.Revision}, {"new-name", *first.Revision},
	} {
		p := wantProblem(t, ie.saveProfile(author, c.name, pinsBody(t, c.base, tier), fmt.Sprintf("k-library-stale-%06d", i)),
			http.StatusConflict, "conflict")
		if p["rule"] != "stale-base" || p["name"] != c.name {
			t.Errorf("%s from %q: %v", c.name, c.base, p)
		}
	}
}

// Test 7, the profile's half: a profile keeps a revision of a fragment that was taken out, no new
// profile takes it, and a taken-out profile is brought back by a save with no base.
func TestLibraryProfileTakeOut(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	zone := ie.pinned(t, "zone", zoneDoc, "v1.14", "")
	first := ie.savedProfile(t, ie.saveProfile(author, "edge", pinsBody(t, "", tier), "k-library-first-012345"), http.StatusCreated)
	if rec := ie.takeOut(author, "tier", tier, "k-library-tierout-01234"); rec.Code != http.StatusNoContent {
		t.Fatalf("take the fragment out: %d %s", rec.Code, rec.Body)
	}

	kept := ie.savedProfile(t, ie.saveProfile(author, "edge", pinsBody(t, *first.Revision, tier, zone), "k-library-kept-0123456"),
		http.StatusOK)
	p := wantProblem(t, ie.saveProfile(author, "fresh", pinsBody(t, "", tier), "k-library-fresh-012345"),
		http.StatusUnprocessableEntity, "validation-failed")
	if p["rule"] != "pin-not-head" {
		t.Fatalf("%v", p)
	}

	// A fragment that moved: the profile keeps the revision it holds, and drops it for good once it
	// saves without it.
	moved := ie.pinned(t, "zone", "machine:\n  nodeLabels:\n    zone: south\n", "", zone)
	ie.savedProfile(t, ie.saveProfile(author, "edge", pinsBody(t, *kept.Revision, tier, zone), "k-library-older-0123456"),
		http.StatusOK)

	var head string
	if err := ie.db.QueryRow(`SELECT head_revision_id FROM profile WHERE id = $1`, first.ID).Scan(&head); err != nil {
		t.Fatal(err)
	}
	for i, base := range []string{"", *first.Revision} {
		p := wantProblem(t, ie.takeOutProfile(author, "edge", base, fmt.Sprintf("k-library-unstale-%06d", i)),
			http.StatusConflict, "conflict")
		if p["rule"] != "stale-base" {
			t.Errorf("from %q: %v", base, p)
		}
	}
	wantProblem(t, ie.takeOutProfile(author, "no-such", head, "k-library-nosuch-01234"), http.StatusNotFound, "not-found")
	before := ie.rowsOf(t, "library_adoption", "profile_revision", "profile_revision_fragment", "fragment")
	const k = "k-library-remove-012345"
	rec := ie.takeOutProfile(author, "edge", head, k)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("take out: %d %q", rec.Code, rec.Body)
	}
	if again := ie.takeOutProfile(author, "edge", head, k); again.Code != http.StatusNoContent ||
		again.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay: %d %v", again.Code, again.Header())
	}
	wantProblem(t, ie.takeOutProfile(author, "edge", head, "k-library-gone-0123456"), http.StatusNotFound, "not-found")
	for table, rows := range ie.rowsOf(t, "library_adoption", "profile_revision", "profile_revision_fragment", "fragment") {
		if rows != before[table] {
			t.Errorf("taking out changed %s", table)
		}
	}
	if n := count(t, ie.db, `SELECT count(*) FROM profile p, act a WHERE p.id = $1 AND p.head_revision_id IS NULL
		AND p.head_revision = 4 AND a.action = 'library.profile.remove' AND p.id = ANY (a.subjects)`, first.ID); n != 1 {
		t.Fatal("the head did not stay with no revision, or no act")
	}

	// Brought back with no base. What it held is gone with the head: only the newest is taken.
	p = wantProblem(t, ie.saveProfile(author, "edge", pinsBody(t, head, moved), "k-library-oldbase-01234"),
		http.StatusConflict, "conflict")
	if p["rule"] != "stale-base" {
		t.Fatalf("%v", p)
	}
	p = wantProblem(t, ie.saveProfile(author, "edge", pinsBody(t, "", zone), "k-library-oldpin-012345"),
		http.StatusUnprocessableEntity, "validation-failed")
	if p["rule"] != "pin-not-head" {
		t.Fatalf("%v", p)
	}
	back := ie.savedProfile(t, ie.saveProfile(author, "edge", pinsBody(t, "", moved), "k-library-back-0123456"), http.StatusOK)
	if back.ID != first.ID || back.HeadRevision != 5 {
		t.Fatalf("brought back %+v", back)
	}
}

// takenOutProfile is a profile that was saved and taken out: its head's id.
func (ie *ingestEnv) takenOutProfile(t *testing.T, name, pin string) string {
	t.Helper()
	author := ie.human("h-author")
	b := ie.savedProfile(t, ie.saveProfile(author, name, pinsBody(t, "", pin), "k-library-seed-"+name+"-0001"), http.StatusCreated)
	if rec := ie.takeOutProfile(author, name, *b.Revision, "k-library-seed-"+name+"-0002"); rec.Code != http.StatusNoContent {
		t.Fatalf("take out: %d %s", rec.Code, rec.Body)
	}
	return b.ID
}

// Test 3: of two saves with one base, of two creations of one new name, and of two saves that bring
// one name back, one is refused.
func TestLibraryProfileConcurrent(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	tier := ie.pinned(t, "tier", tierDoc, "v1.14", "")
	first := ie.savedProfile(t, ie.saveProfile(author, "edge", pinsBody(t, "", tier), "k-library-first-012345"), http.StatusCreated)
	gone := ie.takenOutProfile(t, "gone", tier)
	const row = `SELECT 1 FROM profile WHERE id = $1 FOR UPDATE`
	for _, c := range []struct {
		name, base, hold, arg string
		want                  []int
	}{
		{"edge", *first.Revision, row, first.ID, []int{http.StatusOK, http.StatusConflict}},
		{"made", "", `SELECT pg_advisory_xact_lock(1651995254, hashtext('profile/library/' || $1::text))`, "made",
			[]int{http.StatusCreated, http.StatusConflict}},
		{"gone", "", row, gone, []int{http.StatusOK, http.StatusConflict}},
	} {
		revisions := count(t, ie.db, `SELECT count(*) FROM profile_revision`)
		tx, err := ie.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback() })
		mustExec(t, tx, c.hold, c.arg)
		codes := make(chan int, 2)
		for _, k := range []string{"k-library-" + c.name + "-one-0123", "k-library-" + c.name + "-two-0123"} {
			body := pinsBody(t, c.base, tier)
			go func() {
				codes <- ie.do(ie.api, call{method: "PUT", path: profilePath(c.name), token: author, key: k, body: body}).Code
			}()
		}
		waitForLockWaits(t, ie.db, 2)
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		got := []int{<-codes, <-codes}
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Fatalf("%s: %v; want %v", c.name, got, c.want)
		}
		if n := count(t, ie.db, `SELECT count(*) FROM profile_revision`); n != revisions+1 {
			t.Fatalf("%s: %d revisions, were %d", c.name, n, revisions)
		}
	}
}

// A fragment save beside a profile save that pins the fragment's newest revision: the profile save
// that comes second finds the head moved.
func TestLibraryProfileMeetsFragmentSave(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	for i, fragmentFirst := range []bool{true, false} {
		name := fmt.Sprintf("tier-%d", i)
		tier := ie.pinned(t, name, tierDoc, "v1.14", "")
		tx, err := ie.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback() })
		mustExec(t, tx, `SELECT 1 FROM fragment WHERE owner = 'library' AND name = $1 FOR UPDATE`, name)
		fragment, profile := make(chan int, 1), make(chan *httptest.ResponseRecorder, 1)
		moved, body := saveBody(t, zoneDoc, "", tier), pinsBody(t, "", tier)
		save := func() {
			fragment <- ie.do(ie.api, call{method: "PUT", path: libraryPath(name), token: author, key: "k-library-beside-f-" + name, body: moved}).Code
		}
		pin := func() {
			profile <- ie.do(ie.api, call{method: "PUT", path: profilePath(name), token: author, key: "k-library-beside-p-" + name, body: body})
		}
		one, two := save, pin
		if !fragmentFirst {
			one, two = pin, save
		}
		go one()
		waitForLockWaits(t, ie.db, 1)
		go two()
		waitForLockWaits(t, ie.db, 2)
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		code, rec := <-fragment, <-profile
		if code != http.StatusOK {
			t.Fatalf("fragment save %d", code)
		}
		if fragmentFirst {
			if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["rule"] != "pin-not-head" {
				t.Fatalf("%v", p)
			}
		} else if rec.Code != http.StatusCreated {
			t.Fatalf("profile save %d %s", rec.Code, rec.Body)
		}
		if ie.logged("deadlocked") {
			t.Fatal("a deadlock was retried")
		}
	}
}

// Test 4: a profile save and a publication that holds a library entry of the name, held at one lock
// in both orders: one moves the head, the other is refused, and neither deadlocks.
func TestLibraryProfileMeetsPublication(t *testing.T) {
	for _, state := range []string{"a head", "a new name", "taken out"} {
		for _, saveFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, save first %v", state, saveFirst), func(t *testing.T) {
				p := newPublishEnv(t)
				saver := p.buildWith(deps{ing: &fakeIngester{latest: 1}, timers: testTimers, runs: &sync.WaitGroup{}, owner: p.owner}, options{})
				frv := p.sharedFragment("ntp").newer
				base, head := "", ""
				switch state {
				case "a head":
					head, base = p.adoptedSharedProfile("set", frv)
					p.share("profile", "set", p.sharedProfileRevision("set", frv), 1, 3)
				case "taken out":
					head = id.New(id.Profile)
					p.sharedProfileRevision("set", frv)
					mustExec(t, p.db, `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
						VALUES ($1, NULL, 'library', 'set', NULL, 2, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, head)
					p.share("profile", "set", p.sharedProfileRevision("set", frv), 2, nil)
				default:
					p.share("profile", "set", p.sharedProfileRevision("set", frv), nil, nil)
				}
				p.selectToo([]string{"set"})
				p.compiled()
				// A head there is, both lock. A new name's two inserts meet: the first is held with its
				// head inserted, a save at the act order's lock and a publication before its commit.
				reached, let := make(chan struct{}), make(chan struct{})
				var release func() error
				switch {
				case head != "":
					tx, err := p.db.Begin()
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = tx.Rollback() })
					mustExec(t, tx, `SELECT 1 FROM profile WHERE id = $1 FOR UPDATE`, head)
					release = tx.Rollback
				case saveFirst:
					release = holdActOrder(t, p.db).Rollback
				default:
					p.a.o.stopAt = func(step string) bool {
						if step == "publish-commit" {
							close(reached)
							<-let
						}
						return false
					}
					open := sync.OnceFunc(func() { close(let) })
					t.Cleanup(open)
					release = func() error { open(); return nil }
				}
				saved, published := make(chan *httptest.ResponseRecorder, 1), make(chan *refusal, 1)
				body, token := pinsBody(t, base, frv), p.human("h-author")
				save := func() {
					saved <- p.do(saver, call{method: "PUT", path: profilePath("set"), token: token, key: "k-library-race-0123456", body: body})
				}
				publish := func() {
					_, ref, err := p.a.publishCommit(t.Context(), p.job, p.unit)
					if err != nil {
						t.Errorf("publishCommit: %v", err)
					}
					published <- ref
				}
				one, two := save, publish
				if !saveFirst {
					one, two = publish, save
				}
				waiting := 1
				go one()
				if head == "" && !saveFirst {
					select {
					case <-reached:
					case <-time.After(10 * time.Second):
						t.Fatal("the publication did not reach its commit")
					}
				} else {
					waitForLockWaits(t, p.db, 1)
					waiting = 2
				}
				go two()
				waitForLockWaits(t, p.db, waiting)
				if err := release(); err != nil {
					t.Fatal(err)
				}
				rec, ref := <-saved, <-published
				if saveFirst {
					if rec.Code >= 300 || ref == nil || ref.status != http.StatusConflict || ref.code != "stale-input" {
						t.Fatalf("save %d %s, publication %+v", rec.Code, rec.Body, ref)
					}
				} else if pr := wantProblem(t, rec, http.StatusConflict, "conflict"); ref != nil || pr["rule"] != "stale-base" {
					t.Fatalf("save %v, publication %+v", pr, ref)
				}
				if p.logged("deadlocked") {
					t.Fatal("a deadlock was retried")
				}
			})
		}
	}
}

// A draft publishes a profile whose fragments give one setting, as before: the draft route has no
// such rule. Saved again in the library it is refused (§3.1.3).
func TestLibraryProfileFromADraft(t *testing.T) {
	d := newDraftEnv(t)
	runs := &sync.WaitGroup{}
	t.Cleanup(runs.Wait)
	owner := staging.Owner{ID: "a/1/library-profile", Epoch: epoch(t, d.db)}
	api := d.buildWith(deps{ing: &fakeIngester{latest: 1}, owner: owner, timers: testTimers, runs: runs}, options{})
	author := d.human("h-importer")
	etag := d.etag
	put := func(path, k, body string) string {
		entry := updated(t, &etag, d.do(api, call{method: "PUT", path: prefix + "/drafts/" + d.draft + path, token: author,
			key: k, ifMatch: etag, body: body}))
		frv, _ := entry["revision"].(string)
		return frv
	}
	var pins []string
	for _, name := range []string{"one", "two"} {
		pins = append(pins, put("/fragments/"+name, "k-fragment-clash-"+name+"-1", `{"scope":"library","contract":"v1.14","layer":"cluster",`+
			`"document":"machine:\n  env:\n    BW_SHARED_TIER: edge\n","marks":[]}`))
	}
	list, err := json.Marshal(pins)
	if err != nil {
		t.Fatal(err)
	}
	put("/profiles/pair", "k-profile-clash-01234", `{"scope":"library","fragments":`+string(list)+`}`)
	// A declared embedded document, whose comment reads as a reference where the declaration is lost.
	manifest := put("/fragments/manifest", "k-fragment-manifest-01", `{"scope":"library","contract":"v1.14","layer":"cluster",`+
		`"document":"cluster:\n  inlineManifests:\n    - name: a\n      contents: |\n        # !bwref example\n        kind: ConfigMap\n",`+
		`"marks":[],"declarations":{"embedded":[{"path":"doc[0]/cluster/inlineManifests/0/contents","format":"yaml"}]}}`)
	put("/profiles/shown", "k-profile-manifest-012", `{"scope":"library","fragments":["`+manifest+`"]}`)
	mustExec(t, d.db, `UPDATE draft SET revision = 1 WHERE id = $1`, d.draft)
	b := buildOn(t, d)
	b.selectToo([]string{"pair"}) // nothing selects "shown", whose text no publication composes
	u, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
	}
	b.unit = u
	b.publishEnv.published()

	var head string
	if err := d.db.QueryRow(`SELECT head_revision_id FROM profile WHERE owner = 'library' AND name = 'pair'`).Scan(&head); err != nil {
		t.Fatal(err)
	}
	p := wantProblem(t, d.do(api, call{method: "PUT", path: profilePath("pair"), token: author, key: "k-library-clash-012345",
		body: pinsBody(t, head, pins...)}), http.StatusUnprocessableEntity, "validation-failed")
	if p["rule"] != "profile-overlap" {
		t.Fatalf("%v", p)
	}
	if err := d.db.QueryRow(`SELECT head_revision_id FROM profile WHERE owner = 'library' AND name = 'shown'`).Scan(&head); err != nil {
		t.Fatal(err)
	}
	if rec := d.do(api, call{method: "PUT", path: profilePath("shown"), token: author, key: "k-library-shown-012345",
		body: pinsBody(t, head, manifest)}); rec.Code != http.StatusOK {
		t.Fatalf("a pin with a declared embedded document: %d %s", rec.Code, rec.Body)
	}
}

// Test 8: as for a fragment, a person needs author on the whole installation and a service
// publisher.
func TestLibraryProfileRoles(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	body := pinsBody(t, "", ie.pinned(t, "tier", tierDoc, "v1.14", ""))
	person := ie.human("h-viewer")
	ie.grant("h-viewer", auth.Author, ie.cluster)
	service := func(name string, role auth.Role) string {
		return ie.issueService(name, []auth.Role{role}, nil, auth.DefaultExpiry).Token
	}
	for i, token := range []string{person, service("library-author", auth.Author)} {
		wantProblem(t, ie.saveProfile(token, "refused", body, fmt.Sprintf("k-library-refused-%06d", i)), http.StatusForbidden, "forbidden")
		wantProblem(t, ie.takeOutProfile(token, "refused", "", fmt.Sprintf("k-library-unrefused-%06d", i)), http.StatusForbidden, "forbidden")
	}
	if rec := ie.saveProfile(service("library-publisher", auth.Publisher), "by-service", body, "k-library-service-0123"); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	ie.grant("h-viewer", auth.Author)
	ie.savedProfile(t, ie.saveProfile(person, "by-person", body, "k-library-person-01234"), http.StatusCreated)
}

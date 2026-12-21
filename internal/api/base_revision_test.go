package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// A draft write that takes a base from a head names the head's revision its author read
// (persistence-api.md §3.1, baseRevision), so a revision published since is never overwritten
// unseen (ginsys/bronzeward#1366). The cases speak HTTP and SQL alone.

// baseEnv is a fragment env whose draftEnv seeds revisions and heads, as publication would.
type baseEnv struct {
	*ingestEnv
	seed *draftEnv
}

func newBaseEnv(t *testing.T) *baseEnv {
	t.Helper()
	ie := newFragmentEnv(t, options{})
	d := &draftEnv{env: ie.env, cluster: ie.cluster, machine: ie.machine, draft: ie.draft, seed: id.New(id.Principal)}
	mustExec(t, ie.db, `INSERT INTO principal (id, kind, iss, sub, created_at) VALUES ($1, 'human', 'https://idp.test', 'seed', now())`, d.seed)
	return &baseEnv{ingestEnv: ie, seed: d}
}

// send is one draft entry write under the env's ETag; a 200 moves it.
func (b *baseEnv) send(method, part, body, k string) *httptest.ResponseRecorder {
	rec := b.do(b.api, call{method: method, path: prefix + "/drafts/" + b.draft + part, token: b.human("h-author"), key: k,
		ifMatch: b.etag, body: body})
	if rec.Code == http.StatusOK {
		b.etag = rec.Header().Get("ETag")
	}
	return rec
}

// based is body with the baseRevision member, or body itself for "".
func based(body, base string) string {
	switch {
	case base == "":
		return body
	case body == "{}":
		return `{"baseRevision":"` + base + `"}`
	}
	return `{"baseRevision":"` + base + `",` + body[1:]
}

// baseCase is one kind of write over one head. head seeds the head at a first revision; publish
// moves it to a second one, as another author's publication would, or removes it; write is the
// author's write, naming base as the revision read ("" for none).
type baseCase struct {
	name, table, member string // member names the refused source: name or machine
	prefix              id.Prefix
	setup               func(b *baseEnv) (head, first, second string)
	write               func(b *baseEnv, base, k string) *httptest.ResponseRecorder
}

func baseCases(t *testing.T) []baseCase {
	fragmentSetup := func(b *baseEnv) (string, string, string) {
		first := b.seed.fragmentRevision(b.cluster, "registries", "cluster")
		second := b.seed.fragmentRevision(b.cluster, "registries", "cluster")
		return b.seed.fragmentHead("registries", "cluster", first, 1), first, second
	}
	profileSetup := func(b *baseEnv) (string, string, string) {
		pin := b.seed.fragmentRevision(b.cluster, "pinned", "cluster")
		b.seed.fragmentHead("pinned", "cluster", pin, 1)
		prf := b.seed.profileHead("workers", 1, pin)
		var first string
		if err := b.db.QueryRow(`SELECT head_revision_id FROM profile WHERE id = $1`, prf).Scan(&first); err != nil {
			t.Fatal(err)
		}
		second := id.New(id.ProfileRevision)
		mustExec(t, b.db, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, 'workers', $3, now())`,
			second, b.cluster, b.seed.seed)
		return prf, first, second
	}
	assignmentSetup := func(b *baseEnv) (string, string, string) {
		var revs [2]string
		for i := range revs {
			revs[i] = id.New(id.AssignmentRevision)
			mustExec(t, b.db, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`,
				revs[i], b.cluster, b.machine, b.seed.seed)
		}
		asg := id.New(id.Assignment)
		mustExec(t, b.db, `INSERT INTO assignment (id, cluster, machine, head_revision_id, head_revision, etag_token, created_at)
			VALUES ($1, $2, $3, $4, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, asg, b.cluster, b.machine, revs[0])
		return asg, revs[0], revs[1]
	}
	removal := func(part func(b *baseEnv) string) func(*baseEnv, string, string) *httptest.ResponseRecorder {
		return func(b *baseEnv, base, k string) *httptest.ResponseRecorder {
			p := part(b)
			if base != "" {
				p += "?baseRevision=" + base
			}
			return b.send("DELETE", p, "", k)
		}
	}
	return []baseCase{
		{name: "fragment", table: "fragment", member: "name", prefix: id.FragmentRevision, setup: fragmentSetup,
			write: func(b *baseEnv, base, k string) *httptest.ResponseRecorder {
				body := fragmentPut(t, "cluster", "machine:\n  nodeLabels:\n    tier: edge\n", []string{}, nil)
				return b.send("PUT", "/fragments/registries", based(body, base), k)
			}},
		{name: "profile", table: "profile", member: "name", prefix: id.ProfileRevision, setup: profileSetup,
			write: func(b *baseEnv, base, k string) *httptest.ResponseRecorder {
				var pin string
				if err := b.db.QueryRow(`SELECT head_revision_id FROM fragment WHERE cluster = $1 AND name = 'pinned'`, b.cluster).Scan(&pin); err != nil {
					t.Fatal(err)
				}
				return b.send("PUT", "/profiles/workers", based(`{"fragments":["`+pin+`"]}`, base), k)
			}},
		{name: "assignment", table: "assignment", member: "machine", prefix: id.AssignmentRevision, setup: assignmentSetup,
			write: func(b *baseEnv, base, k string) *httptest.ResponseRecorder {
				return b.send("PUT", "/assignments/"+b.machine, based(`{}`, base), k)
			}},
		{name: "fragment removal", table: "fragment", member: "name", prefix: id.FragmentRevision, setup: fragmentSetup,
			write: removal(func(*baseEnv) string { return "/fragments/registries" })},
		{name: "profile removal", table: "profile", member: "name", prefix: id.ProfileRevision, setup: profileSetup,
			write: removal(func(*baseEnv) string { return "/profiles/workers" })},
		{name: "assignment removal", table: "assignment", member: "machine", prefix: id.AssignmentRevision, setup: assignmentSetup,
			write: removal(func(b *baseEnv) string { return "/assignments/" + b.machine })},
	}
}

// staleBase checks a refusal of a write whose author did not read the head's current revision: the
// source and its head named, no revision identifier of the head's in the answer, no entry written
// and the draft not moved.
func (b *baseEnv) staleBase(t *testing.T, rec *httptest.ResponseRecorder, member, head, current, etag string) {
	t.Helper()
	p := wantProblem(t, rec, http.StatusConflict, "conflict")
	// A fragment write's refusal names its ingestion, and a 409 naming an ingestion and no draft is
	// what a client waits on as a first request still ingesting (client-contracts.md §8.4 item 2).
	if p["rule"] != "stale-base" || p["head"] != head || p[member] == nil || p["draft"] != b.draft {
		t.Fatalf("problem %v; want rule stale-base naming %s, head %s and the draft", p, member, head)
	}
	if current != "" && strings.Contains(rec.Body.String(), current) {
		t.Fatalf("the refusal gives the current revision: %s", rec.Body)
	}
	if n := count(t, b.db, `SELECT count(*) FROM draft_source_entry WHERE draft = $1`, b.draft); n != 0 {
		t.Fatalf("the refused write left %d entries", n)
	}
	if got := b.currentETag(t); got != etag {
		t.Fatalf("the refused write moved the draft from %s to %s", etag, got)
	}
}

// accepted checks a 200 whose entry has the head's counter as base (0: absent).
func accepted(t *testing.T, rec *httptest.ResponseRecorder, base int) {
	t.Helper()
	e := decode[sourceUpdate](t, rec, http.StatusOK).Entry
	if base == 0 && e.Base != nil || base != 0 && (e.Base == nil || *e.Base != base) {
		t.Fatalf("entry %+v; want base %d", e, base)
	}
}

// The two authors of ginsys/bronzeward#1366: both read revision 1, the first one's revision 2 is
// published, and the second then saves for the first time. Their text was written from revision 1,
// so the save is refused; so is a client that names no revision. The revision published, once
// named, is accepted with its counter as the base.
func TestFirstSaveNamesTheRevisionRead(t *testing.T) {
	for _, c := range baseCases(t) {
		t.Run(c.name, func(t *testing.T) {
			b := newBaseEnv(t)
			head, first, second := c.setup(b)
			mustExec(t, b.db, `UPDATE `+c.table+` SET head_revision_id = $2, head_revision = 2 WHERE id = $1`, head, second)
			etag := b.etag
			// A client that names nothing comes first: before baseRevision it was accepted, with base 2.
			b.staleBase(t, c.write(b, "", "k-base-absent-0123456789"), c.member, head, second, etag)
			b.staleBase(t, c.write(b, first, "k-base-stale-0123456789"), c.member, head, second, etag)
			accepted(t, c.write(b, second, "k-base-current-0123456789"), 2)
		})
	}
}

// A head with no revision, removed or never published, is "none": no member is right, and a
// revision read before the removal is stale.
func TestFirstSaveOverARemovedHead(t *testing.T) {
	for _, c := range baseCases(t)[:3] {
		t.Run(c.name, func(t *testing.T) {
			b := newBaseEnv(t)
			head, first, _ := c.setup(b)
			mustExec(t, b.db, `UPDATE `+c.table+` SET head_revision_id = NULL, head_revision = 2 WHERE id = $1`, head)
			b.staleBase(t, c.write(b, first, "k-base-gone-0123456789"), c.member, head, "", b.etag)
			accepted(t, c.write(b, "", "k-base-none-0123456789"), 2)
		})
	}
}

// A name with no head takes no baseRevision; one that is named is a revision of no head.
func TestFirstSaveOfANewName(t *testing.T) {
	b := newBaseEnv(t)
	p := wantProblem(t, b.send("PUT", "/assignments/"+b.machine, based(`{}`, id.New(id.AssignmentRevision)), "k-base-new-named-0123456789"),
		http.StatusConflict, "conflict")
	if p["rule"] != "stale-base" {
		t.Fatalf("problem %v", p)
	}
	accepted(t, b.send("PUT", "/assignments/"+b.machine, `{}`, "k-base-new-0123456789"), 0)
}

// An existing cluster entry keeps the base it was first written over, so a later write is not
// compared: publication refuses it as stale (§4.2). A guard: it passed before baseRevision.
func TestLaterWriteKeepsTheEntryBase(t *testing.T) {
	for _, c := range baseCases(t)[:3] {
		t.Run(c.name, func(t *testing.T) {
			b := newBaseEnv(t)
			head, first, second := c.setup(b)
			accepted(t, c.write(b, first, "k-base-first-0123456789"), 1)
			mustExec(t, b.db, `UPDATE `+c.table+` SET head_revision_id = $2, head_revision = 2 WHERE id = $1`, head, second)
			accepted(t, c.write(b, "", "k-base-later-0123456789"), 1)
			accepted(t, c.write(b, first, "k-base-later-named-0123456789"), 1)
		})
	}
}

// A shared entry takes its base at every write (§3.1.1), so every write names the revision read:
// a second save, or removal, of the same draft after another publication moved the shared head is
// refused, where it took the new counter without a word.
func TestSharedWriteNamesTheRevisionRead(t *testing.T) {
	b := newBaseEnv(t)
	first, frg := b.seed.sharedRows("ntp", true, 3)
	body := func(base string) string {
		return based(`{"scope":"library","contract":"v1.14",`+fragmentPut(t, "cluster", "machine:\n  nodeLabels:\n    tier: edge\n", []string{}, nil)[1:], base)
	}
	del := func(base, k string) *httptest.ResponseRecorder {
		q := "/fragments/ntp?scope=library"
		if base != "" {
			q += "&baseRevision=" + base
		}
		return b.send("DELETE", q, "", k)
	}
	refused := func(rec *httptest.ResponseRecorder, entryBase int) {
		t.Helper()
		p := wantProblem(t, rec, http.StatusConflict, "conflict")
		if p["rule"] != "stale-base" || p["head"] != frg {
			t.Fatalf("problem %v", p)
		}
		if n := count(t, b.db, `SELECT count(*) FROM draft_source_entry WHERE draft = $1 AND base = $2`, b.draft, entryBase); n != 1 {
			t.Fatalf("the refused write changed the entry of base %d", entryBase)
		}
		if b.currentETag(t) != b.etag {
			t.Fatal("the refused write moved the draft")
		}
	}
	wantProblem(t, b.send("PUT", "/fragments/ntp", body(""), "k-shared-absent-0123456789"), http.StatusConflict, "conflict")
	accepted(t, b.send("PUT", "/fragments/ntp", body(first), "k-shared-first-0123456789"), 3)
	second := (&publishEnv{draftEnv: b.seed}).sharedRevision("ntp")
	mustExec(t, b.db, `UPDATE fragment SET head_revision_id = $2, head_revision = 4 WHERE id = $1`, frg, second)
	refused(b.send("PUT", "/fragments/ntp", body(first), "k-shared-stale-0123456789"), 3)
	refused(del(first, "k-shared-del-stale-0123456789"), 3)
	refused(del("", "k-shared-del-absent-0123456789"), 3)
	accepted(t, b.send("PUT", "/fragments/ntp", body(second), "k-shared-second-0123456789"), 4)
	accepted(t, del(second, "k-shared-del-0123456789"), 4)

	// A shared profile is held to the same rule.
	pin := `{"scope":"library","fragments":["` + second + `"]}`
	accepted(t, b.send("PUT", "/profiles/shared-set", pin, "k-shared-profile-0123456789"), 0)
	wantProblem(t, b.send("PUT", "/profiles/shared-set", based(pin, id.New(id.ProfileRevision)), "k-shared-profile-named-0123456789"),
		http.StatusConflict, "conflict")
}

// baseRevision is a revision identifier of the route's kind, given once: anything else is 400.
func TestBaseRevisionForm(t *testing.T) {
	for _, c := range baseCases(t) {
		t.Run(c.name, func(t *testing.T) {
			b := newBaseEnv(t)
			c.setup(b)
			other := id.New(id.ProfileRevision)
			if c.prefix == id.ProfileRevision {
				other = id.New(id.FragmentRevision)
			}
			for i, bad := range []string{other, "1", "not-an-identifier"} {
				wantProblem(t, c.write(b, bad, "k-base-form-"+strings.Repeat("a", i+1)+"-0123456789"), http.StatusBadRequest, "invalid-request")
			}
		})
	}
	b := newBaseEnv(t)
	for name, body := range map[string]string{"null": `{"baseRevision":null}`, "empty": `{"baseRevision":""}`} {
		if rec := b.send("PUT", "/assignments/"+b.machine, body, "k-base-form-"+name+"-0123456789"); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s; want 400", name, rec.Code, rec.Body)
		}
	}
	asr := id.New(id.AssignmentRevision)
	for name, query := range map[string]string{"empty": "?baseRevision=", "twice": "?baseRevision=" + asr + "&baseRevision=" + asr,
		"scope of an assignment": "?scope=cluster", "another": "?baseRevision=" + asr + "&x=1"} {
		wantProblem(t, b.send("DELETE", "/assignments/"+b.machine+query, "", "k-base-query-"+strings.ReplaceAll(name, " ", "-")+"-0123456789"),
			http.StatusBadRequest, "invalid-request")
	}
}

// The member and the query are part of the request: the same key with another baseRevision is
// refused as reused, and the same one replays. A refused fragment write abandons its claim.
func TestBaseRevisionIsFingerprinted(t *testing.T) {
	for _, c := range baseCases(t) {
		t.Run(c.name, func(t *testing.T) {
			b := newBaseEnv(t)
			_, first, second := c.setup(b)
			before := b.etag
			rec := c.write(b, first, "k-base-fingerprint-0123456789")
			if rec.Code != http.StatusOK {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			b.etag = before
			if again := c.write(b, first, "k-base-fingerprint-0123456789"); again.Code != http.StatusOK || again.Body.String() != rec.Body.String() {
				t.Fatalf("replay %d %s", again.Code, again.Body)
			}
			b.etag = before
			wantProblem(t, c.write(b, second, "k-base-fingerprint-0123456789"), http.StatusUnprocessableEntity, "idempotency-key-reused")
		})
	}
	b := newBaseEnv(t)
	c := baseCases(t)[0]
	_, first, _ := c.setup(b)
	rec := c.write(b, "", "k-base-claim-0123456789")
	wantProblem(t, rec, http.StatusConflict, "conflict")
	if n := count(t, b.db, `SELECT count(*) FROM staging_claim WHERE draft = $1 AND state <> 'abandoned'`, b.draft); n != 0 {
		t.Fatalf("%d claims of the refused write not abandoned", n)
	}
	if again := c.write(b, "", "k-base-claim-0123456789"); again.Code != rec.Code || again.Body.String() != rec.Body.String() {
		t.Fatalf("replay %d %s", again.Code, again.Body)
	}
	accepted(t, c.write(b, first, "k-base-claim-first-0123456789"), 1)
}

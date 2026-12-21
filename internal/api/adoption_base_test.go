package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// A draft write that takes its base from the cluster's adoption names the library revision that
// adoption held when its author read it (persistence-api.md §3.1.1, adoptedRevision), so an
// adoption moved since is never replaced unseen (ginsys/bronzeward#1366). The cases speak HTTP and
// SQL alone.

// adoptionBaseEnv is a draft of a cluster that adopts the shared fragment ntp at its older
// revision, as a first publication left it.
type adoptionBaseEnv struct {
	*baseEnv
	p *publishEnv
	f sharedFragment
}

func newAdoptionBaseEnv(t *testing.T) *adoptionBaseEnv {
	t.Helper()
	b := newBaseEnv(t)
	p := &publishEnv{draftEnv: b.seed}
	return &adoptionBaseEnv{baseEnv: b, p: p, f: p.sharedFragment("ntp")}
}

// adoptsAt seeds the cluster's adoption of ntp at revision (nil: removed) and counter.
func (a *adoptionBaseEnv) adoptsAt(revision any, counter int) {
	a.t().Helper()
	a.p.adopt("fragment", "ntp", a.f.head, revision, counter)
}

// moveTo is another author's publication moving the adoption to revision at counter.
func (a *adoptionBaseEnv) moveTo(revision any, counter int) {
	a.t().Helper()
	mustExec(a.t(), a.db, `UPDATE library_adoption SET fragment_revision = $1, adoption_revision = $2
		WHERE cluster = $3 AND kind = 'fragment' AND name = 'ntp'`, revision, counter, a.cluster)
}

func (a *adoptionBaseEnv) t() *testing.T { return a.p.t }

// withMember is body with the string member named, or body itself for "".
func withMember(body, member, value string) string {
	switch {
	case value == "":
		return body
	case body == "{}":
		return `{"` + member + `":"` + value + `"}`
	}
	return `{"` + member + `":"` + value + `",` + body[1:]
}

// query is the adoptedRevision query of a request that has no body, or "".
func query(named string) string {
	if named == "" {
		return ""
	}
	return "?adoptedRevision=" + named
}

// adoptionWrite is one write that takes the cluster's adoption counter as its base. named is the
// revision the author read as the adoption's ("" none). base reads the counter the 200 recorded
// (0: none).
type adoptionWrite struct {
	name  string
	write func(a *adoptionBaseEnv, named, k string) *httptest.ResponseRecorder
	base  func(t *testing.T, rec *httptest.ResponseRecorder) int
}

func adoptionWrites(t *testing.T) []adoptionWrite {
	entryBase := func(e *int) int {
		if e == nil {
			return 0
		}
		return *e
	}
	return []adoptionWrite{
		{name: "adoption entry",
			write: func(a *adoptionBaseEnv, named, k string) *httptest.ResponseRecorder {
				return a.send("PUT", "/adoptions/fragments/ntp", withMember(`{"revision":"`+a.f.older+`"}`, "adoptedRevision", named), k)
			},
			base: func(t *testing.T, rec *httptest.ResponseRecorder) int {
				return entryBase(decode[adoptionUpdate](t, rec, http.StatusOK).Entry.Base)
			}},
		{name: "adoption removal",
			write: func(a *adoptionBaseEnv, named, k string) *httptest.ResponseRecorder {
				return a.send("DELETE", "/adoptions/fragments/ntp"+query(named), "", k)
			},
			base: func(t *testing.T, rec *httptest.ResponseRecorder) int {
				return entryBase(decode[adoptionUpdate](t, rec, http.StatusOK).Entry.Base)
			}},
		{name: "detachment",
			write: func(a *adoptionBaseEnv, named, k string) *httptest.ResponseRecorder {
				return a.send("POST", "/adoptions/fragments/ntp/detachments"+query(named), "", k)
			},
			base: func(t *testing.T, rec *httptest.ResponseRecorder) int {
				return entryBase(decode[detachmentUpdate](t, rec, http.StatusOK).Entry.Base)
			}},
		{name: "shared edit",
			write: func(a *adoptionBaseEnv, named, k string) *httptest.ResponseRecorder {
				body := `{"scope":"library","contract":"v1.14",` + fragmentPut(t, "cluster", "machine:\n  nodeLabels:\n    tier: edge\n", []string{}, nil)[1:]
				body = withMember(body, "baseRevision", a.f.newer)
				return a.send("PUT", "/fragments/ntp", withMember(body, "adoptedRevision", named), k)
			},
			base: func(t *testing.T, rec *httptest.ResponseRecorder) int {
				e := decode[sourceUpdate](t, rec, http.StatusOK).Entry
				var n *int
				if err := json.Unmarshal(e.AdoptionBase, &n); err != nil {
					t.Fatalf("adoptionBase %s: %v", e.AdoptionBase, err)
				}
				return entryBase(n)
			}},
	}
}

// staleAdoption checks a refusal of a write whose author did not read the adoption as it is: the
// source and its shared head named, no revision of the adoption's in the answer, no entry written
// and the draft not moved.
func (a *adoptionBaseEnv) staleAdoption(rec *httptest.ResponseRecorder, current, etag string) {
	t := a.t()
	t.Helper()
	p := wantProblem(t, rec, http.StatusConflict, "conflict")
	if p["rule"] != "stale-base" || p["scope"] != "adoption" || p["head"] != a.f.head || p["name"] != "ntp" || p["draft"] != a.draft {
		t.Fatalf("problem %v; want rule stale-base, scope adoption, naming the draft, ntp and head %s", p, a.f.head)
	}
	if current != "" && strings.Contains(rec.Body.String(), current) {
		t.Fatalf("the refusal gives the adoption's revision: %s", rec.Body)
	}
	if n := count(t, a.db, `SELECT count(*) FROM draft_source_entry WHERE draft = $1`, a.draft); n != 0 {
		t.Fatalf("the refused write left %d entries", n)
	}
	if got := a.currentETag(t); got != etag {
		t.Fatalf("the refused write moved the draft from %s to %s", etag, got)
	}
}

// The two authors of ginsys/bronzeward#1366 over an adoption: both read the cluster adopting the
// older revision, another publication moves it to the newer one, and the second then writes. Their
// reading is stale, so the write is refused; so is a client that names nothing. The revision the
// adoption holds now, once named, is accepted with its counter as the base.
func TestAdoptionWriteNamesTheAdoptionRead(t *testing.T) {
	for _, c := range adoptionWrites(t) {
		t.Run(c.name, func(t *testing.T) {
			a := newAdoptionBaseEnv(t)
			a.adoptsAt(a.f.older, 1)
			a.moveTo(a.f.newer, 2)
			etag := a.etag
			// A client that names nothing comes first: before adoptedRevision it was accepted, with base 2.
			a.staleAdoption(c.write(a, "", "k-adopt-absent-0123456789"), a.f.newer, etag)
			a.staleAdoption(c.write(a, a.f.older, "k-adopt-stale-0123456789"), a.f.newer, etag)
			if got := c.base(t, c.write(a, a.f.newer, "k-adopt-current-0123456789")); got != 2 {
				t.Fatalf("recorded base %d; want the adoption's counter 2", got)
			}
		})
	}
}

// A shared edit whose two bases are both stale is refused for the adoption, as an adoption entry is: what the author
// read of the cluster's adoption is what they must learn first (persistence-api.md §3.1.1). Its own head base, stale
// too, is the next refusal once the adoption is right.
func TestSharedEditWithBothBasesStaleIsRefusedForTheAdoption(t *testing.T) {
	a := newAdoptionBaseEnv(t)
	a.adoptsAt(a.f.older, 1)
	a.moveTo(a.f.newer, 2)
	etag := a.etag
	both := func(adopted, key string) *httptest.ResponseRecorder {
		body := `{"scope":"library","contract":"v1.14",` + fragmentPut(t, "cluster", "machine:\n  nodeLabels:\n    tier: edge\n", []string{}, nil)[1:]
		return a.send("PUT", "/fragments/ntp", withMember(withMember(body, "baseRevision", a.f.older), "adoptedRevision", adopted), key)
	}
	a.staleAdoption(both(a.f.older, "k-both-stale-0123456789"), a.f.newer, etag)
	p := wantProblem(t, both(a.f.newer, "k-both-head-0123456789"), http.StatusConflict, "conflict")
	if p["rule"] != "stale-base" || p["scope"] == "adoption" {
		t.Fatalf("problem %v; want the head's stale base once the adoption is right", p)
	}
}

// A cluster that never adopted the name holds no row: its author read none, and naming a revision is
// stale. A removal or a detachment of that nothing is 404 as before, but a revision named for it is
// refused first, because the reading is what the author must learn.
func TestAdoptionWriteOverNoAdoption(t *testing.T) {
	for _, c := range adoptionWrites(t) {
		t.Run(c.name, func(t *testing.T) {
			a := newAdoptionBaseEnv(t)
			etag := a.etag
			a.staleAdoption(c.write(a, a.f.older, "k-none-stale-0123456789"), "", etag)
			switch c.name {
			case "adoption removal", "detachment":
				wantProblem(t, c.write(a, "", "k-none-absent-0123456789"), http.StatusNotFound, "not-found")
			default:
				if got := c.base(t, c.write(a, "", "k-none-absent-0123456789")); got != 0 {
					t.Fatalf("recorded base %d; want none", got)
				}
			}
		})
	}
}

// A row with no revision (an earlier publication removed the adoption) is "none" too: a revision read
// before the removal is stale, and none is right, with the counter the removal left as its base.
func TestAdoptionWriteOverARemovedAdoption(t *testing.T) {
	for _, c := range adoptionWrites(t) {
		t.Run(c.name, func(t *testing.T) {
			a := newAdoptionBaseEnv(t)
			a.adoptsAt(a.f.older, 1)
			a.moveTo(nil, 2)
			etag := a.etag
			a.staleAdoption(c.write(a, a.f.older, "k-gone-stale-0123456789"), "", etag)
			switch c.name {
			case "adoption removal", "detachment":
				wantProblem(t, c.write(a, "", "k-gone-absent-0123456789"), http.StatusNotFound, "not-found")
			default:
				if got := c.base(t, c.write(a, "", "k-gone-absent-0123456789")); got != 2 {
					t.Fatalf("recorded base %d; want the counter 2 the removal left", got)
				}
			}
		})
	}
}

// An adoption that moved away and came back is the state its author read, so the write is accepted,
// with the newest counter as its base: nothing was lost. The spec states this (choice §17.78).
func TestAdoptionWriteAfterThereAndBack(t *testing.T) {
	for _, c := range adoptionWrites(t) {
		t.Run(c.name, func(t *testing.T) {
			a := newAdoptionBaseEnv(t)
			a.adoptsAt(a.f.older, 1)
			a.moveTo(a.f.newer, 2)
			a.moveTo(a.f.older, 3)
			if got := c.base(t, c.write(a, a.f.older, "k-back-0123456789")); got != 3 {
				t.Fatalf("recorded base %d; want the counter 3", got)
			}
		})
	}
}

// adoptedRevision is one identifier of the name's kind, once: a null, an empty, a misplaced or a
// foreign one is 400, whatever the adoption holds, and the write writes nothing. A write that takes
// no adoption base takes none: a cluster entry, and a shared removal.
func TestAdoptedRevisionIsAnIdentifier(t *testing.T) {
	a := newAdoptionBaseEnv(t)
	a.adoptsAt(a.f.older, 1)
	etag := a.etag
	refused := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		wantProblem(t, rec, http.StatusBadRequest, "invalid-request")
		if n := count(t, a.db, `SELECT count(*) FROM draft_source_entry WHERE draft = $1`, a.draft); n != 0 {
			t.Fatalf("the refused write left %d entries", n)
		}
		if a.currentETag(t) != etag {
			t.Fatal("the refused write moved the draft")
		}
	}
	profile := id.New(id.ProfileRevision)
	revision := `"revision":"` + a.f.older + `"`
	refused(a.send("PUT", "/adoptions/fragments/ntp", `{`+revision+`,"adoptedRevision":null}`, "k-id-null-0123456789"))
	refused(a.send("PUT", "/adoptions/fragments/ntp", `{`+revision+`,"adoptedRevision":""}`, "k-id-empty-0123456789"))
	refused(a.send("PUT", "/adoptions/fragments/ntp", `{`+revision+`,"adoptedRevision":"`+profile+`"}`, "k-id-profile-0123456789"))
	refused(a.send("PUT", "/adoptions/fragments/ntp", `{`+revision+`,"adoptedRevision":"latest"}`, "k-id-latest-0123456789"))
	refused(a.send("DELETE", "/adoptions/fragments/ntp?adoptedRevision=", "", "k-id-del-empty-0123456789"))
	refused(a.send("DELETE", "/adoptions/fragments/ntp?adoptedRevision="+profile, "", "k-id-del-profile-0123456789"))
	refused(a.send("DELETE", "/adoptions/fragments/ntp?adoptedRevision="+a.f.older+"&adoptedRevision="+a.f.older, "", "k-id-del-twice-0123456789"))
	refused(a.send("POST", "/adoptions/fragments/ntp/detachments?adoptedRevision="+profile, "", "k-id-detach-profile-0123456789"))
	refused(a.send("PUT", "/fragments/ntp", `{"scope":"library","adoptedRevision":null,"layer":"cluster","document":"x: 1\n"}`, "k-id-edit-null-0123456789"))
	// No adoption base to name: a cluster entry and a shared removal.
	refused(a.send("PUT", "/fragments/own", `{"adoptedRevision":"`+a.f.older+`","layer":"cluster","document":"x: 1\n"}`, "k-id-own-0123456789"))
	refused(a.send("DELETE", "/fragments/ntp?scope=library&baseRevision="+a.f.newer+"&adoptedRevision="+a.f.older, "", "k-id-shared-del-0123456789"))
}

// adoptedRevision is part of the request: the same key with the same revision named replays the answer, and with another
// one is a different request under a used key (persistence-api.md §7.1), never a replay of what the first one answered.
func TestAdoptedRevisionIsPartOfTheRequest(t *testing.T) {
	for _, route := range []struct{ name, method, path string }{
		{"adoption removal", "DELETE", "/adoptions/fragments/ntp"},
		{"detachment", "POST", "/adoptions/fragments/ntp/detachments"},
	} {
		t.Run(route.name, func(t *testing.T) {
			a := newAdoptionBaseEnv(t)
			a.adoptsAt(a.f.older, 1)
			before := a.etag
			const key = "k-fingerprint-0123456789"
			if rec := a.send(route.method, route.path+query(a.f.older), "", key); rec.Code != http.StatusOK {
				t.Fatalf("first: %d %s", rec.Code, rec.Body)
			}
			a.etag = before
			if rec := a.send(route.method, route.path+query(a.f.older), "", key); rec.Code != http.StatusOK || rec.Header().Get("Idempotent-Replayed") != "true" {
				t.Fatalf("the same request: %d, replayed %q; want a replay", rec.Code, rec.Header().Get("Idempotent-Replayed"))
			}
			a.etag = before
			wantProblem(t, a.send(route.method, route.path+query(a.f.newer), "", key), http.StatusUnprocessableEntity, "idempotency-key-reused")
		})
	}
}

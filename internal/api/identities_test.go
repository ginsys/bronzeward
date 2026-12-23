package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"
)

// listedMembers is §9.2's entry of GET /identities, every member always present.
var listedMembers = []string{"display", "id", "issuer", "kind", "responsible", "revoked", "service", "subject"}

// readIdentities reads GET /identities with query as tok and fails unless the answer is a 200 under
// no-store, with no ETag, whose entries each hold exactly §9.2's members.
func readIdentities(t *testing.T, e *env, tok, query string) listPage[identityEntry] {
	t.Helper()
	rec := e.do(e.api, call{method: "GET", path: prefix + "/identities" + query, token: tok})
	if rec.Code != http.StatusOK {
		t.Fatalf("identities: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("ETag") != "" {
		t.Fatalf("headers %v", rec.Header())
	}
	var raw struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, it := range raw.Items {
		if got := slices.Sorted(maps.Keys(it)); !slices.Equal(got, listedMembers) {
			t.Fatalf("item members %v; want %v", got, listedMembers)
		}
	}
	return decode[listPage[identityEntry]](t, rec, http.StatusOK)
}

func identitiesText(items []identityEntry) string {
	b, _ := json.Marshal(items)
	return string(b)
}

// §9.2, choice §17.88 (#1397): an admin reads every identity a row holds, in identifier order: a
// human with and without a display name, a service identity with its responsible human, and the
// revoked flag. The read records nothing.
func TestIdentitiesList(t *testing.T) {
	e := newEnv(t, options{})
	var responsible string // the robot's responsible human (helpers_test.go), who has no display name
	if err := e.db.QueryRow(`SELECT id FROM principal WHERE kind = 'human' AND sub = 'h-all'`).Scan(&responsible); err != nil {
		t.Fatal(err)
	}
	named := mustRecordHuman(t, e, "h-author")
	mustExec(t, e.db, `UPDATE principal SET display = 'Ada' WHERE id = $1`, named)
	admin := e.human("h-recovery")
	want := map[string]identityEntry{
		responsible: {ID: responsible, Kind: "human", Issuer: str(e.iss.URL), Subject: str("h-all")},
		named:       {ID: named, Kind: "human", Issuer: str(e.iss.URL), Subject: str("h-author"), Display: str("Ada")},
		e.robotID:   {ID: e.robotID, Kind: "service", Service: str("ci"), Responsible: str(responsible)},
	}
	check := func(got []identityEntry) {
		t.Helper()
		ordered := make([]identityEntry, 0, len(want))
		for _, k := range slices.Sorted(maps.Keys(want)) {
			ordered = append(ordered, want[k])
		}
		if identitiesText(got) != identitiesText(ordered) {
			t.Fatalf("answered %s; want %s", identitiesText(got), identitiesText(ordered))
		}
	}
	acts, principals := count(t, e.db, "SELECT count(*) FROM act"), count(t, e.db, "SELECT count(*) FROM principal")
	first := readIdentities(t, e, admin, "")
	check(first.Items)
	if first.Next != "" {
		t.Fatalf("next %q on the only page", first.Next)
	}
	if a, p := count(t, e.db, "SELECT count(*) FROM act"), count(t, e.db, "SELECT count(*) FROM principal"); a != acts || p != principals {
		t.Fatalf("the read wrote: acts %d → %d, principals %d → %d", acts, a, principals, p)
	}

	// A revoked identity is still listed, marked; the revocation gives its revoker a row, listed too.
	b := revocationOf(t, revoke(e, admin, key, `{"identity":"`+e.robotID+`","reason":"retired"}`))
	robot := want[e.robotID]
	robot.Revoked = true
	want[e.robotID] = robot
	want[b.RevokedBy] = identityEntry{ID: b.RevokedBy, Kind: "human", Issuer: str(e.iss.URL), Subject: str("h-recovery")}
	check(readIdentities(t, e, admin, "").Items)

	// Paged, one at a time: every row once, in the same order.
	var walked []identityEntry
	for query := "?limit=1"; ; {
		page := readIdentities(t, e, admin, query)
		walked = append(walked, page.Items...)
		if page.Next == "" {
			break
		}
		if len(walked) > len(want) {
			t.Fatalf("paging does not end: %s", identitiesText(walked))
		}
		query = "?limit=1&cursor=" + page.Next
	}
	check(walked)
}

// §9.2: only an admin reads the list, and no service does; it takes no query but limit and cursor.
func TestIdentitiesRefusals(t *testing.T) {
	e := newEnv(t, options{})
	get := func(tok, query string) call {
		return call{method: "GET", path: prefix + "/identities" + query, token: tok}
	}
	for name, tok := range map[string]string{
		"viewer": e.human("h-viewer"), "author": e.human("h-author"), "publisher": e.human("h-publisher"),
		"warden": e.human("h-approver"), "service": e.robot,
	} {
		t.Run(name, func(t *testing.T) {
			wantProblem(t, e.do(e.api, get(tok, "")), http.StatusForbidden, "forbidden")
		})
	}
	admin := e.human("h-recovery")
	for name, query := range map[string]string{"id": "?id=" + e.robotID, "filter": "?kind=human", "limit": "?limit=0"} {
		t.Run(name, func(t *testing.T) {
			wantProblem(t, e.do(e.api, get(admin, query)), http.StatusBadRequest, "invalid-request")
		})
	}
}

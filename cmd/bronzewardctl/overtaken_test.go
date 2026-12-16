package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// draft show of an open draft says which entry another publication overtook, by the comparison publication makes:
// the head's counter against the entry's base, and the cluster's adoption counter against an adoption's or a shared
// edit's (ginsys/bronzeward#1355).
func TestDraftShowSaysWhatAnotherPublicationChanged(t *testing.T) {
	head := func(n int) map[string]any { return map[string]any{"headRevision": n} }
	follows := func(n int) map[string]any {
		return map[string]any{"items": []any{map[string]any{"cluster": "cl_1", "revision": frv1, "adoptionRevision": n, "behind": false, "release": nil, "via": nil, "machines": []any{}}}}
	}
	none := map[string]any{"items": []any{}}
	fragment := func(name string, headID any, base any) map[string]any {
		return map[string]any{"kind": "fragment", "name": name, "head": headID, "base": base, "revision": frv2, "number": 2}
	}
	shared := func(name, headID string, base, adoption any) map[string]any {
		e := fragment(name, headID, base)
		e["scope"], e["adoptionBase"] = "library", adoption
		return e
	}
	adoption := func(name, headID string, base any) map[string]any {
		return map[string]any{"kind": "adoption", "of": "fragment", "name": name, "head": headID, "base": base, "revision": frv1}
	}
	entries := []any{
		fragment("moved", "frg_moved", 5),
		fragment("same", "frg_same", 5),
		fragment("fresh", nil, nil),
		fragment("taken", "frg_same", nil),
		fragment("unread", "frg_missing", 5),
		shared("lib-adoption", "frg_adopted", 5, 1),
		shared("lib-unadopted", "frg_unadopted", 5, nil),
		adoption("follows-moved", "frg_adopted", 1),
		adoption("follows-same", "frg_adopted", 2),
		adoption("follows-gone", "frg_unadopted", 4),
	}
	draft := func(state string) map[string]any {
		return map[string]any{"id": "drf_1", "cluster": "cl_1", "title": "t", "state": state, "revision": 2, "entries": entries}
	}
	answers := map[string]any{
		"/drafts/drf_1": draft("open"), "/fragments/frg_moved": head(6), "/fragments/frg_same": head(5),
		"/fragments/frg_adopted": head(5), "/fragments/frg_unadopted": head(5),
		"/fragments/frg_adopted/adoptions": follows(2), "/fragments/frg_unadopted/adoptions": none,
	}
	numberFake(t, answers)
	out := ctl(t, "draft", "show", "drf_1")
	line := func(out, name string) string {
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) > 1 && f[1] == name {
				return l
			}
		}
		t.Fatalf("no line of %s in\n%s", name, out)
		return ""
	}
	const moved, unread = "; changed by another publication", "; whether another publication changed it was not read"
	const unlisted = "; this cluster does not follow it now, and publishing is refused if that changed since the draft took it"
	for name, note := range map[string]string{
		"moved": moved, "same": "", "fresh": "", "taken": moved, "unread": unread,
		"lib-adoption": moved, "lib-unadopted": unlisted,
		"follows-moved": moved, "follows-same": "", "follows-gone": unlisted,
	} {
		l := line(out, name)
		if note == "" && strings.Contains(l, "another publication") {
			t.Errorf("%s: %q says it changed", name, l)
		}
		if !strings.HasSuffix(l, note) {
			t.Errorf("%s: %q does not end %q", name, l, note)
		}
	}

	// A closed draft has nothing left to publish: nothing is compared, or read for it.
	asked := numberFake(t, map[string]any{"/drafts/drf_1": draft("published"), "/fragments/frg_moved": head(6)})
	if out := ctl(t, "draft", "show", "drf_1"); strings.Contains(out, "another publication") {
		t.Errorf("a closed draft says an entry changed:\n%s", out)
	}
	if n := asked("/fragments/"); n != 0 {
		t.Errorf("a closed draft read %d heads", n)
	}
}

// The adoptions are read no further than the cluster's row, so a later page that fails takes nothing away; and a change
// of epoch during the reads leaves nothing said of another publication, only that it could not be told (§8.5).
func TestDraftShowReadsNoFurtherAndTrustsNoOtherEpoch(t *testing.T) {
	draft := `{"id":"drf_1","cluster":"cl_1","title":"t","state":"open","revision":2,"entries":[` +
		`{"kind":"adoption","of":"fragment","name":"ntp","head":"frg_s","base":1,"revision":"` + frv1 + `"}]}`
	row := `{"cluster":"cl_1","revision":"` + frv1 + `","adoptionRevision":2,"behind":false,"release":null,"via":null,"machines":[]}`
	for _, c := range []struct {
		name, epochAfter, want string
	}{
		{"the row on the first page", "ep_1", "; changed by another publication"},
		{"another epoch after the draft's read", "ep_2", "; whether another publication changed it was not read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var mu sync.Mutex
			epoch, later := "ep_1", 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				path := strings.TrimPrefix(r.URL.Path, "/api/v1")
				if strings.HasSuffix(path, "/adoptions") {
					epoch = c.epochAfter
				}
				w.Header().Set("Bronzeward-Epoch", epoch)
				w.Header().Set("ETag", `"2-x"`)
				w.Header().Set("Content-Type", "application/json")
				switch {
				case path == "/server":
					fmt.Fprint(w, `{"version":"v","apiRevision":33,"startMode":"normal"}`)
				case path == "/identity":
					fmt.Fprint(w, newFiller(false).answer(apitypes.IdentityBody{}))
				case path == "/drafts/drf_1":
					fmt.Fprint(w, draft)
				case path == "/fragments/frg_s/adoptions" && r.URL.Query().Get("cursor") == "":
					// A later page only in the case about pages: a failed one would hide what the other case checks.
					next := ""
					if c.epochAfter == "ep_1" {
						next = `,"next":"c2"`
					}
					fmt.Fprint(w, `{"items":[`+row+`]`+next+`}`)
				case strings.HasSuffix(path, "/adoptions"):
					later++
					http.Error(w, "no", http.StatusInternalServerError)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			automationContext(t, srv.URL)
			out := ctl(t, "draft", "show", "drf_1")
			wantIn(t, out, "(based on adoption 1)"+c.want)
			if later != 0 {
				t.Errorf("read %d further pages past the cluster's row", later)
			}
		})
	}
}

// A server that refuses the cursor of the second page every time makes the client start the list again from its first
// page, which names that cursor again: the reading ends at a bound, and says it could not tell.
func TestDraftShowEndsAnAdoptionListThatRestartsForever(t *testing.T) {
	draft := `{"id":"drf_1","cluster":"cl_1","title":"t","state":"open","revision":2,"entries":[` +
		`{"kind":"adoption","of":"fragment","name":"ntp","head":"frg_s","base":1,"revision":"` + frv1 + `"}]}`
	// The server ends the endless list itself after a count, so the old code fails with a message and does not hang.
	var mu sync.Mutex
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		w.Header().Set("Bronzeward-Epoch", "ep_1")
		w.Header().Set("ETag", `"2-x"`)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case path == "/server":
			fmt.Fprint(w, `{"version":"v","apiRevision":33,"startMode":"normal"}`)
		case path == "/identity":
			fmt.Fprint(w, newFiller(false).answer(apitypes.IdentityBody{}))
		case path == "/drafts/drf_1":
			fmt.Fprint(w, draft)
		case path == "/fragments/frg_s/adoptions":
			// Every request for the list counts, the refused cursors too.
			mu.Lock()
			asked++
			end := asked > 200
			mu.Unlock()
			if r.URL.Query().Get("cursor") == "" {
				if end {
					fmt.Fprint(w, `{"items":[]}`)
					return
				}
				fmt.Fprint(w, `{"items":[],"next":"c2"}`)
				return
			}
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"type":"urn:bronzeward:problem:cursor-invalid","title":"The cursor is not valid here","status":400}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	automationContext(t, srv.URL)
	out := ctl(t, "draft", "show", "drf_1")
	wantIn(t, out, "(based on adoption 1); whether another publication changed it was not read")
	mu.Lock()
	defer mu.Unlock()
	if asked > 60 {
		t.Errorf("%d requests were made for one entry's adoptions", asked)
	}
}

// After a change of epoch the entries still to be worked out are not read at all: the first entry's adoption read shows
// the new epoch, and the second entry's adoptions are never asked for.
func TestDraftShowReadsNothingMoreAfterAChangeOfEpoch(t *testing.T) {
	draft := `{"id":"drf_1","cluster":"cl_1","title":"t","state":"open","revision":2,"entries":[` +
		`{"kind":"adoption","of":"fragment","name":"a","head":"frg_a","base":1,"revision":"` + frv1 + `"},` +
		`{"kind":"adoption","of":"fragment","name":"b","head":"frg_b","base":1,"revision":"` + frv1 + `"},` +
		`{"kind":"import-base","machine":"mch_x","revision":"ibr_x"}]}`
	var mu sync.Mutex
	epoch, second := "ep_1", 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		if path == "/fragments/frg_a/adoptions" {
			epoch = "ep_2"
		}
		if path == "/fragments/frg_b/adoptions" {
			second++
		}
		w.Header().Set("Bronzeward-Epoch", epoch)
		w.Header().Set("ETag", `"2-x"`)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case path == "/server":
			fmt.Fprint(w, `{"version":"v","apiRevision":33,"startMode":"normal"}`)
		case path == "/identity":
			fmt.Fprint(w, newFiller(false).answer(apitypes.IdentityBody{}))
		case path == "/drafts/drf_1":
			fmt.Fprint(w, draft)
		case strings.HasSuffix(path, "/adoptions"):
			fmt.Fprint(w, `{"items":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	automationContext(t, srv.URL)
	out := ctl(t, "draft", "show", "drf_1")
	if strings.Count(out, "whether another publication changed it was not read") != 2 {
		t.Errorf("both entries should say they were not read:\n%s", out)
	}
	// An imported configuration is never compared, so no note of publication reaches its line.
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "import-base") && strings.Contains(l, "another publication") {
			t.Errorf("an import line carries a note of publication: %q", l)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if second != 0 {
		t.Errorf("the second entry's adoptions were read %d times after the epoch changed", second)
	}
}

// A draft that publishes, or is written to, while its heads are read has moved them itself: what its entries are compared
// with is then no longer what they were written over, so nothing is said of another publication (ginsys/bronzeward#1432).
func TestDraftShowSaysNothingOfAnotherPublicationForADraftThatChangedWhileItsHeadsWereRead(t *testing.T) {
	for _, c := range []struct {
		name, state string
		revision    int
	}{
		{"published by this very publication", "published", 2},
		{"written to meanwhile", "open", 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			var mu sync.Mutex
			state, revision := "open", 2
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				path := strings.TrimPrefix(r.URL.Path, "/api/v1")
				w.Header().Set("Bronzeward-Epoch", "ep_1")
				w.Header().Set("ETag", `"2-x"`)
				w.Header().Set("Content-Type", "application/json")
				switch path {
				case "/server":
					fmt.Fprint(w, `{"version":"v","apiRevision":33,"startMode":"normal"}`)
				case "/identity":
					fmt.Fprint(w, newFiller(false).answer(apitypes.IdentityBody{}))
				case "/drafts/drf_1":
					fmt.Fprintf(w, `{"id":"drf_1","cluster":"cl_1","title":"t","state":"%s","revision":%d,"entries":[`+
						`{"kind":"fragment","name":"moved","head":"frg_moved","base":5,"revision":"`+frv2+`","number":2}]}`, state, revision)
				case "/fragments/frg_moved":
					// The publication, or the write, lands as the head is read: the counter is the one it moved.
					state, revision = c.state, c.revision
					fmt.Fprint(w, `{"headRevision":6}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			automationContext(t, srv.URL)
			out := ctl(t, "draft", "show", "drf_1")
			wantIn(t, out, "(based on head revision 5); whether another publication changed it was not read")
			if strings.Contains(out, "changed by another publication") {
				t.Errorf("says another publication changed it:\n%s", out)
			}
		})
	}
}

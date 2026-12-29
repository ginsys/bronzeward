package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// A revision's number is printed beside the identifier a command takes (persistence-api.md §3.1,
// API revision 33): history, show, a head, a release's sources, a draft's entries, the adoption and
// impact tables, a plan's assignment and the answers of a write. An answer with no number shows the
// identifier alone.

// numberFake serves canned answers by path; a path it does not hold is a 404. It answers how many
// times a path with the given prefix was asked.
func numberFake(t *testing.T, answers map[string]any) (asked func(prefix string) int) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, strings.TrimPrefix(r.URL.Path, "/api/v1"))
		mu.Unlock()
		w.Header().Set("Bronzeward-Epoch", "ep_1")
		w.Header().Set("ETag", `"2-x"`)
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		switch v, ok := answers[path]; {
		case path == "/server":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"version":"v","apiRevision":44,"startMode":"normal"}`)
		case path == "/identity":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, newFiller(false).answer(apitypes.IdentityBody{}))
		case ok:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		default:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"type":"urn:bronzeward:problem:not-found","title":"Not found","status":404}`)
		}
	}))
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	return func(prefix string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, p := range paths {
			if strings.HasPrefix(p, prefix) {
				n++
			}
		}
		return n
	}
}

// squashed is out with each run of blanks a single space, so a table's column widths do not matter.
func squashed(out string) string {
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.Join(lines, "\n")
}

func ctl(t *testing.T, args ...string) string {
	t.Helper()
	var o, e bytes.Buffer
	if code := run(args, &o, &e); code != 0 {
		t.Fatalf("%v exited %d: %s", args, code, e.String())
	}
	return squashed(o.String())
}

func wantIn(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
}

const (
	frv1 = "frv_aaaaaaaaaaaaaaaaaaaaaaaaaa"
	frv2 = "frv_bbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func fragmentRevisionBody(id string, n int) map[string]any {
	return map[string]any{"id": id, "number": n, "cluster": "cl_1", "name": "ntp", "layer": "cluster", "document": "a: 1",
		"declarations": map[string]any{"references": map[string]any{}, "embedded": []any{}}, "author": "idn_1", "createdAt": "2026-12-01T10:00:00Z"}
}

// fragment show of a head names its revision with the number, the identifier a command takes beside
// it; a removed head has none; history and a revision's own show print the number beside the identifier.
func TestFragmentShowAndHistoryPrintTheNumber(t *testing.T) {
	numberFake(t, map[string]any{
		"/fragments/frg_1": map[string]any{"id": "frg_1", "cluster": "cl_1", "scope": "cluster", "name": "ntp", "layer": "cluster",
			"revision": frv2, "revisionNumber": 2, "headRevision": 5, "createdAt": "2026-12-01T10:00:00Z"},
		"/fragments/frg_gone": map[string]any{"id": "frg_gone", "cluster": "cl_1", "scope": "cluster", "name": "gone", "layer": "cluster",
			"revision": nil, "revisionNumber": nil, "headRevision": 7, "createdAt": "2026-12-01T10:00:00Z"},
		"/fragments/frg_1/revisions":  map[string]any{"items": []any{fragmentRevisionBody(frv1, 1), fragmentRevisionBody(frv2, 2)}},
		"/fragment-revisions/" + frv2: fragmentRevisionBody(frv2, 2),
	})
	wantIn(t, ctl(t, "fragment", "show", "frg_1"), frv2+" (revision 2), head revision 5")
	wantIn(t, ctl(t, "fragment", "show", "frg_gone"), "none: removed at head revision 7")
	history := ctl(t, "fragment", "history", "frg_1")
	wantIn(t, history, "REVISION AUTHOR", frv1+" (revision 1)", frv2+" (revision 2)")
	if strings.Index(history, frv1) > strings.Index(history, frv2) {
		t.Errorf("history lists revision 2 before revision 1:\n%s", history)
	}
	wantIn(t, ctl(t, "fragment", "show", frv2), frv2+" (revision 2)")
}

// A server answer with no number (a revision whose number the body does not carry) shows the
// identifier alone, never "revision 0".
func TestNoNumberShowsTheIdentifierAlone(t *testing.T) {
	numberFake(t, map[string]any{
		"/fragments/frg_1": map[string]any{"id": "frg_1", "cluster": "cl_1", "scope": "cluster", "name": "ntp", "layer": "cluster",
			"revision": frv2, "revisionNumber": nil, "headRevision": 5, "createdAt": "2026-12-01T10:00:00Z"},
		// A revision body that omits its number decodes to zero: the history row shows the identifier alone.
		"/fragments/frg_1/revisions": map[string]any{"items": []any{func() map[string]any {
			b := fragmentRevisionBody(frv1, 1)
			delete(b, "number")
			return b
		}()}},
	})
	history := ctl(t, "fragment", "history", "frg_1")
	wantIn(t, history, frv1)
	if strings.Contains(history, "(revision") {
		t.Errorf("a revision with no number shows one:\n%s", history)
	}
	out := ctl(t, "fragment", "show", "frg_1")
	wantIn(t, out, "Revision "+frv2+", head revision 5")
	if strings.Contains(out, "(revision") {
		t.Errorf("a head with no number shows one:\n%s", out)
	}
}

// release show: each source shows the number of the revision it left the head at, a removal none;
// draft show: each entry the number of the revision it proposes.
func TestReleaseAndDraftShowPrintTheNumber(t *testing.T) {
	numberFake(t, map[string]any{
		"/releases/rel_1": map[string]any{"id": "rel_1", "cluster": "cl_1", "draft": "drf_1", "draftRevision": 3, "operation": "op_1",
			"publishedBy": map[string]any{"principal": "idn_1", "role": "publisher"}, "publishedAt": "2026-12-01T10:00:00Z",
			"renderer": map[string]any{"contract": "1", "machineryVersion": "m", "machineryChecksum": "c", "kubernetesVersion": "k"},
			"sources": []any{
				map[string]any{"kind": "fragment", "scope": "cluster", "head": "frg_1", "revision": frv2, "number": 4, "headRevision": 5, "previous": nil, "adoptionRevision": nil},
				map[string]any{"kind": "fragment", "scope": "cluster", "head": "frg_gone", "revision": nil, "number": nil, "headRevision": 7, "previous": nil, "adoptionRevision": nil},
			}, "machines": []any{}},
		"/drafts/drf_1": map[string]any{"id": "drf_1", "cluster": "cl_1", "title": "t", "state": "open", "revision": 2, "entries": []any{
			map[string]any{"kind": "fragment", "name": "ntp", "head": "frg_1", "base": 5, "revision": frv2, "number": 6},
			map[string]any{"kind": "fragment", "name": "gone", "head": "frg_gone", "base": 7, "revision": nil, "number": nil},
		}},
	})
	wantIn(t, ctl(t, "release", "show", "rel_1"), "fragment frg_1 "+frv2+" (revision 4) head revision 5", "fragment frg_gone removed head revision 7")
	wantIn(t, ctl(t, "draft", "show", "drf_1"), "fragment ntp "+frv2+" (revision 6) changed (based on head revision 5)", "fragment gone - removed")
}

// uses and draft impact name each adopted revision with its number, read once per
// distinct revision.
func TestUsesAndImpactPrintTheNumber(t *testing.T) {
	numberFake(t, map[string]any{
		"/fragments": map[string]any{"items": []any{map[string]any{"id": "frg_s", "cluster": nil, "scope": "library", "name": "ntp", "layer": "cluster",
			"revision": frv2, "revisionNumber": 2, "headRevision": 2, "createdAt": "2026-12-01T10:00:00Z"}}},
		"/fragments/frg_s": map[string]any{"id": "frg_s", "cluster": nil, "scope": "library", "name": "ntp", "layer": "cluster",
			"revision": frv2, "revisionNumber": 2, "headRevision": 2, "createdAt": "2026-12-01T10:00:00Z", "heldBy": []any{}},
		"/fragments/frg_s/adoptions": map[string]any{"items": []any{
			map[string]any{"cluster": "cl_1", "revision": frv1, "adoptionRevision": 4, "behind": true, "release": nil, "via": nil, "machines": []any{}}}},
		"/fragment-revisions/" + frv1: fragmentRevisionBody(frv1, 1),
		"/fragment-revisions/" + frv2: fragmentRevisionBody(frv2, 2),
		"/drafts/drf_1":               map[string]any{"id": "drf_1", "cluster": "cl_1", "title": "t", "state": "open", "revision": 2, "entries": []any{}},
		"/drafts/drf_1/impact": map[string]any{"items": []any{map[string]any{"kind": "fragment", "name": "ntp", "scope": "library", "machines": []any{},
			"otherClusters": []any{map[string]any{"cluster": "cl_2", "revision": frv1, "via": nil, "unchanged": true}}}}},
	})
	wantIn(t, ctl(t, "fragment", "uses", "ntp"), frv1+" (revision 1)", frv2+" (revision 2)")
	wantIn(t, ctl(t, "draft", "impact", "drf_1"), "on "+frv1+" (revision 1)")
}

// The reads that find a revision's number are for the table only: -o json and -o yaml print the body
// as served, so they read no revision body (the number is not in the answers they print).
func TestStructuredOutputReadsNoRevisionBody(t *testing.T) {
	asked := numberFake(t, map[string]any{
		"/fragments": map[string]any{"items": []any{map[string]any{"id": "frg_s", "cluster": nil, "scope": "library", "name": "ntp", "layer": "cluster",
			"revision": frv2, "revisionNumber": 2, "headRevision": 2, "createdAt": "2026-12-01T10:00:00Z"}}},
		"/fragments/frg_s": map[string]any{"id": "frg_s", "cluster": nil, "scope": "library", "name": "ntp", "layer": "cluster",
			"revision": frv2, "revisionNumber": 2, "headRevision": 2, "createdAt": "2026-12-01T10:00:00Z", "heldBy": []any{}},
		"/fragments/frg_s/adoptions": map[string]any{"items": []any{
			map[string]any{"cluster": "cl_1", "revision": frv1, "adoptionRevision": 4, "behind": true, "release": nil, "via": nil, "machines": []any{}}}},
		"/fragment-revisions/" + frv1: fragmentRevisionBody(frv1, 1),
		"/fragment-revisions/" + frv2: fragmentRevisionBody(frv2, 2),
		"/drafts/drf_1":               map[string]any{"id": "drf_1", "cluster": "cl_1", "title": "t", "state": "open", "revision": 2, "entries": []any{}},
		"/drafts/drf_1/impact": map[string]any{"items": []any{map[string]any{"kind": "fragment", "name": "ntp", "scope": "library", "machines": []any{},
			"otherClusters": []any{map[string]any{"cluster": "cl_2", "revision": frv1, "via": nil, "unchanged": true}}}}},
	})
	for _, output := range []string{"json", "yaml"} {
		ctl(t, "-o", output, "fragment", "uses", "ntp")
		ctl(t, "-o", output, "draft", "impact", "drf_1")
	}
	if n := asked("/fragment-revisions/"); n != 0 {
		t.Errorf("-o json and -o yaml read %d revision bodies for a number they do not print", n)
	}
	// The control: the table reads them, so the count above can tell a read from none.
	ctl(t, "fragment", "uses", "ntp")
	ctl(t, "draft", "impact", "drf_1")
	if n := asked("/fragment-revisions/"); n == 0 {
		t.Error("the table read no revision body: the count cannot see a read")
	}
}

// plan show names the plan's assignment revision with its number, read from the revision; a revision
// whose read fails shows the identifier alone.
func TestPlanShowPrintsTheAssignmentRevisionNumber(t *testing.T) {
	planServer(t)
	code, out, errOut := runCtl(t, "plan", "show", "pln_BWSYNTH")
	if code != 0 {
		t.Fatalf("plan show exited %d: %s", code, errOut)
	}
	wantIn(t, squashed(out), "Assignment asr_BWSYNTH-1 (revision 3) baseline revision")
}

// A write's answer names the revision it stored with its number: the entry of fragment set, and the
// copy a detachment made.
func TestWriteAnswersPrintTheNumber(t *testing.T) {
	numberFake(t, map[string]any{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Bronzeward-Epoch", "ep_1")
		w.Header().Set("ETag", `"3-x"`)
		w.Header().Set("Content-Type", "application/json")
		switch path := strings.TrimPrefix(r.URL.Path, "/api/v1"); {
		case path == "/server":
			fmt.Fprint(w, `{"version":"v","apiRevision":44,"startMode":"normal"}`)
		case path == "/identity":
			fmt.Fprint(w, newFiller(false).answer(apitypes.IdentityBody{}))
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/detachments"):
			fmt.Fprint(w, `{"draft":"drf_1","entry":{"kind":"adoption","of":"fragment","name":"ntp","head":"frg_s","base":4,"revision":null},`+
				`"copy":{"kind":"fragment","name":"ntp","head":null,"base":null,"revision":"`+frv1+`","number":1}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	automationContext(t, srv.URL)
	out := ctl(t, "fragment", "detach", "ntp", "--draft", "drf_1", "--if-match", "2-x")
	wantIn(t, out, "now holds "+frv1+" (revision 1)")
}

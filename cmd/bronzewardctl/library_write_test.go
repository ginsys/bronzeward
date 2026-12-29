package main

import (
	"cmp"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// answer is what the stub answers one write route.
type answer struct {
	status int
	body   string
}

// sent is what a command sent: every route it read or wrote, and each write with its body.
type sent struct {
	mu     sync.Mutex
	reads  []string
	writes []string
	// epochs is the epoch a route answers with where it is not ep_BWSYNTH-1; set before the command runs.
	epochs map[string]string
}

func (s *sent) read() string  { s.mu.Lock(); defer s.mu.Unlock(); return strings.Join(s.reads, "\n") }
func (s *sent) write() string { s.mu.Lock(); defer s.mu.Unlock(); return strings.Join(s.writes, "\n") }

// writeLibrary answers libraryAnswers to GETs and writes to the writes, at API revision revision.
func writeLibrary(t *testing.T, revision int, gets map[string]string, writes map[string]answer) *sent {
	t.Helper()
	s := &sent{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := strings.TrimPrefix(r.URL.Path, "/api/v1")
		if r.URL.RawQuery != "" && route != "/clusters" {
			route += "?" + r.URL.RawQuery
		}
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		if r.Method == http.MethodGet {
			s.reads = append(s.reads, "GET "+route)
		} else {
			s.writes = append(s.writes, strings.TrimSpace(r.Method+" "+route+" "+string(body)))
		}
		s.mu.Unlock()
		w.Header().Set("Bronzeward-Epoch", cmp.Or(s.epochs[route], "ep_BWSYNTH-1"))
		w.Header().Set("Content-Type", "application/json")
		if route == "/server" {
			fmt.Fprintf(w, `{"version":"BWSYNTH","apiRevision":%d,"startMode":"normal"}`, revision)
			return
		}
		if route == "/identity" {
			fmt.Fprint(w, `{"kind":"service","principal":"svc_BWSYNTH"}`)
			return
		}
		if a, ok := writes[r.Method+" "+route]; ok {
			if a.status >= 400 {
				w.Header().Set("Content-Type", "application/problem+json")
			}
			w.WriteHeader(a.status)
			io.WriteString(w, a.body)
			return
		}
		if b, ok := gets[route]; ok && r.Method == http.MethodGet {
			io.WriteString(w, b)
			return
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:not-found","title":"Not found","status":404,"instance":"urn:bronzeward:request:BWSYNTH"}`)
	}))
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	return s
}

func refused(status int, code, members string) answer {
	return answer{status, fmt.Sprintf(`{"type":"urn:bronzeward:problem:%s","title":"Refused","status":%d,"instance":"urn:bronzeward:request:BWSYNTH",%s}`, code, status, members)}
}

func textFile(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ntp.yaml")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const (
	newFragment = `{"id":"frg_new","name":"new","cluster":null,"scope":"library","layer":"global","contract":"v1.14","revision":"frv_new1","revisionNumber":1,"headRevision":1,"createdAt":"2026-12-01T10:00:00Z","heldBy":[]}`
	savedNtp    = `{"id":"frg_ntp","name":"ntp","cluster":null,"scope":"library","layer":"global","contract":"v1.14","revision":"frv_ntp3","revisionNumber":3,"headRevision":3,"createdAt":"2026-12-01T10:00:00Z",` +
		`"heldBy":[{"profile":"prf_base","cluster":null,"name":"base","revision":"prv_base2","fragmentRevision":"frv_ntp3","number":3},` +
		`{"profile":"prf_web","cluster":null,"name":"web","revision":"prv_web1","fragmentRevision":"frv_ntp1","number":1},` +
		`{"profile":"prf_edge","cluster":"cl_b","name":"edge","revision":"prv_edge1","fragmentRevision":"frv_ntp2","number":2}],` +
		`"profiles":[{"name":"base","revision":"prv_base2","number":2}]}`
)

func TestFragmentSaveNew(t *testing.T) {
	gets := libraryAnswers()
	gets["/fragments/frg_new/adoptions"] = `{"items":[]}`
	s := writeLibrary(t, 61, gets, map[string]answer{"PUT /library/fragments/new": {201, newFragment}})
	file := textFile(t, "machine: {}\n")
	code, out, errText := lib("fragment", "save", "new", "--file", file, "--contract", "v1.14")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errText)
	}
	if want := `PUT /library/fragments/new {"contract":"v1.14","document":"machine: {}\n"}`; s.write() != want {
		t.Errorf("sent\n%s\nwant\n%s", s.write(), want)
	}
	wantAll(t, "fragment save", out, "Saved shared fragment new, revision 1.",
		"No machine has changed. No cluster you may see uses it yet. To use it, adopt it in a change of a cluster:",
		"fragment adopt 'new' --draft <draft>", "--base frv_new1")
	code, out, errText = lib("fragment", "save", "new", "--file", file, "-o", "json")
	if code != 0 || out != newFragment+"\n" {
		t.Errorf("-o json: exit %d, %q, %s", code, out, errText)
	}
}

func TestFragmentSaveWithProfiles(t *testing.T) {
	s := writeLibrary(t, 61, libraryAnswers(), map[string]answer{"PUT /library/fragments/ntp": {200, savedNtp}})
	file := textFile(t, "machine: {}\n")
	code, out, errText := lib("fragment", "save", "ntp", "--file", file, "--base", "frv_ntp2", "--profile", "base")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errText)
	}
	want := `PUT /library/fragments/ntp {"baseRevision":"frv_ntp2","document":"machine: {}\n","profiles":[{"baseRevision":"prv_base1","name":"base"}]}`
	if s.write() != want {
		t.Errorf("sent\n%s\nwant\n%s", s.write(), want)
	}
	wantAll(t, "fragment save", out, "Saved shared fragment ntp, revision 3; profile base revision 2 (prv_base2).",
		"No machine has changed. Clusters that use it stay on their version:", "fragment uses 'ntp' --behind",
		"Library profiles that still hold an older revision: web (revision 1).")
	lacks(t, "fragment save", out, "edge", "adopt", "uses it yet")
}

// Where the read after a save fails, nothing is said about the clusters.
func TestFragmentSaveClustersUnread(t *testing.T) {
	writeLibrary(t, 61, libraryAnswers(), map[string]answer{"PUT /library/fragments/new": {201, newFragment}})
	code, out, errText := lib("fragment", "save", "new", "--file", textFile(t, "machine: {}\n"))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errText)
	}
	wantAll(t, "fragment save", out, "No machine has changed.")
	lacks(t, "fragment save", out, "uses it", "adopt", "stay on their version")
}

func TestFragmentSaveNamedProfileRevision(t *testing.T) {
	s := writeLibrary(t, 61, libraryAnswers(), map[string]answer{"PUT /library/fragments/ntp": {200, savedNtp}})
	code, _, errText := lib("fragment", "save", "ntp", "--file", textFile(t, "machine: {}\n"), "--profile", "base=prv_old9")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errText)
	}
	wantAll(t, "sent", s.write(), `"profiles":[{"baseRevision":"prv_old9","name":"base"}]`)
	lacks(t, "reads", s.read(), "GET /profiles\n")
}

func TestLibrarySaveSendsNothing(t *testing.T) {
	file := textFile(t, "machine: {}\n")
	for _, tc := range []struct {
		name     string
		revision int
		args     []string
		want     []string
	}{
		{"absent profile", 61, []string{"fragment", "save", "ntp", "--file", file, "--profile", "absent"},
			[]string{"there is no shared profile 'absent'", "nothing was sent"}},
		{"taken-out profile", 61, []string{"fragment", "save", "ntp", "--file", file, "--profile", "old"},
			[]string{"there is no shared profile 'old'", "nothing was sent"}},
		{"no file", 61, []string{"fragment", "save", "ntp"}, []string{"fragment save needs --file"}},
		{"base of a profile", 61, []string{"fragment", "save", "ntp", "--file", file, "--base", "prv_x"}, []string{"--base is a fragment revision ID"}},
		{"repeat by profile name", 61, []string{"fragment", "save", "ntp", "--file", file, "--profile", "base",
			"--idempotency-key", "BWSYNTHBWSYNTH01", "--expect-epoch", "ep_BWSYNTH-1", "--expect-principal", "svc_BWSYNTH"},
			[]string{"a repeat of fragment save gives --profile as name=prv_"}},
		{"fragment save below 57", 56, []string{"fragment", "save", "ntp", "--file", file}, []string{"57", "56"}},
		{"with profiles below 61", 60, []string{"fragment", "save", "ntp", "--file", file, "--profile", "base"}, []string{"61", "60"}},
		{"profile save below 59", 58, []string{"profile", "save", "web", "--fragments", "ntp"}, []string{"59", "58"}},
		{"fragment rm below 57", 56, []string{"fragment", "rm", "ntp", "--base", "frv_ntp2"}, []string{"57", "56"}},
		{"profile rm below 59", 58, []string{"profile", "rm", "base", "--base", "prv_base1"}, []string{"59", "58"}},
		{"no fragment of that name", 61, []string{"profile", "save", "web", "--fragments", "ntp,absent"},
			[]string{"there is no shared fragment 'absent'", "nothing was sent"}},
		{"taken-out fragment", 61, []string{"profile", "save", "web", "--fragments", "gone"},
			[]string{"shared fragment 'gone' is taken out of the library", "profile show", "nothing was sent"}},
		{"no pins", 61, []string{"profile", "save", "web"}, []string{"profile save needs --fragments"}},
		{"repeat by fragment name", 61, []string{"profile", "save", "web", "--fragments", "ntp",
			"--idempotency-key", "BWSYNTHBWSYNTH01", "--expect-epoch", "ep_BWSYNTH-1", "--expect-principal", "svc_BWSYNTH"},
			[]string{"a repeat of profile save gives --fragments as the revisions"}},
		{"empty draft of a fragment rm", 61, []string{"fragment", "rm", "ntp", "--draft", "", "--base", "frv_ntp2"},
			[]string{"--draft names no draft", "nothing was sent"}},
		{"empty draft of a profile rm", 61, []string{"profile", "rm", "base", "--draft=", "--base", "prv_base1"},
			[]string{"--draft names no draft", "nothing was sent"}},
		{"rm with neither", 61, []string{"fragment", "rm", "ntp"},
			[]string{"--base <frv_ ID>", "--draft <draft>", "nothing was sent"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := writeLibrary(t, tc.revision, libraryAnswers(), nil)
			code, _, errText := lib(tc.args...)
			if code == 0 || s.write() != "" {
				t.Fatalf("exit %d, sent %q: %s", code, s.write(), errText)
			}
			wantAll(t, tc.name, errText, tc.want...)
		})
	}
}

// The forms that wrote the library through a draft are gone: one refusal names the command, and nothing is read.
func TestLibraryFlagsAreGone(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"fragment", "set", "ntp", "--library", "--draft", "drf_a", "--layer", "global", "--file", "-"}, []string{"--library is gone", "fragment save"}},
		{[]string{"fragment", "set", "ntp", "--draft", "drf_a", "--following=frv_x"}, []string{"--following is gone", "fragment save"}},
		{[]string{"fragment", "set", "ntp", "--contract", "v1.14"}, []string{"--contract is gone", "fragment save"}},
		{[]string{"profile", "set", "base", "-library", "--draft", "drf_a"}, []string{"--library is gone", "profile save"}},
		{[]string{"profile", "set", "base", "--following", "prv_x"}, []string{"--following is gone", "profile save"}},
		{[]string{"fragment", "rm", "ntp", "--library", "--draft", "drf_a"}, []string{"--library is gone", "fragment rm <name> --base"}},
		{[]string{"profile", "rm", "base", "--library"}, []string{"--library is gone", "profile rm <name> --base"}},
	} {
		s := writeLibrary(t, 61, libraryAnswers(), nil)
		code, _, errText := lib(tc.args...)
		if code != 2 || s.write() != "" || s.read() != "" {
			t.Errorf("%v: exit %d, read %q, sent %q: %s", tc.args, code, s.read(), s.write(), errText)
		}
		wantAll(t, strings.Join(tc.args, " "), errText, tc.want...)
	}
}

func TestProfileSave(t *testing.T) {
	const saved = `{"id":"prf_web","name":"web","cluster":null,"scope":"library","revision":"prv_web1","revisionNumber":1,"headRevision":1,"createdAt":"2026-12-01T10:00:00Z"}`
	gets := libraryAnswers()
	gets["/profiles/prf_web/adoptions"] = `{"items":[]}`
	s := writeLibrary(t, 61, gets, map[string]answer{"PUT /library/profiles/web": {201, saved}})
	code, out, errText := lib("profile", "save", "web", "--fragments", "ntp,frv_res1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errText)
	}
	if want := `PUT /library/profiles/web {"fragments":["frv_ntp2","frv_res1"]}`; s.write() != want {
		t.Errorf("sent\n%s\nwant\n%s", s.write(), want)
	}
	wantAll(t, "profile save", out, "Saved shared profile web, revision 1: ntp revision 2, resolvers revision 1.",
		"No machine has changed. No cluster you may see uses it yet.", "profile adopt 'web' --draft <draft>", "--base prv_web1")
}

func TestLibraryRemove(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		route string
		want  []string
	}{
		{[]string{"fragment", "rm", "ntp", "--base", "frv_ntp2"}, "DELETE /library/fragments/ntp?baseRevision=frv_ntp2",
			[]string{"Took shared fragment ntp out of the library.", "No machine has changed.",
				"Clusters that adopted it and profiles that hold it keep their revision.", "fragment save 'ntp' --file <path>"}},
		{[]string{"profile", "rm", "base", "--base", "prv_base1"}, "DELETE /library/profiles/base?baseRevision=prv_base1",
			[]string{"Took shared profile base out of the library.", "Clusters that adopted it keep their revision.",
				"profile save 'base' --fragments <name>[,...]"}},
	} {
		s := writeLibrary(t, 61, libraryAnswers(), map[string]answer{tc.route: {204, ""}})
		code, out, errText := lib(tc.args...)
		if code != 0 || s.write() != tc.route {
			t.Fatalf("exit %d, sent %q: %s", code, s.write(), errText)
		}
		wantAll(t, strings.Join(tc.args, " "), out, tc.want...)
		code, out, errText = lib(append(tc.args, "-o", "json")...)
		if code != 0 || out != "" || errText != "" {
			t.Errorf("-o json: exit %d, out %q, %q", code, out, errText)
		}
	}
}

// A write whose outcome is unknown prints a line that repeats exactly it: the revisions that were sent, not the names.
func TestLibrarySaveRepeatLine(t *testing.T) {
	file := textFile(t, "machine: {}\n")
	for _, tc := range []struct {
		args  []string
		route string
		want  []string
	}{
		{[]string{"fragment", "save", "ntp", "--file", file, "--profile", "base"}, "PUT /library/fragments/ntp", []string{"base=prv_base1"}},
		{[]string{"profile", "save", "web", "--fragments", "ntp,resolvers"}, "PUT /library/profiles/web", []string{"frv_ntp2,frv_res1"}},
	} {
		s := writeLibrary(t, 61, libraryAnswers(), map[string]answer{tc.route: {500, "{}"}})
		code, _, errText := lib(tc.args...)
		if code == 0 || s.write() == "" {
			t.Fatalf("exit %d: %s", code, errText)
		}
		wantAll(t, tc.route, errText, append(tc.want, "outcome unknown", "--idempotency-key", "shared")...)
	}
}

func TestLibraryRefusalWords(t *testing.T) {
	file := textFile(t, "BWSYNTHVALUE: 1\n")
	save := []string{"fragment", "save", "ntp", "--file", file, "--base", "frv_ntp1", "--profile", "base"}
	profile := []string{"profile", "save", "base", "--fragments", "ntp", "--base", "prv_base1"}
	for _, tc := range []struct {
		name string
		args []string
		a    answer
		want []string
	}{
		{"stale fragment", save, refused(409, "conflict", `"rule":"stale-base","name":"ntp","head":"frg_ntp"`),
			[]string{"fragment show 'ntp'", "--base <the revision it shows>"}},
		{"stale holder", save, refused(409, "conflict", `"rule":"stale-base","name":"base","head":"prf_base","profile":"base"`),
			[]string{"profile show 'base'", "run the command again with --profile 'base'", "or without it where the profile is taken out or does not exist"}},
		{"stale profile", profile, refused(409, "conflict", `"rule":"stale-base","name":"base","head":"prf_base"`),
			[]string{"profile show 'base'", "--base <the revision it shows>"}},
		{"stale removal", []string{"fragment", "rm", "ntp", "--base", "frv_own1"}, refused(409, "conflict", `"rule":"stale-base","name":"ntp","head":"frg_ntp"`),
			[]string{"fragment show 'ntp'", "--draft"}},
		{"removal of no shared name", []string{"fragment", "rm", "ntp", "--base", "frv_own1"}, refused(404, "not-found", `"detail":"BWSYNTH"`),
			[]string{"fragment list", "shows what the library holds", "a cluster's own fragment", "--draft <draft>"}},
		{"overlap", profile, refused(422, "validation-failed", `"rule":"profile-overlap","profile":"base","settings":[`+
			`{"document":"v1alpha1","pointer":"/machine/time/servers","fragments":["ntp","time"]},`+
			`{"document":"v1alpha1","pointer":"/machine/network","fragments":["net","time"]}]`),
			[]string{"/machine/time/servers", "ntp, time", "/machine/network", "net, time", "profile base"}},
		{"unreadable", profile, refused(422, "validation-failed", `"rule":"profile-unreadable","profile":"base","fragments":["ntp","time"]`),
			[]string{"ntp time", "profile base"}},
		{"pin not head", profile, refused(422, "validation-failed", `"rule":"pin-not-head","profile":"base","path":"fragments[0]"`),
			[]string{"name the fragment to pin what the library holds now"}},
		{"not holding", save, refused(422, "validation-failed", `"rule":"profile-not-holding","profile":"base"`),
			[]string{"leave --profile 'base' out", "profile save"}},
		{"pin conflict", profile, refused(422, "validation-failed", `"rule":"library-pin-conflict","profile":"base","fragment":"ntp"`),
			[]string{"name each fragment once"}},
		{"secret", save, refused(422, "validation-failed", `"rule":"library-reference","paths":["doc[0]/machine/token"]`),
			[]string{"doc[0]/machine/token", "fragment set"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := map[string]string{"fragment save": "PUT /library/fragments/ntp", "profile save": "PUT /library/profiles/base",
				"fragment rm": "DELETE /library/fragments/ntp?baseRevision=frv_own1"}[tc.args[0]+" "+tc.args[1]]
			writeLibrary(t, 61, libraryAnswers(), map[string]answer{route: tc.a})
			code, out, errText := lib(tc.args...)
			if code == 0 || out != "" {
				t.Fatalf("exit %d, %q: %s", code, out, errText)
			}
			wantAll(t, tc.name, errText, tc.want...)
			lacks(t, tc.name, errText, "BWSYNTHVALUE", "publish again")
		})
	}
}

// A new epoch on the list a profile or a pin was read from refuses the save, though the answer after it shows
// the old epoch again (client-contracts.md §8.5).
func TestLibrarySaveBindsToTheListsEpoch(t *testing.T) {
	file := textFile(t, "machine: {}\n")
	for _, tc := range []struct {
		list, route string
		args        []string
	}{
		{"/profiles", "PUT /library/fragments/ntp", []string{"fragment", "save", "ntp", "--file", file, "--profile", "base"}},
		{"/fragments", "PUT /library/profiles/web", []string{"profile", "save", "web", "--fragments", "ntp"}},
	} {
		// The control, where the epoch holds, sends the write.
		for _, moved := range []bool{false, true} {
			s := writeLibrary(t, 61, libraryAnswers(), map[string]answer{tc.route: refused(409, "conflict", `"rule":"stale-base"`)})
			// An earlier command leaves the context at the old epoch, which the list's answer then moves.
			if code, _, errText := lib("fragment", "list"); code != 0 {
				t.Fatalf("fragment list: exit %d: %s", code, errText)
			}
			if moved {
				s.epochs = map[string]string{tc.list: "ep_BWSYNTH-2"}
			}
			_, _, errText := lib(tc.args...)
			if nothing := s.write() == ""; nothing != moved || moved && !strings.Contains(errText, "the epoch changed") {
				t.Errorf("%s, epoch moved %v: sent %q: %s", tc.list, moved, s.write(), errText)
			}
		}
	}
}

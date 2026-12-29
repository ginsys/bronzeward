package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// libraryAnswers is a library of made-up data: the fragment ntp at revision 2, which a library profile holds at
// revision 1 and cluster prod's own profile at revision 2; resolvers; gone, taken out; and a fragment of cluster
// lab-a that the library does not have.
func libraryAnswers() map[string]string {
	rev := func(id, name string, n int, doc string) string {
		d, _ := json.Marshal(doc)
		return fmt.Sprintf(`{"id":%q,"number":%d,"cluster":null,"name":%q,"layer":"global","contract":"v1.14","document":%s,`+
			`"declarations":{"references":{},"embedded":[]},"author":"idn_1","createdAt":"2026-12-01T10:00:00Z"}`, id, n, name, d)
	}
	head := func(id, name, cluster, revision string, n int) string {
		c, r, num, contract := "null", "null", "null", "null"
		if cluster != "" {
			c = `"` + cluster + `"`
		}
		if revision != "" {
			r, num, contract = `"`+revision+`"`, fmt.Sprint(n), `"v1.14"`
		}
		return fmt.Sprintf(`{"id":%q,"name":%q,"cluster":%s,"scope":"library","layer":"global","revision":%s,"revisionNumber":%s,"contract":%s,"headRevision":2,"createdAt":"2026-12-01T10:00:00Z"`,
			id, name, c, r, num, contract)
	}
	ntp := head("frg_ntp", "ntp", "", "frv_ntp2", 2)
	const goneRow = `{"cluster":"cl_a","revision":"frv_gone1","adoptionRevision":1,"behind":true,"release":"rel_1","via":null,"machines":["mch_a"]}`
	return map[string]string{
		"/clusters": `{"items":[{"id":"cl_a","name":"lab-a","endpoint":"https://a.example.invalid","contract":"v1.14","talosClusterId":"A"},` +
			`{"id":"cl_b","name":"prod","endpoint":"https://b.example.invalid","contract":"v1.14","talosClusterId":"B"}]}`,
		"/fragments": `{"items":[` + ntp + `},` + head("frg_res", "resolvers", "", "frv_res1", 1) + `},` +
			head("frg_gone", "gone", "", "", 0) + `},` + head("frg_own", "own", "cl_a", "frv_own1", 1) + `}]}`,
		"/fragments/frg_ntp": ntp + `,"heldBy":[` +
			`{"profile":"prf_base","cluster":null,"name":"base","revision":"prv_base1","fragmentRevision":"frv_ntp1","number":1},` +
			`{"profile":"prf_edge","cluster":"cl_b","name":"edge","revision":"prv_edge1","fragmentRevision":"frv_ntp2","number":2}]}`,
		"/fragments/frg_res": head("frg_res", "resolvers", "", "frv_res1", 1) + `,"heldBy":[]}`,
		"/fragments/frg_gone": head("frg_gone", "gone", "", "", 0) + `,"heldBy":[` +
			`{"profile":"prf_base","cluster":null,"name":"base","revision":"prv_base1","fragmentRevision":"frv_gone1","number":1}]}`,
		"/fragments/frg_ntp/adoptions": `{"items":[` +
			`{"cluster":"cl_a","revision":"frv_ntp1","adoptionRevision":2,"behind":true,"release":"rel_1","via":null,"machines":["mch_a","mch_b"]},` +
			`{"cluster":"cl_b","revision":"frv_ntp2","adoptionRevision":null,"behind":false,"release":null,"via":"base","machines":["mch_z"]}]}`,
		"/fragments/frg_ntp/adoptions?behind=true": `{"items":[` +
			`{"cluster":"cl_a","revision":"frv_ntp1","adoptionRevision":2,"behind":true,"release":"rel_1","via":null,"machines":["mch_a","mch_b"]}]}`,
		"/fragments/frg_res/adoptions":              `{"items":[]}`,
		"/fragments/frg_res/adoptions?behind=true":  `{"items":[]}`,
		"/fragments/frg_gone/adoptions":             `{"items":[` + goneRow + `]}`,
		"/fragments/frg_gone/adoptions?behind=true": `{"items":[` + goneRow + `]}`,
		"/fragment-revisions/frv_gone1":             rev("frv_gone1", "gone", 1, "machine: {}\n"),
		"/profiles/prf_base/adoptions?behind=true":  `{"items":[]}`,
		"/fragment-revisions/frv_ntp1":              rev("frv_ntp1", "ntp", 1, "machine:\n  time:\n    servers: [old.example.com]\n"),
		"/fragment-revisions/frv_ntp2":              rev("frv_ntp2", "ntp", 2, "machine:\n  time:\n    servers: [ntp.example.com]\n"),
		"/fragment-revisions/frv_res1":              rev("frv_res1", "resolvers", 1, "machine: {}\n"),
		"/profiles": `{"items":[{"id":"prf_base","name":"base","cluster":null,"revision":"prv_base1","revisionNumber":1},` +
			`{"id":"prf_edge","name":"edge","cluster":"cl_b","revision":"prv_edge1","revisionNumber":1},` +
			`{"id":"prf_old","name":"old","cluster":null,"scope":"library","revision":null,"revisionNumber":null,"headRevision":2}]}`,
		"/profile-revisions/prv_base1": `{"id":"prv_base1","number":1,"cluster":null,"name":"base","fragments":["frv_ntp1","frv_res1"],"author":"idn_1","createdAt":"2026-12-01T10:00:00Z"}`,
		"/profiles/prf_base/adoptions": `{"items":[{"cluster":"cl_b","revision":"prv_base1","adoptionRevision":1,"behind":false,"release":"rel_2","via":null,"machines":["mch_z"]}]}`,
	}
}

// libraryServer answers GETs from answers at API revision revision, and returns the routes read so far.
func libraryServer(t *testing.T, revision int, answers map[string]string) func() string {
	t.Helper()
	var mu sync.Mutex
	var reads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := strings.TrimPrefix(r.URL.Path, "/api/v1")
		if r.URL.RawQuery != "" && route != "/clusters" {
			route += "?" + r.URL.RawQuery
		}
		mu.Lock()
		reads = append(reads, r.Method+" "+route)
		mu.Unlock()
		w.Header().Set("Bronzeward-Epoch", "ep_BWSYNTH-1")
		w.Header().Set("Content-Type", "application/json")
		switch body, ok := answers[route]; {
		case route == "/server":
			fmt.Fprintf(w, `{"version":"BWSYNTH","apiRevision":%d,"startMode":"normal"}`, revision)
		case route == "/identity":
			fmt.Fprint(w, `{"kind":"service","principal":"svc_BWSYNTH"}`)
		case ok && r.Method == http.MethodGet:
			io.WriteString(w, body)
		default:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"type":"urn:bronzeward:problem:not-found","title":"Not found","status":404,"instance":"urn:bronzeward:request:BWSYNTH"}`)
		}
	}))
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	return func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(reads, "\n") }
}

func lib(args ...string) (int, string, string) {
	var o, e bytes.Buffer
	code := run(append([]string{"--no-input"}, args...), &o, &e)
	return code, o.String(), e.String()
}

func lacks(t *testing.T, name, got string, no ...string) {
	t.Helper()
	for _, s := range no {
		if strings.Contains(got, s) {
			t.Errorf("%s: holds %q:\n%s", name, s, got)
		}
	}
}

func TestLibraryList(t *testing.T) {
	libraryServer(t, 61, libraryAnswers())
	code, out, errText := lib("fragment", "list")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errText)
	}
	wantAll(t, "fragment list", out, "NAME REVISION TALOS", "ntp 2 v1.14", "resolvers 1 v1.14", "gone - taken out of the library",
		"A cluster's own fragments are not listed.")
	lacks(t, "fragment list", out, "own v1.14", "frv_", "frg_")

	code, out, _ = lib("profile", "list")
	wantAll(t, "profile list", out, "NAME REVISION", "base 1", "A cluster's own profiles are not listed.")
	lacks(t, "profile list", out, "edge", "prv_")

	code, out, _ = lib("-o", "json", "fragment", "list")
	var page struct{ Items []struct{ Name string } }
	if err := json.Unmarshal([]byte(out), &page); code != 0 || err != nil || len(page.Items) != 3 {
		t.Errorf("-o json: exit %d, %v, %d items:\n%s", code, err, len(page.Items), out)
	}
}

// An empty library says what the thing is and what makes one.
func TestEmptyLibraryList(t *testing.T) {
	a := libraryAnswers()
	a["/fragments"], a["/profiles"] = `{"items":[]}`, `{"items":[]}`
	libraryServer(t, 61, a)
	_, out, _ := lib("fragment", "list")
	wantAll(t, "fragment list", out, "Nothing here yet. A fragment is a piece of Talos configuration about one subject.",
		"Make one, on Linux, with:", "fragment set <name> --library", "--contract <vX.Y>", "A cluster's own fragments are not listed.")
	lacks(t, "fragment list", out, "None found.", "NAME")
	_, out, _ = lib("profile", "list")
	wantAll(t, "profile list", out, "Nothing here yet. A profile is a set of library fragments under one name; where the library holds none, make a fragment first.",
		"profile set <name> --library", "A cluster's own profiles are not listed.")
}

func TestLibraryShowByName(t *testing.T) {
	libraryServer(t, 61, libraryAnswers())
	code, out, errText := lib("fragment", "show", "ntp")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errText)
	}
	wantAll(t, "fragment show ntp", out, "Fragment ntp, layer global, made for Talos v1.14", "shared library",
		"Revision frv_ntp2 (revision 2): give frv_ntp2 as --base when you change this text", "servers: [ntp.example.com]")

	code, out, errText = lib("-o", "json", "fragment", "show", "ntp")
	if code != 0 || strings.TrimSpace(out) != libraryAnswers()["/fragment-revisions/frv_ntp2"] {
		t.Errorf("-o json: exit %d, stderr %s, not the revision as served:\n%s", code, errText, out)
	}

	code, out, errText = lib("profile", "show", "base")
	if code != 0 {
		t.Fatalf("profile show base: exit %d, stderr %s", code, errText)
	}
	wantAll(t, "profile show base", out, "Profile base", "Revision prv_base1 (revision 1): give prv_base1 as --base when you change it",
		"FRAGMENT PINNED LIBRARY NOW", "ntp revision 1 (frv_ntp1) revision 2", "resolvers revision 1 (frv_res1) revision 1")

	code, out, errText = lib("fragment", "show", "gone")
	wantAll(t, "a name taken out", out, "Fragment gone", "Taken out of the library: it has no revision now.")
	if code != 0 {
		t.Errorf("a name taken out: exit %d, stderr %s", code, errText)
	}
	lacks(t, "a name taken out", out, "--base")

	code, out, errText = lib("-o", "json", "profile", "show", "old")
	if code != 0 {
		t.Fatalf("a profile taken out, -o json: exit %d, stderr %s", code, errText)
	}
	wantAll(t, "a profile taken out, -o json", out, `"id":"prf_old"`, `"revision":null`)
	lacks(t, "a profile taken out, -o json", out, "layer", "contract")
}

func TestLibraryShowDocument(t *testing.T) {
	a := libraryAnswers()
	libraryServer(t, 61, a)
	code, out, errText := lib("fragment", "show", "ntp", "--document")
	if code != 0 || out != "machine:\n  time:\n    servers: [ntp.example.com]\n" {
		t.Fatalf("exit %d, stdout %q, stderr %s", code, out, errText)
	}
	wantAll(t, "--document", errText, "ntp revision 2: give frv_ntp2 as --base when you change this text.")

	code, out, errText = lib("-o", "json", "fragment", "show", "ntp", "--document")
	if code != 2 || out != "" || !strings.Contains(errText, "--document prints the text alone") {
		t.Errorf("with -o json: exit %d, stdout %q, stderr %s", code, out, errText)
	}
	code, out, errText = lib("fragment", "show", "frg_ntp", "--document")
	if code != 2 || out != "" {
		t.Errorf("a head ID: exit %d, stdout %q, stderr %s", code, out, errText)
	}
}

// A text that holds a character a terminal acts on is not written as it is; a tab is.
func TestLibraryShowDocumentControlCharacters(t *testing.T) {
	a := libraryAnswers()
	doc := func(text string) {
		d, _ := json.Marshal(text)
		a["/fragment-revisions/frv_ntp2"] = fmt.Sprintf(`{"id":"frv_ntp2","number":2,"name":"ntp","layer":"global","document":%s,"declarations":{"references":{},"embedded":[]}}`, d)
	}
	libraryServer(t, 61, a)
	doc("a: |\n  x\ty\n")
	if code, out, errText := lib("fragment", "show", "ntp", "--document"); code != 0 || out != "a: |\n  x\ty\n" {
		t.Errorf("a tab: exit %d, stdout %q, stderr %s", code, out, errText)
	}
	for _, c := range []string{"\x1b", "\r", "\u202e"} {
		doc("a: BWSYNTH" + c + "\n")
		code, out, errText := lib("fragment", "show", "ntp", "--document")
		if code != 1 || out != "" || !strings.Contains(errText, "-o json") || strings.Contains(errText, "BWSYNTH") {
			t.Errorf("%q: exit %d, stdout %q, stderr %s", c, code, out, errText)
		}
	}
}

func TestLibraryNames(t *testing.T) {
	reads := libraryServer(t, 61, libraryAnswers())
	for _, verb := range []string{"show", "uses"} {
		code, _, errText := lib("fragment", verb, "absent")
		if code != 1 {
			t.Errorf("%s absent: exit %d", verb, code)
		}
		wantAll(t, verb+" absent", errText, "there is no shared fragment 'absent'", "fragment list", "--library makes one", "help fragment set")

		code, _, errText = lib("fragment", verb, "own")
		if code != 1 {
			t.Errorf("%s own: exit %d", verb, code)
		}
		wantAll(t, verb+" a cluster's own", errText, "there is no shared fragment 'own'", "a cluster has its own", "fragment show 'frg_own'", "lab-a")
		lacks(t, verb+" a cluster's own", errText, `\x0a`)

		_, _, ownProfile := lib("profile", verb, "edge")
		wantAll(t, verb+" a cluster's own profile", ownProfile, "there is no shared profile 'edge'", "a cluster has its own", "profile show 'prf_edge'", "prod")

		_, _, errText = lib("profile", verb, "absent")
		wantAll(t, verb+" an absent profile", errText, "there is no shared profile 'absent'", "--library makes one", "help profile set")
	}
	lacks(t, "reads", reads(), "/adoptions", "-revisions/")
}

func TestLibraryUses(t *testing.T) {
	reads := libraryServer(t, 61, libraryAnswers())
	code, out, errText := lib("fragment", "uses", "ntp")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errText)
	}
	wantAll(t, "fragment uses", out, "Library fragment ntp, revision 2 (frv_ntp2).",
		"Profiles holding it:", "PROFILE OF HOLDS", "base library revision 1 (frv_ntp1)", "edge cluster prod revision 2 (frv_ntp2)",
		"Clusters using it:", "CLUSTER ADOPTED HEAD RELEASE MACHINES VIA",
		"lab-a frv_ntp1 (revision 1) frv_ntp2 (revision 2) rel_1 2 -", "prod frv_ntp2 (revision 2) frv_ntp2 (revision 2) - 1 base",
		"Cluster profiles and clusters are those you may see.")
	lacks(t, "fragment uses", reads(), "behind")

	code, out, errText = lib("fragment", "uses", "ntp", "--behind")
	if code != 0 || !strings.Contains(reads(), "GET /fragments/frg_ntp/adoptions?behind=true") {
		t.Errorf("--behind: exit %d, reads %q, stderr %s", code, reads(), errText)
	}
	wantAll(t, "--behind", out, "base library revision 1 (frv_ntp1)", "lab-a frv_ntp1")
	lacks(t, "--behind", out, "edge", "prod")

	code, out, _ = lib("fragment", "uses", "resolvers")
	wantAll(t, "no holder, no cluster", out, "No profile holds it.", "No cluster you may see uses it.")
	code, out, _ = lib("fragment", "uses", "resolvers", "--behind")
	wantAll(t, "nothing behind", out, "No profile holds an older revision.", "No cluster you may see is behind.")
	for _, args := range [][]string{{"gone"}, {"gone", "--behind"}} {
		_, out, _ = lib(append([]string{"fragment", "uses"}, args...)...)
		wantAll(t, "taken out", out, "Library fragment gone, taken out of the library.", "What holds or uses it keeps its revision.",
			"base library revision 1 (frv_gone1)", "lab-a frv_gone1 (revision 1) removed rel_1 1 -")
	}
	lib("profile", "uses", "base", "--behind")
	wantAll(t, "profile uses --behind", reads(), "GET /profiles/prf_base/adoptions?behind=true")

	code, out, errText = lib("profile", "uses", "base")
	if code != 0 {
		t.Fatalf("profile uses: exit %d, stderr %s", code, errText)
	}
	wantAll(t, "profile uses", out, "Library profile base, revision 1 (prv_base1).", "Clusters using it:",
		"prod prv_base1 (revision 1) prv_base1 (revision 1) rel_2 1 -", "Clusters are those you may see.")
	lacks(t, "profile uses", out, "Profiles holding it")
}

// A server below revision 61 lists no holder, and uses says so.
func TestLibraryUsesOlderServer(t *testing.T) {
	a := libraryAnswers()
	a["/fragments/frg_ntp"], _, _ = strings.Cut(a["/fragments/frg_ntp"], `,"heldBy"`)
	a["/fragments/frg_ntp"] += "}"
	libraryServer(t, 56, a)
	code, out, errText := lib("fragment", "uses", "ntp")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errText)
	}
	wantAll(t, "uses below 61", out, "This server does not list the profiles that hold it (needs API revision 61).", "lab-a")
	lacks(t, "uses below 61", out, "No profile holds it.")
	_, out, _ = lib("-o", "json", "fragment", "uses", "ntp")
	lacks(t, "-o json below 61", out, "heldBy")
}

func TestLibraryUsesJSON(t *testing.T) {
	a := libraryAnswers()
	a["/fragments/frg_ntp/adoptions"] = strings.TrimSuffix(a["/fragments/frg_ntp/adoptions"], "}") + `,"next":"BWSYNTH-next"}`
	libraryServer(t, 61, a)
	code, out, errText := lib("-o", "json", "fragment", "uses", "ntp")
	var got struct {
		Items  []map[string]any
		Next   string
		HeldBy []map[string]any
	}
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil || len(got.Items) != 2 || len(got.HeldBy) != 2 || got.Next != "BWSYNTH-next" {
		t.Fatalf("exit %d, %v, stderr %s:\n%s", code, err, errText, out)
	}
	want := map[string]any{"profile": "prf_base", "cluster": nil, "name": "base", "revision": "prv_base1", "fragmentRevision": "frv_ntp1", "number": float64(1)}
	if !maps.Equal(got.HeldBy[0], want) {
		t.Errorf("heldBy[0] = %v, want it as served", got.HeldBy[0])
	}
	_, out, _ = lib("-o", "json", "fragment", "uses", "ntp", "--behind")
	got.HeldBy = nil
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.HeldBy) != 1 || len(got.Items) != 1 {
		t.Errorf("--behind: %v:\n%s", err, out)
	}
	_, out, _ = lib("-o", "json", "profile", "uses", "base")
	lacks(t, "profile uses -o json", out, "heldBy")
}

// A page of clusters leaves the holders whole: they are no part of the page.
func TestLibraryUsesPages(t *testing.T) {
	a := libraryAnswers()
	row := func(cluster string) string {
		return `{"cluster":"` + cluster + `","revision":"frv_ntp1","adoptionRevision":1,"behind":true,"release":null,"via":null,"machines":[]}`
	}
	a["/fragments/frg_ntp/adoptions?limit=1"] = `{"items":[` + row("cl_a") + `],"next":"BWSYNTH-next"}`
	a["/fragments/frg_ntp/adoptions?limit=1&cursor=BWSYNTH-next"] = `{"items":[` + row("cl_b") + `]}`
	a["/fragments/frg_ntp/adoptions"] = `{"items":[` + row("cl_a") + `],"next":"BWSYNTH-next"}`
	a["/fragments/frg_ntp/adoptions?cursor=BWSYNTH-next"] = `{"items":[` + row("cl_b") + `]}`
	libraryServer(t, 61, a)
	for _, c := range []struct {
		name     string
		args     []string
		clusters string
		next     string
	}{
		{"--limit", []string{"--limit", "1"}, "cl_a", "BWSYNTH-next"},
		{"--cursor", []string{"--limit", "1", "--cursor", "BWSYNTH-next"}, "cl_b", ""},
		{"--all", []string{"--all"}, "cl_a cl_b", ""},
	} {
		code, out, errText := lib(append([]string{"-o", "json", "fragment", "uses", "ntp"}, c.args...)...)
		var got struct {
			Items  []struct{ Cluster string }
			Next   string
			HeldBy []struct{ Name string }
		}
		if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil {
			t.Fatalf("%s: exit %d, %v, stderr %s", c.name, code, err, errText)
		}
		var clusters []string
		for _, x := range got.Items {
			clusters = append(clusters, x.Cluster)
		}
		if strings.Join(clusters, " ") != c.clusters || got.Next != c.next || len(got.HeldBy) != 2 {
			t.Errorf("%s: clusters %v, next %q, %d holders; want %s, %q, 2", c.name, clusters, got.Next, len(got.HeldBy), c.clusters, c.next)
		}
	}
}

// Below revision 47 a fragment has no Talos version, so the command an empty library names has none.
func TestEmptyLibraryOlderServer(t *testing.T) {
	a := libraryAnswers()
	a["/fragments"] = `{"items":[]}`
	libraryServer(t, 44, a)
	_, out, _ := lib("fragment", "list")
	wantAll(t, "fragment list", out, "fragment set <name> --library --draft <draft>")
	lacks(t, "fragment list", out, "--contract")
}

// The old command is refused with the new one's name, and reads nothing.
func TestAdoptionsIsUses(t *testing.T) {
	reads := libraryServer(t, 61, libraryAnswers())
	for _, noun := range []string{"fragment", "profile"} {
		code, out, errText := lib(noun, "adoptions", "ntp", "--behind")
		if code != 2 || out != "" || !strings.Contains(errText, noun+" adoptions is now "+noun+" uses") {
			t.Errorf("%s adoptions: exit %d, stdout %q, stderr %s", noun, code, out, errText)
		}
	}
	if got := reads(); got != "" {
		t.Errorf("read %q", got)
	}
}

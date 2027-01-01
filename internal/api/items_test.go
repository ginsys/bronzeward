package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// Attach and detach of a fragment or a profile as a change that waits (persistence-api.md §3.7).

// itemEnv is a comparison environment with a client that writes changes.
type itemEnv struct {
	comparisonEnv
	n int
}

// newItemEnv is a worker that runs a release of the imported text and the site fragment "network".
func newItemEnv(t *testing.T) *itemEnv {
	t.Helper()
	e := &itemEnv{comparisonEnv: newComparisonEnv(t, comparisonImport(t, "mine"), comparisonFragment(), "")}
	e.api = e.buildWith(deps{ing: &fakeIngester{latest: 1}}, options{}) // the write is keyed: it wants fingerprints
	return e
}

// labels is a fragment that gives each name its value as a node label.
func labels(pairs ...string) string {
	out := "version: v1alpha1\nmachine:\n  nodeLabels:\n"
	for i := 0; i < len(pairs); i += 2 {
		out += "    " + pairs[i] + ": " + pairs[i+1] + "\n"
	}
	return out
}

// revision stores text as a revision of the fragment name, the cluster's own or, with shared, the
// library's.
func (e *itemEnv) revision(shared bool, name, layer, text string, marks ...ingest.Path) string {
	e.t.Helper()
	src, frv := e.ingested(text, marks...), id.New(id.FragmentRevision)
	var cluster any = e.cluster
	if shared {
		cluster = nil
	}
	e.store(`INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())`, "fragment_reference", src, frv, cluster, name, layer, src.document, e.seed, src.embedded)
	return frv
}

// head is a head of name at frv, nil for a removed one.
func (e *itemEnv) head(shared bool, name, layer string, frv any) string {
	e.t.Helper()
	frg := id.New(id.Fragment)
	var cluster any = e.cluster
	scope := "cluster"
	if shared {
		cluster, scope = nil, "library"
	}
	mustExec(e.t, e.db, `INSERT INTO fragment (id, cluster, scope, name, layer, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, frg, cluster, scope, name, layer, frv)
	return frg
}

type libItem struct{ head, revision string }

// item is a fragment of name in the layer, at a head of the scope that holds one revision of text.
func (e *itemEnv) item(shared bool, name, layer, text string) libItem {
	e.t.Helper()
	frv := e.revision(shared, name, layer, text)
	return libItem{e.head(shared, name, layer, frv), frv}
}

func (e *itemEnv) post(token, body, key string) (int, map[string]any, string) {
	e.t.Helper()
	if key == "" {
		e.n++
		key = "k-item-" + strings.Repeat("0", 8) + id.New(id.Change)[4:12]
	}
	rec := e.do(e.api, call{method: "POST", path: prefix + "/clusters/" + e.cluster + "/changes", token: token, key: key, body: body})
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return rec.Code, out, rec.Body.String()
}

// attach is the body that attaches i at place, detach the one that detaches it.
func attach(place string, i libItem, base ...float64) string {
	return changeAt(place, map[string]any{"act": "attach", "fragment": i.head, "revision": i.revision}, base...)
}

func detaches(place string, i libItem, base ...float64) string {
	return changeAt(place, map[string]any{"act": "detach", "fragment": i.head}, base...)
}

// stored writes body as author and returns the row.
func (e *itemEnv) stored(body string) map[string]any {
	e.t.Helper()
	code, out, raw := e.post(e.human("h-author"), body, "")
	if code != http.StatusCreated && code != http.StatusOK {
		e.t.Fatalf("%s: %d %s", body, code, raw)
	}
	return out
}

func (e *itemEnv) refused(name, token, body string, status int, rule string) map[string]any {
	e.t.Helper()
	before := e.rows()
	code, out, raw := e.post(token, body, "")
	if got, _ := out["rule"].(string); code != status || got != rule {
		e.t.Errorf("%s: %d rule %q; want %d %q (%s)", name, code, got, status, rule, raw)
	}
	if after := e.rows(); after != before {
		e.t.Errorf("%s: the rows went from %s to %s", name, before, after)
	}
	return out
}

// rows is every stored change, whole.
func (e *itemEnv) rows() (all string) {
	e.t.Helper()
	if err := e.db.QueryRow(`SELECT coalesce(string_agg(w::text, ';' ORDER BY w.id), '') FROM waiting_change w`).Scan(&all); err != nil {
		e.t.Fatal(err)
	}
	return all
}

func (e *itemEnv) waiting() comparisonBody {
	e.t.Helper()
	_, b := e.compare(e.human("h-importer"))
	return b
}

func nodeLabel(name string) string { return "/machine/nodeLabels/" + name }

// §3.7: attach and detach are stored as a row, one for a place and an item; the row names the item
// and, for attach, the number of its revision.
func TestItemWriteListUndo(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	made := e.stored(attach("all", ntp))
	want := map[string]any{"place": "all", "act": "attach", "fragment": ntp.head, "itemRevision": ntp.revision,
		"itemName": "ntp", "itemRevisionNumber": 1.0}
	for k, v := range want {
		if made[k] != v {
			t.Errorf("row %s is %v; want %v (%v)", k, made[k], v, made)
		}
	}
	if _, ok := made["value"]; ok {
		t.Errorf("an item's row has a value: %v", made)
	}
	list := func() []map[string]any {
		return decode[listPage[map[string]any]](t, e.do(e.api, call{method: "GET",
			path: prefix + "/clusters/" + e.cluster + "/changes", token: author}), http.StatusOK).Items
	}
	if got := list(); len(got) != 1 || got[0]["itemName"] != "ntp" || got[0]["itemRevisionNumber"] != 1.0 {
		t.Fatalf("list %v", got)
	}

	// A second write of the place and item replaces the row, the act and the revision included.
	code, gone, raw := e.post(author, detaches("all", ntp, made["revision"].(float64)), "")
	if code != http.StatusOK || gone["id"] != made["id"] || gone["act"] != "detach" || gone["itemName"] != "ntp" {
		t.Fatalf("%d %s", code, raw)
	}
	for _, k := range []string{"itemRevision", "itemRevisionNumber"} {
		if _, ok := gone[k]; ok {
			t.Errorf("a detach names %s: %v", k, gone)
		}
	}
	if n := count(t, e.db, "SELECT count(*) FROM waiting_change WHERE item_revision IS NOT NULL"); n != 0 {
		t.Errorf("%d rows hold a revision after the detach", n)
	}
	rec := e.do(e.api, call{method: "DELETE", key: "k-undo-item-000001", token: author,
		path: prefix + "/clusters/" + e.cluster + "/changes/" + gone["id"].(string) + "?baseRevision=2"})
	if rec.Code != http.StatusNoContent || len(list()) != 0 {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body)
	}
}

// §3.7 "Refusals of a write" for attach and detach: each beside an accepted write.
func TestItemRefusals(t *testing.T) {
	e := newItemEnv(t)
	author, viewer := e.human("h-author"), e.human("h-viewer")
	own := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	older := own.revision
	newer := e.revision(false, "ntp", "cluster", labels("ntp", "o2"))
	mustExec(t, e.db, `UPDATE fragment SET head_revision_id = $2, head_revision = 2 WHERE id = $1`, own.head, newer)
	own.revision = newer
	shared := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	other := e.item(true, "logs", "cluster", labels("logs", "g1"))
	removed := e.item(true, "gone", "cluster", labels("gone", "r1"))
	mustExec(t, e.db, `UPDATE fragment SET head_revision_id = NULL, head_revision = 2 WHERE id = $1`, removed.head)
	moved := e.item(true, "moved", "cluster", labels("moved", "m1"))
	moved.revision = e.revision(true, "moved", "site", labels("moved", "m2"))
	mark := ingest.Path{Pointer: []string{"machine", "nodeLabels", "secretly"}}
	referencing := libItem{revision: e.revision(true, "secretly", "cluster", labels("secretly", "not-a-real-secret"), mark)}
	referencing.head = e.head(true, "secretly", "cluster", referencing.revision)
	// A fragment of another cluster, with a name this one does not use.
	elsewhere := id.New(id.Cluster)
	mustExec(t, e.db, `INSERT INTO cluster (id, name, endpoint, contract, talos_cluster_id, created_at)
		VALUES ($1, 'other', 'https://other.test:6443', 'v1.14', 'MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=', now())`, elsewhere)
	here := e.cluster
	e.cluster = elsewhere
	theirs := e.item(false, "theirs", "cluster", labels("theirs", "t1"))
	e.cluster = here
	gone := e.item(false, "dropped", "cluster", labels("dropped", "d1"))
	mustExec(t, e.db, `UPDATE fragment SET head_revision_id = NULL, head_revision = 2 WHERE id = $1`, gone.head)
	body := func(m map[string]any) string { return changeAt("all", m) }
	profile, prv := e.adoptedSharedProfile("set")
	foreign := id.New(id.Profile)
	mustExec(t, e.db, `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, 'cluster', 'theirs', NULL, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, foreign, elsewhere)
	detachProfile := func(head string) string { return body(map[string]any{"act": "detach", "profile": head}) }
	attachProfile := func(revision string) string {
		return body(map[string]any{"act": "attach", "profile": profile, "revision": revision})
	}
	for _, tc := range []struct{ name, body string }{
		{"no item", body(map[string]any{"act": "detach"})},
		{"two items", body(map[string]any{"act": "detach", "fragment": own.head, "profile": id.New(id.Profile)})},
		{"attach with no revision", body(map[string]any{"act": "attach", "fragment": own.head})},
		{"detach with a revision", body(map[string]any{"act": "detach", "fragment": own.head, "revision": own.revision})},
		{"a name for an item", body(map[string]any{"act": "detach", "fragment": "ntp"})},
		{"a value", body(map[string]any{"act": "detach", "fragment": own.head, "value": "x"})},
		{"a pointer", body(map[string]any{"act": "detach", "fragment": own.head, "pointer": "/a"})},
		{"a document", body(map[string]any{"act": "detach", "fragment": own.head, "document": ""})},
		{"a card", body(map[string]any{"act": "attach", "fragment": own.head, "revision": own.revision, "card": "eth0"})},
		{"an item with set", body(map[string]any{"act": "set", "fragment": own.head, "pointer": "/a", "value": "x"})},
	} {
		if code, _, raw := e.post(author, tc.body, ""); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", tc.name, code, raw)
		}
	}
	for _, tc := range []struct {
		name, token, body string
		status            int
		rule              string
	}{
		{"a viewer", viewer, attach("all", own), 403, ""},
		{"an unknown fragment", author, detaches("all", libItem{head: id.New(id.Fragment)}), 404, ""},
		{"an unknown revision", author, attach("all", libItem{own.head, id.New(id.FragmentRevision)}), 404, ""},
		{"another name's revision", author, attach("all", libItem{own.head, other.revision}), 404, ""},
		{"the library's revision under the cluster's item", author, attach("all", libItem{own.head, shared.revision}), 404, ""},
		{"another cluster's fragment", author, attach("all", theirs), 404, ""},
		{"detach of another cluster's fragment", author, detaches("all", theirs), 404, ""},
		{"an older own revision", author, attach("all", libItem{own.head, older}), 422, "revision-not-current"},
		{"a removed own head", author, attach("all", gone), 422, "revision-not-current"},
		{"a removed shared head", author, attach("all", removed), 422, "library-removed"},
		{"a shared revision in another layer", author, attach("all", moved), 422, ""},
		{"a shared revision with a secret", author, attach("all", referencing), 422, "library-reference"},
		{"a base where no row is", author, attach("all", shared, 7), 409, "stale-base"},
		{"an unknown profile", author, detachProfile(id.New(id.Profile)), 404, ""},
		{"another cluster's profile", author, detachProfile(foreign), 404, ""},
		{"an unknown profile revision", author, attachProfile(id.New(id.ProfileRevision)), 404, ""},
	} {
		e.refused(tc.name, tc.token, tc.body, tc.status, tc.rule)
	}
	// The controls: a removed item can be detached, and the current revisions attached.
	e.stored(detachProfile(profile))
	e.empty()
	e.stored(attachProfile(prv))
	e.empty()
	e.stored(detaches("worker", removed))
	row := e.stored(attach("all", shared))
	e.refused("the row not seen", author, attach("all", shared), 409, "stale-base")
	// One name, own and library as one, at places that share a machine.
	for _, place := range []string{"all", "worker", "controlplane", e.machine} {
		if over := e.refused("own beside shared at "+place, e.human("h-importer"), attach(place, own), 409, "overlaps"); over["change"] != row["id"] {
			t.Errorf("overlaps at %s: %v", place, over)
		}
	}
	e.stored(attach("controlplane", e.item(false, "logs", "cluster", labels("logs", "o1"))))
	e.stored(attach("worker", other))
	e.refused("a role beside the machine", e.human("h-importer"), attach(e.machine, other), 409, "overlaps")
}

// §3.7: a write at a machine stores no own text, so it needs no right to read one, and a repeat of
// it gets the first answer.
func TestItemRepeatNeedsNoOwnText(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	body := attach(e.machine, ntp)
	code, _, first := e.post(e.robot, body, "k-item-repeat-000001")
	if code != http.StatusCreated {
		t.Fatalf("%d %s", code, first)
	}
	if code, _, again := e.post(e.robot, body, "k-item-repeat-000001"); code != http.StatusCreated || again != first {
		t.Fatalf("repeat: %d %s; want %s", code, again, first)
	}
	other := attach(e.machine, libItem{ntp.head, e.revision(true, "ntp", "cluster", labels("ntp", "l2"))})
	if code, _, raw := e.post(e.robot, other, "k-item-repeat-000001"); code != http.StatusUnprocessableEntity ||
		!strings.Contains(raw, "idempotency-key-reused") {
		t.Errorf("the key with another revision: %d %s", code, raw)
	}
	e.refused("a typed value by the same caller", e.robot, set(e.machine, "", "/machine/env/BW_Y", "v"), 403, "own-text")
}

// §3.7 "What each act does": the item stands at the place, and every other version of its name goes
// from each machine of the place.
func TestItemComparison(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	made := e.stored(attach("all", ntp))
	b := e.waiting()
	const want = "none => place l1; from all waiting WITH A REVISION l1 | true 1"
	if got := b.line("", nodeLabel("ntp")); got != want {
		t.Errorf("attach: %s; want %s (%v)", got, want, b.changed())
	}
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("ntp") })
	if i < 0 || b.Settings[i].Would.From == nil || !slices.Equal(b.Settings[i].Changes, []string{made["id"].(string)}) {
		t.Fatalf("%+v", b.Settings)
	}
	if from := b.Settings[i].Would.From; from.Fragment != "ntp" || from.Revision != ntp.revision || from.Layer != "cluster" || !from.Waiting || from.Own {
		t.Errorf("the side %+v", from)
	}
	if b.Blocked == nil || len(b.Blocked) != 0 || !*b.Compared {
		t.Errorf("compared %v blocked %v", *b.Compared, b.Blocked)
	}

	// The same row for workers reaches the worker, for control planes does not.
	e.empty()
	e.stored(attach("controlplane", ntp))
	if got := e.waiting().line("", nodeLabel("ntp")); got != "" {
		t.Errorf("a control planes' row reaches a worker: %s", got)
	}
}

// assign gives the machine these profiles and these fragments, each as layer/name, beside its own.
func (e *itemEnv) assign(profiles []string, fragments ...string) {
	e.t.Helper()
	asr := e.publishEnv.assignmentRevision(append([]string{"standard"}, profiles...),
		append([]string{"site/network", "role/storage"}, fragments...)...)
	mustExec(e.t, e.db, `UPDATE assignment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE machine = $1`,
		e.machine, asr)
}

// label is what the comparison says of the node label name once body is the only row, "" for nothing.
func (e *itemEnv) labelWith(name string, bodies ...string) string {
	e.t.Helper()
	e.empty()
	for _, body := range bodies {
		e.stored(body)
	}
	b := e.waiting()
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel(name) })
	if i < 0 {
		return ""
	}
	out := ""
	for _, v := range []*comparedValue{b.Settings[i].Stored, b.Settings[i].Would} {
		if v == nil {
			out += "- "
		} else {
			out += outcome(v.configurationValue) + " "
		}
	}
	return strings.TrimSpace(out)
}

// Detach takes away the stored revisions of the item's own head, attach those of its name, the
// cluster's own and the library's alike.
func TestItemTakesAway(t *testing.T) {
	e := newItemEnv(t)
	own := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	shared := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	e.assign(nil, "cluster/ntp")
	for name, tc := range map[string]struct {
		bodies []string
		want   string
	}{
		"attach the library's at workers": {[]string{attach("worker", shared)}, "o1 l1"},
		"attach the library's at all":     {[]string{attach("all", shared)}, "o1 l1"},
		"detach the library's":            {[]string{detaches("all", shared)}, "o1 o1"},
		"detach the cluster's own":        {[]string{detaches("all", own)}, "o1 -"},
		"detach at another role":          {[]string{detaches("controlplane", own)}, "o1 o1"},
		"detach beside an attach":         {[]string{detaches("all", own), attach(e.machine, e.item(true, "ntp2", "cluster", labels("ntp", "n2")))}, "o1 n2"},
	} {
		if got := e.labelWith("ntp", tc.bodies...); got != tc.want {
			t.Errorf("%s: %q; want %q", name, got, tc.want)
		}
	}
}

// What a row attaches is what the machine gets when its assignment holds the item.
func TestItemAttachAsAssigned(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	e.stored(attach("all", ntp))
	would := e.waiting()
	e.empty()
	e.assign(nil, "cluster/ntp")
	e.stored(set("all", "", "/machine/env/BW_UNUSED", "x")) // a row that lists nothing of the label
	i := slices.IndexFunc(would.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("ntp") })
	if i < 0 {
		t.Fatalf("%v", would.changed())
	}
	got := e.read(e.human("h-importer")).line("", nodeLabel("ntp"))
	if want := would.Settings[i].Would; got != "place o1" || want.DecidedBy != "place" || outcome(want.configurationValue) != "o1" {
		t.Errorf("assigned %q, attached %s %s", got, want.DecidedBy, outcome(want.configurationValue))
	}
}

// §3.7: an item that takes the place of one of its name takes that one's position in today's order,
// also from another layer. The cluster's own x stands after z, so the library's x that takes its
// place still wins over z. A save keeps what the comparison shows, so the composition of these two
// names as stored selections, which orders by layer and would give z's, is no measure here.
func TestItemTakesPositionFromAnotherLayer(t *testing.T) {
	e := newItemEnv(t)
	z := e.item(true, "z", "cluster", labels("k", "from-z"))
	e.item(false, "x", "cluster", labels("k", "from-own-x"))
	lib := e.item(true, "x", "global", labels("k", "from-library-x"))
	e.adopt("fragment", "z", z.head, z.revision, 1)
	e.assign(nil, "cluster/z", "cluster/x")
	e.stored(attach("all", lib))
	b := e.waiting()
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("k") })
	if i < 0 || b.Settings[i].Would == nil || b.Settings[i].Would.From == nil || len(b.Blocked) > 0 {
		t.Fatalf("no winner: %+v %+v", b.Settings, b.Blocked)
	}
	would := b.Settings[i].Would
	if got := outcome(would.configurationValue) + " " + would.From.Fragment + " " + would.From.Layer; got != "from-library-x x global" {
		t.Errorf("would is %q", got)
	}
}

// A version that a profile brings keeps its place: a fragment's detach leaves it, and another
// version is not attached to a machine that the profile reaches.
func TestItemComesWithProfile(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l2"))
	pinned := e.revision(true, "ntp", "cluster", labels("ntp", "l1"))
	base, _ := e.adoptedSharedProfile("base", pinned)
	e.assign([]string{"base"})
	for _, place := range []string{"all", "worker", e.machine} {
		p := e.refused("attach at "+place, e.human("h-author"), attach(place, ntp), 409, "comes-with-profile")
		if profile, _ := p["profile"].(map[string]any); profile["name"] != "base" || profile["id"] != base {
			t.Errorf("the refusal names %v", p["profile"])
		}
	}
	// The controls: a place that the profile does not reach, the pinned version, and a detach.
	e.stored(attach("controlplane", ntp))
	e.empty()
	e.stored(attach("all", libItem{ntp.head, pinned}))
	if got := e.labelWith("ntp", detaches("all", ntp)); got != "l1 l1" {
		t.Errorf("a fragment's detach takes what the profile brings: %q", got)
	}

	// A publication that gives the machine the profile after the row leaves two versions.
	e.assign(nil)
	e.empty()
	row := e.stored(attach("all", ntp))
	e.assign([]string{"base"})
	b := e.waiting()
	i := slices.IndexFunc(b.Blocked, func(x comparisonBlocked) bool { return x.Change == row["id"] })
	if i < 0 || b.Blocked[i].Kind != blockedPlace || !strings.Contains(b.Blocked[i].Message, "ntp") ||
		!strings.Contains(b.Blocked[i].Message, "base") {
		t.Errorf("blocked %+v", b.Blocked)
	}
}

// The references of an attached text count for a typed value of the place, and a caller who does not
// pass is told which settings the items touch, with no value.
func TestItemReferencesAndReaders(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	// The secret is taken out of the stored text; the other value stays in it.
	pass := e.referencing("creds", "pw", "seen", "sentinel-plain")
	typed := set("all", "", nodeLabel("pw"), "v")
	value := e.stored(typed)["id"]
	e.stored(attach("all", pass))
	if b := e.waiting(); !slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool {
		return x.Kind == blockedDoesNotFit && x.Change == value
	}) {
		t.Errorf("the typed value beside an attached reference fits: %+v", b.Blocked)
	}
	e.empty()
	row := e.stored(attach("all", pass))
	refusal := e.refused("a value over an attached reference", author, typed, 422, "secret-not-here")

	body, b := e.compare(e.robot)
	said, err := json.Marshal(refusal)
	if err != nil || !b.Withheld || len(b.Settings) != 2 || b.Settings[0].Pointer != nodeLabel("pw") || b.Settings[0].Would != nil ||
		!slices.Equal(b.Settings[0].Changes, []string{row["id"].(string)}) {
		t.Errorf("%v %s", err, body)
	}
	for _, text := range []string{body, string(said)} {
		if strings.Contains(text, "sentinel-plain") || strings.Contains(text, "not-a-real-secret") {
			t.Errorf("a value of an attached text is told: %s", text)
		}
	}
}

// referencing is a fragment of the cluster's own whose label mark holds a reference, beside the
// labels of more.
func (e *itemEnv) referencing(name, mark string, more ...string) libItem {
	e.t.Helper()
	i := libItem{revision: e.revision(false, name, "cluster", labels(append([]string{mark, "not-a-real-secret"}, more...)...),
		ingest.Path{Pointer: []string{"machine", "nodeLabels", mark}})}
	i.head = e.head(false, name, "cluster", i.revision)
	return i
}

// A row that the write would no longer take brings no reference: it is not applied.
func TestItemStaleAttachBringsNoReference(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	first, second := e.referencing("first", "one"), e.referencing("second", "two")
	e.stored(attach("all", first))
	e.stored(attach("all", second))
	for _, label := range []string{"one", "two"} {
		e.refused("a value over the reference of "+label, author, set("all", "", nodeLabel(label), "v"), 422, "secret-not-here")
	}
	mustExec(t, e.db, "UPDATE fragment SET head_revision_id = $2 WHERE id = $1", first.head,
		e.revision(false, "first", "cluster", labels("one", "plain")))
	e.stored(set("all", "", nodeLabel("one"), "v"))
	e.refused("a value over the reference that still comes", author, set("all", "", nodeLabel("two"), "v"), 422, "secret-not-here")

	// A row that names another cluster's fragment brings none either.
	row := e.stored(attach("all", e.referencing("third", "three")))["id"]
	elsewhere, here := id.New(id.Cluster), e.cluster
	mustExec(t, e.db, `INSERT INTO cluster (id, name, endpoint, contract, talos_cluster_id, created_at)
		VALUES ($1, 'other', 'https://other.test:6443', 'v1.14', 'MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=', now())`, elsewhere)
	e.cluster = elsewhere
	theirs := e.referencing("theirs", "three")
	e.cluster = here
	mustExec(t, e.db, "UPDATE waiting_change SET fragment = $2, item_revision = $3 WHERE id = $1", row, theirs.head, theirs.revision)
	e.stored(set("all", "", nodeLabel("three"), "v"))
}

// A write and a save or a taking out of its library item wait for one another, in both orders. A save
// that comes first holds the lock on the item's head that a taking out holds, so it has no case of its
// own.
func TestItemAttachAndTakingOut(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	type answer struct {
		code int
		raw  string
	}
	write := func(body string) <-chan answer {
		out := make(chan answer, 1)
		go func() {
			code, _, raw := e.post(author, body, "")
			out <- answer{code, raw}
		}()
		return out
	}
	begin := func() *sql.Tx {
		tx, err := e.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback() })
		return tx
	}

	gone := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	tx := begin()
	mustExec(t, tx, `UPDATE fragment SET head_revision_id = NULL, head_revision = 2 WHERE id = $1`, gone.head)
	attached := write(attach("all", gone))
	waitForLockWaits(t, e.db, 1)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if a := <-attached; a.code != http.StatusUnprocessableEntity || !strings.Contains(a.raw, "library-removed") {
		t.Errorf("an attach behind a taking out: %d %s", a.code, a.raw)
	}

	// The write first: it is stopped at its row, by an uncommitted row of the same target. A save that
	// comes first takes the same head lock as a taking out, so that order has no case of its own.
	for i, tc := range []struct {
		name, method string
		status       int
		body         func(libItem) string
	}{
		{"logs", "DELETE", http.StatusNoContent, func(i libItem) string { return attach("all", i) }},
		{"time", "PUT", http.StatusOK, func(i libItem) string { return detaches("all", i) }},
	} {
		kept := e.item(true, tc.name, "cluster", labels(tc.name, "g1"))
		tx = begin()
		mustExec(t, tx, `INSERT INTO waiting_change (id, cluster, act, place, fragment, text, author, at, revision)
			VALUES ($1, $2, 'detach', 'all', $3, '', $4, now(), $5)`,
			id.New(id.Change), e.cluster, kept.head, e.principalOf("h-author"), 1000000+i)
		attached = write(tc.body(kept))
		waitForLockWaits(t, e.db, 1)
		then := call{method: tc.method, path: libraryPath(tc.name), token: author, key: "k-item-library-0000" + tc.name}
		if tc.method == "DELETE" {
			then.path += "?baseRevision=" + kept.revision
		} else {
			body, err := json.Marshal(map[string]any{"document": labels(tc.name, "g2"), "contract": "v1.14", "baseRevision": kept.revision})
			if err != nil {
				t.Fatal(err)
			}
			then.body = string(body)
		}
		moved := make(chan answer, 1)
		go func() {
			rec := e.do(e.api, then)
			moved <- answer{rec.Code, rec.Body.String()}
		}()
		waitForLockWaits(t, e.db, 2)
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		if a := <-attached; a.code != http.StatusCreated {
			t.Errorf("the write before a %s: %d %s", tc.method, a.code, a.raw)
		}
		if a := <-moved; a.code != tc.status {
			t.Errorf("the %s behind a write: %d %s", tc.method, a.code, a.raw)
		}
	}
}

// Once a role is recorded a detach and an attach of one name can reach one machine: the detach stands
// as one that does not fit.
func TestItemDetachBesideAttachOfName(t *testing.T) {
	e := newItemEnv(t)
	own := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	e.assign(nil, "cluster/ntp")
	detach := e.stored(detaches("worker", own))["id"]
	library := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	attached := e.stored(attach("controlplane", library))["id"]
	mustExec(t, e.db, "UPDATE waiting_change SET place = 'all'")
	b := e.waiting()
	if len(b.Blocked) != 1 || b.Blocked[0].Kind != blockedDoesNotFit || b.Blocked[0].Change != detach {
		t.Errorf("blocked %+v", b.Blocked)
	}
	for _, s := range b.Settings {
		if slices.Contains(s.Changes, detach.(string)) {
			t.Errorf("the detach that does not fit touches %s", s.Pointer)
		}
	}

	// The attach does not fit either once the library takes the name out, and the detach stays out.
	mustExec(t, e.db, "UPDATE fragment SET head_revision_id = NULL, head_revision = 2 WHERE id = $1", library.head)
	b = e.waiting()
	blocked := []string{}
	for _, x := range b.Blocked {
		blocked = append(blocked, x.Change)
	}
	if len(blocked) != 2 || !slices.Contains(blocked, detach.(string)) || !slices.Contains(blocked, attached.(string)) || len(touchedSettings(b)) != 0 {
		t.Errorf("blocked %+v moved %q", b.Blocked, touchedSettings(b))
	}
}

// touchedSettings is the settings that a row touches or that change.
func touchedSettings(b comparisonBody) (out []string) {
	for _, s := range b.Settings {
		if len(s.Changes) > 0 || s.Changed != nil && *s.Changed {
			out = append(out, s.Document+" "+s.Pointer)
		}
	}
	return out
}

// An attach of a text that already stands at its place changes nothing, so its row lists nothing.
func TestItemAttachWhatStands(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	e.assign(nil, "cluster/ntp")
	e.stored(attach("all", ntp))
	if b := e.waiting(); len(b.Changes) != 1 || len(touchedSettings(b)) != 0 || len(b.Blocked) != 0 {
		t.Errorf("blocked %+v moved %q", b.Blocked, touchedSettings(b))
	}
	if raw, b := e.compare(e.robot); len(b.Changes) != 1 || len(b.Settings) != 0 {
		t.Errorf("%.600s", raw)
	}
	// The control: at the machine's own place it stands a second time, above.
	e.empty()
	e.stored(attach(e.machine, ntp))
	if b := e.waiting(); !slices.Contains(touchedSettings(b), " "+nodeLabel("ntp")) {
		t.Errorf("moved %q", touchedSettings(b))
	}
}

// Detaching a fragment that a profile also brings takes nothing away, so its row lists nothing.
func TestItemDetachBesideProfileCopy(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	e.adoptedSharedProfile("base", ntp.revision)
	e.adopt("fragment", "ntp", ntp.head, ntp.revision, 1)
	e.assign([]string{"base"}, "cluster/ntp")
	e.stored(detaches("all", ntp))
	if raw, b := e.compare(e.robot); len(b.Changes) != 1 || len(b.Settings) != 0 {
		t.Errorf("%.600s", raw)
	}
	// A caller who passes sees the profile's value stay.
	b := e.waiting()
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("ntp") })
	if b.Compared == nil || !*b.Compared || i < 0 || b.Settings[i].Would == nil || outcome(b.Settings[i].Would.configurationValue) != "l1" {
		t.Fatalf("compared %v, settings %+v", b.Compared, b.Settings)
	}
	if len(touchedSettings(b)) != 0 || len(b.Blocked) != 0 {
		t.Errorf("blocked %+v moved %q", b.Blocked, touchedSettings(b))
	}
}

// A typed row around a setting that only an attached text gives adds no line of its own.
func TestItemTypedRowAroundAttachWithheld(t *testing.T) {
	e := newItemEnv(t)
	e.stored(attach("all", e.item(true, "ntp", "cluster", labels("ntp", "l1"))))
	e.stored(unvalued("leave-out", "all", "", "/machine/nodeLabels"))
	raw, b := e.compare(e.robot)
	if len(b.Settings) != 1 || b.Settings[0].Pointer != nodeLabel("ntp") || len(b.Settings[0].Changes) != 2 {
		t.Errorf("%.600s", raw)
	}
}

// An attach of a text that stands, which another row takes away, brings it again and lists it.
func TestItemAttachBringsBackWhatAnotherTakes(t *testing.T) {
	e := newItemEnv(t)
	own := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	e.assign(nil, "cluster/ntp")
	stands := e.stored(attach("controlplane", own))["id"].(string)
	e.stored(attach("worker", e.item(true, "ntp", "cluster", labels("ntp", "l1"))))
	mustExec(t, e.db, "UPDATE waiting_change SET place = 'all' WHERE id = $1", stands) // as a role recorded later
	for _, token := range []string{e.human("h-importer"), e.robot} {
		raw, b := e.compare(token)
		if i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("ntp") }); i < 0 ||
			!slices.Contains(b.Settings[i].Changes, stands) {
			t.Errorf("%.900s", raw)
		}
	}
}

// Each kind of attach row, and what the write and the three readers of the rows say of it: whether the
// row's name stands, whether its text is taken, and whether it brings its references.
func TestItemAttachRowKinds(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	seed := e.item(true, "seed", "cluster", labels("seed", "s"))
	elsewhere, here := id.New(id.Cluster), e.cluster
	mustExec(t, e.db, `INSERT INTO cluster (id, name, endpoint, contract, talos_cluster_id, created_at)
		VALUES ($1, 'other', 'https://other.test:6443', 'v1.14', 'MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=', now())`, elsewhere)
	save := func(i libItem, shared bool, name string) {
		mustExec(t, e.db, "UPDATE fragment SET head_revision_id = $2 WHERE id = $1", i.head,
			e.revision(shared, name, "cluster", labels(name, "later")))
	}
	shared := func(name string) libItem {
		frv := e.revision(true, name, "cluster", labels(name, "not-a-real-secret"),
			ingest.Path{Pointer: []string{"machine", "nodeLabels", name}})
		return libItem{e.head(true, name, "cluster", frv), frv}
	}
	for _, c := range []struct {
		name                     string
		item                     func() libItem
		shared                   bool // the scope of the item, which the detach beside it is not
		status                   int
		rule                     string
		named, references, taken bool
	}{
		{"own-current", func() libItem { return e.item(false, "own-current", "cluster", labels("own-current", "v")) },
			false, 201, "", true, false, true},
		{"own-reference", func() libItem { return e.referencing("own-reference", "own-reference") },
			false, 201, "", true, true, true},
		{"own-stale", func() libItem {
			i := e.referencing("own-stale", "own-stale")
			save(i, false, "own-stale")
			return i
		}, false, 422, "revision-not-current", true, false, false},
		{"shared-current", func() libItem { return e.item(true, "shared-current", "cluster", labels("shared-current", "v")) },
			true, 201, "", true, false, true},
		{"shared-older", func() libItem {
			i := e.item(true, "shared-older", "cluster", labels("shared-older", "v"))
			save(i, true, "shared-older")
			return i
		}, true, 201, "", true, false, true},
		{"shared-reference", func() libItem { return shared("shared-reference") },
			true, 422, "library-reference", true, false, false},
		{"removed", func() libItem {
			i := shared("removed")
			mustExec(t, e.db, "UPDATE fragment SET head_revision_id = NULL, head_revision = 2 WHERE id = $1", i.head)
			return i
		}, true, 422, "library-removed", true, false, false},
		{"foreign", func() libItem {
			e.cluster = elsewhere
			defer func() { e.cluster = here }()
			return e.referencing("foreign", "foreign")
		}, false, 404, "", false, false, false},
	} {
		item := c.item()
		other := e.item(!c.shared, c.name, "cluster", labels(c.name, "other"))
		e.empty()
		code, out, raw := e.post(author, attach("all", item), "")
		if rule, _ := out["rule"].(string); code != c.status || rule != c.rule {
			t.Errorf("%s: the write answers %d %s", c.name, code, raw)
		}
		// The row as the list can hold it, whatever the write says of it now.
		e.empty()
		e.stored(attach("all", seed))
		mustExec(t, e.db, "UPDATE waiting_change SET fragment = $1, item_revision = $2", item.head, item.revision)

		tx, err := e.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		ctx := t.Context()
		_, _, roles, err := clusterRoles(ctx, tx, e.cluster)
		if err != nil {
			t.Fatal(err)
		}
		held, err := attachedAt(ctx, tx, e.cluster, "all", "", roles)
		if err != nil {
			t.Fatal(err)
		}
		beside, err := rowOfName(ctx, tx, e.cluster, "all", "", itemHead{kind: "fragment", id: "none", name: c.name}, roles)
		if err != nil {
			t.Fatal(err)
		}
		m, err := standing(ctx, tx, e.cluster, e.machine)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := waitingRows(ctx, tx, e.cluster, e.machine)
		if err != nil {
			t.Fatal(err)
		}
		// A detach of the name's other head does not fit where the comparison counts the attach's name.
		items, err := itemsOf(ctx, tx, e.cluster, m, append(rows,
			waitingRow{id: "detach", place: "all", act: "detach", fragment: other.head}))
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		refused := func(change string) bool {
			return slices.ContainsFunc(items.refused, func(r *waitingRow) bool { return r.id == change })
		}
		if got := slices.Contains(held, item.revision); got != c.references {
			t.Errorf("%s: brings references %v", c.name, got)
		}
		if got := beside != ""; got != c.named {
			t.Errorf("%s: the write counts the name %v", c.name, got)
		}
		if got := refused("detach"); got != c.named {
			t.Errorf("%s: the comparison counts the name %v", c.name, got)
		}
		if got := !refused(rows[0].id); got != c.taken {
			t.Errorf("%s: the comparison takes the text %v", c.name, got)
		}
	}
}

// A row that names no head of the cluster or the library does not fit; the rest is compared.
func TestItemRowWithNoHead(t *testing.T) {
	e := newItemEnv(t)
	row := e.stored(attach("all", e.item(true, "ntp", "cluster", labels("ntp", "l1"))))["id"]
	e.stored(set("all", "", "/machine/env/BW_Y", "v"))
	mustExec(t, e.db, "UPDATE waiting_change SET fragment = $1 WHERE id = $2", id.New(id.Fragment), row)
	b := e.waiting()
	if len(b.Blocked) != 1 || b.Blocked[0].Kind != blockedDoesNotFit || b.Blocked[0].Change != row || b.line("", "/machine/env/BW_Y") == "" {
		t.Errorf("blocked %+v settings %+v", b.Blocked, b.Settings)
	}
	if _, w := e.compare(e.robot); !w.Withheld || len(w.Changes) != 2 {
		t.Errorf("%+v", w)
	}
}

// The same rows give the same comparison in any order, and a row moves nothing where it takes
// nothing and gives nothing.
func TestItemOrder(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	logs := e.item(true, "logs", "site", labels("logs", "g1", "ntp", "g2"))
	before, _ := e.compare(e.human("h-importer"))
	bodies := []string{attach("all", ntp), attach("worker", logs), set("all", "", nodeLabel("ntp"), "typed")}
	var answers []string
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 2, 0}} {
		e.empty()
		var ids []string
		for _, n := range order {
			ids = append(ids, e.stored(bodies[n])["id"].(string))
		}
		b := e.waiting()
		raw, err := json.Marshal([]any{b.Settings, b.Blocked})
		if err != nil {
			t.Fatal(err)
		}
		said := string(raw)
		for n, id := range ids {
			said = strings.ReplaceAll(said, id, "row"+string(rune('0'+order[n])))
		}
		answers = append(answers, said)
	}
	if answers[0] != answers[1] || answers[0] != answers[2] || !strings.Contains(answers[0], nodeLabel("ntp")) {
		t.Errorf("by order:\n%s\n--\n%s\n--\n%s", answers[0], answers[1], answers[2])
	}
	e.empty()
	if after, _ := e.compare(e.human("h-importer")); after != before {
		t.Errorf("with no row the comparison differs:\n%s\n%s", before, after)
	}
	// Rows for the control planes do not reach the worker: it is answered as before, byte for byte.
	e.stored(attach("controlplane", ntp))
	e.stored(set("controlplane", "", nodeLabel("ntp"), "typed"))
	if after, _ := e.compare(e.human("h-importer")); after != before {
		t.Errorf("rows that do not reach the machine change the comparison:\n%s\n%s", before, after)
	}
}

// §3.7: a stored attach that the write would no longer take stands under blocked, with its name, and
// is not applied.
func TestItemDoesNotFit(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(false, "ntp", "cluster", labels("ntp", "l1"))
	row := e.stored(attach("all", ntp))["id"].(string)
	mustExec(t, e.db, "UPDATE fragment SET head_revision_id = $2 WHERE id = $1", ntp.head,
		e.revision(false, "ntp", "cluster", labels("ntp", "l2")))
	b := e.waiting()
	i := slices.IndexFunc(b.Blocked, func(x comparisonBlocked) bool { return x.Kind == blockedDoesNotFit })
	if i < 0 || b.Blocked[i].Change != row || !strings.HasPrefix(b.Blocked[i].Message, "fragment ntp: ") ||
		len(b.Blocked[i].Settings) != 0 {
		t.Fatalf("%+v", b.Blocked)
	}
	if got := b.line("", nodeLabel("ntp")); strings.Contains(got, "l1") {
		t.Errorf("the refused row is applied: %q", got)
	}
}

// overBound is rows that attach more text than a comparison reads, beside a typed row. The stored
// texts are changed after the writes so that reading one fails the request.
func overBound(t *testing.T) (*itemEnv, []string) {
	t.Helper()
	e := newItemEnv(t)
	ids := []string{e.stored(set("all", "", "/machine/env/BW_Y", "v"))["id"].(string)}
	broken := e.item(false, "broken", "cluster", labels("broken", "b1"))
	big := e.item(false, "big", "cluster", labels("big", "g1"))
	for _, i := range []libItem{broken, big} {
		ids = append(ids, e.stored(attach("all", i))["id"].(string))
	}
	overwrite(t, e.buildEnv, "fragment_revision", broken.revision, "\t: [")
	overwrite(t, e.buildEnv, "fragment_revision", big.revision, "# "+strings.Repeat("x", maxComparedText)+"\n")
	return e, ids
}

// §3.7: the attached texts are counted before one of them is read.
func TestItemBoundBeforeRead(t *testing.T) {
	e, ids := overBound(t)
	raw, b := e.compare(e.human("h-importer"))
	if b.Compared == nil || *b.Compared || b.Reason != unreadLarge || b.Unreadable != unreadableChanges ||
		len(b.Settings) != 0 || len(b.Changes) != len(ids) {
		t.Errorf("%.600s", raw)
	}
	// An attached text that holds no reference is not read for a typed value either.
	e.stored(set("all", "", "/machine/env/BW_Z", "w"))
}

// A caller who does not pass has the same bound: over it, the settings are those of the typed rows.
func TestItemBoundBeforeReadWithheld(t *testing.T) {
	e, ids := overBound(t)
	raw, b := e.compare(e.robot)
	if !b.Withheld || len(b.Changes) != len(ids) || len(b.Settings) != 1 || b.Settings[0].Pointer != "/machine/env/BW_Y" ||
		!slices.Equal(b.Settings[0].Changes, ids[:1]) {
		t.Errorf("%.600s", raw)
	}
}

// The settings of items' rows are collected and asked about in time that grows with their number, not
// with its square, in one row or shared out over many. The limit is far above what that takes, on a
// loaded runner too.
func TestItemManySettings(t *testing.T) {
	const n, limit = 100000, 12 * time.Second
	keys := make([]places.Key, n)
	for i := range keys {
		keys[i] = places.Key{Pointer: fmt.Sprintf("/machine/env/K%06d", i)}
	}
	for _, count := range []int{1, 100} {
		t.Run(fmt.Sprintf("%d rows", count), func(t *testing.T) {
			per := n / count
			rows := make([]waitingRow, count)
			start := time.Now()
			for i := range rows {
				rows[i] = waitingRow{id: fmt.Sprintf("row%d", i), act: "attach", fragment: "item"}
				rows[i].keys = append(append(rows[i].keys, keys[i*per:(i+1)*per]...), keys[i*per:(i+1)*per]...)
				rows[i].index()
			}
			var b comparisonBody
			if err := b.touched(standingMachine{}, rows); err != nil {
				t.Fatal(err)
			}
			for i, k := range keys {
				row := rows[i/per]
				if !row.covers(k) || !row.covers(places.Key{Pointer: k.Pointer + "/sub"}) {
					t.Fatalf("%v is not covered", k)
				}
			}
			if rows[0].covers(places.Key{Pointer: "/machine/env"}) || !rows[0].meets(places.Key{Pointer: "/machine/env"}) {
				t.Error("the block around the settings")
			}
			took := time.Since(start)
			t.Log(took.Round(10 * time.Millisecond))
			if len(b.Settings) != n || took > limit {
				t.Errorf("%d settings in %v, want %d in %v at most", len(b.Settings), took, n, limit)
			}
		})
	}
}

// Two fragments attached at one place that give one setting two values: it is blocked.
func TestItemTwoFragmentsDisagree(t *testing.T) {
	e := newItemEnv(t)
	first := e.stored(attach("all", e.item(true, "first", "cluster", labels("same", "a"))))["id"].(string)
	second := e.stored(attach("all", e.item(true, "second", "cluster", labels("same", "b"))))["id"].(string)
	b := e.waiting()
	if !slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool {
		return (x.Change == first || x.Change == second) &&
			slices.ContainsFunc(x.Settings, func(k configurationKey) bool { return k.Pointer == nodeLabel("same") })
	}) {
		t.Errorf("blocked %+v", b.Blocked)
	}
}

// Where another stored fragment gives the same value, a detach leaves it, and the answer names that
// one.
func TestItemDetachLeavesAnother(t *testing.T) {
	e := newItemEnv(t)
	first := e.item(false, "first", "cluster", labels("same", "a"))
	e.item(false, "second", "cluster", labels("same", "a"))
	e.assign(nil, "cluster/first", "cluster/second")
	e.stored(detaches("all", first))
	b := e.waiting()
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("same") })
	if i < 0 || b.Settings[i].Would == nil || b.Settings[i].Would.From == nil || b.Settings[i].Would.From.Fragment != "second" ||
		outcome(b.Settings[i].Would.configurationValue) != "a" {
		t.Errorf("%+v blocked %+v", b.Settings, b.Blocked)
	}
}

// §3.7: two rows that reach one machine with two versions of a name block both. A role recorded after
// the writes brings them together; a direct update stands in for it here.
func TestItemTwoRowsDirectUpdate(t *testing.T) {
	e := newItemEnv(t)
	own := e.stored(attach("worker", e.item(false, "ntp", "cluster", labels("ntp", "o1"))))["id"]
	shared := e.stored(attach("controlplane", e.item(true, "ntp", "cluster", labels("ntp", "l1"))))["id"]
	mustExec(t, e.db, "UPDATE waiting_change SET place = 'all'")
	var named []any
	for _, x := range e.waiting().Blocked {
		if x.Kind == blockedPlace && x.Message == "fragment ntp: the machine would have two versions of it." {
			named = append(named, x.Change)
		}
	}
	if len(named) != 2 || !slices.Contains(named, own) || !slices.Contains(named, shared) {
		t.Errorf("blocked names %v; want %v and %v", named, own, shared)
	}
}

// §3.7: the warnings read what the comparison shows, also where an attachment is blocked: a card's route
// that stands in the shown result is warned of, and one that does not is not.
func TestItemBlockedWarns(t *testing.T) {
	e := newItemEnv(t)
	other := e.item(true, "net", "cluster", gateway("eth1", ""))
	pinned := e.revision(true, "net", "cluster", gateway("eth0", ""))
	e.stored(attach("worker", other))
	e.adoptedSharedProfile("base", pinned)
	e.assign([]string{"base"})
	b := e.waiting()
	shown := slices.ContainsFunc(b.Settings, func(s comparisonSetting) bool {
		return s.Document == "LinkConfig/eth1" && s.Pointer == "/routes" && s.Would != nil
	})
	// A blocked attach is still in what the comparison shows, so its route is warned of. No case here has a
	// blocked change that the comparison leaves out.
	if len(b.Blocked) == 0 || !shown || len(b.Warnings) != 1 {
		t.Errorf("shown %v, warned %q, blocked %+v", shown, warned(b), b.Blocked)
	}
}

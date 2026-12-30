package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// changeSentinel is a synthetic typed value, searched for where a value may not be.
const changeSentinel = "BWSYNTH-typed-value"

// changeEnv is a plan environment, whose machine holds an import base in use, on an API with a
// provider that only fingerprints and counts what it is asked to store.
type changeEnv struct {
	*planEnv
	f *fakeIngester
	n int
}

// newChangeEnv is changeEnv; its import base is h-importer's, and base, when set, is its document.
func newChangeEnv(t *testing.T, base *seededBase) *changeEnv {
	t.Helper()
	p := newPlanEnv(t, func(d *draftEnv) { d.importedBy, d.base = d.principalOf("h-importer"), base })
	p.base = nil
	// The machine's role is recorded, so it is one of the workers.
	mustExec(t, p.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, p.db, `UPDATE import_base_revision SET machine_role = 'worker' WHERE machine = $1`, p.machine)
	mustExec(t, p.db, `ALTER TABLE import_base_revision ENABLE TRIGGER immutable_rows`)
	c := &changeEnv{planEnv: p, f: &fakeIngester{latest: 1}}
	c.api = c.buildWith(deps{ing: c.f}, options{})
	return c
}

// imported records the claim behind the machine's import base in use: a configuration from source,
// whose review continuer continued.
func (c *changeEnv) imported(source, continuer string) {
	t := c.t
	t.Helper()
	claim, by := id.New(id.Ingestion), c.principalOf(continuer)
	mustExec(t, c.db, `INSERT INTO staging_claim (id, mode, state, owner, owner_gen, owner_epoch, lease_until, expires_at,
			created_at, cluster, machine, kind, review, continued_by, source)
		SELECT $1, 'encrypted', 'released', 'run-1', 1, epoch, now(), now(), now(), $2, $3, 'import', 'continued', $4, $5
		FROM installation_state`, claim, c.cluster, c.machine, by, source)
	mustExec(t, c.db, `INSERT INTO operation (id, kind, state, epoch, draft, draft_revision, ingestion, created_by, created_by_kind,
			created_role, created_at, result)
		SELECT $1, 'ingest', 'succeeded', epoch, $2, 1, $3, $4, 'human', 'author', now(), jsonb_build_object('importBaseRevision', $5::text)
		FROM installation_state`, id.New(id.Operation), c.draft, claim, by, c.applied.ibr)
}

// post writes body to the cluster's changes as token, under a new key unless one is given.
func (c *changeEnv) post(token, body string, key ...string) *httptest.ResponseRecorder {
	if len(key) == 0 { // a caller that runs beside others brings its own
		c.n++
		key = []string{fmt.Sprintf("k-change-%012d", c.n)}
	}
	return c.do(c.api, call{method: "POST", path: prefix + "/clusters/" + c.cluster + "/changes", token: token, key: key[0], body: body})
}

// set is the body that types value at place (a machine's identifier, or a wider place).
func set(place, document, pointer, value string, base ...float64) string {
	return changeAt(place, map[string]any{"act": "set", "document": document, "pointer": pointer, "value": value}, base...)
}

// unvalued is the body of an act that takes no value.
func unvalued(act, place, document, pointer string, base ...float64) string {
	return changeAt(place, map[string]any{"act": act, "document": document, "pointer": pointer}, base...)
}

func changeAt(place string, b map[string]any, base ...float64) string {
	if strings.HasPrefix(place, "mch_") {
		b["machine"] = place
	} else {
		b["place"] = place
	}
	if len(base) > 0 {
		b["baseRevision"] = base[0]
	}
	out, err := json.Marshal(b)
	if err != nil {
		panic(err)
	}
	return string(out)
}

func (c *changeEnv) undo(token, change string, base float64) *httptest.ResponseRecorder {
	c.n++
	return c.do(c.api, call{method: "DELETE", path: fmt.Sprintf("%s/clusters/%s/changes/%s?baseRevision=%.0f", prefix, c.cluster, change, base),
		token: token, key: fmt.Sprintf("k-undo-%012d", c.n)})
}

func (c *changeEnv) list(token, query string) []map[string]any {
	c.t.Helper()
	rec := c.do(c.api, call{method: "GET", path: prefix + "/clusters/" + c.cluster + "/changes" + query, token: token})
	return decode[listPage[map[string]any]](c.t, rec, http.StatusOK).Items
}

func (c *changeEnv) rows() int {
	return count(c.t, c.db, "SELECT count(*) FROM waiting_change WHERE cluster = $1", c.cluster)
}

// §3.7: a typed value is stored at each place, listed oldest first, replaced in place under a new
// revision that is never used again, and taken away by Undo.
func TestChangeStoreListUndo(t *testing.T) {
	c := newChangeEnv(t, nil)
	c.imported("machine", "h-importer")
	author := c.human("h-author")
	made := []map[string]any{}
	for _, place := range []string{"all", "controlplane", "worker", c.machine} {
		made = append(made, decode[map[string]any](t, c.post(author, set(place, "", "/machine/env/BW_X", "one")), http.StatusCreated))
	}
	if made[0]["value"] != "one" || made[0]["place"] != "all" || made[0]["act"] != "set" || made[3]["machine"] != c.machine ||
		made[3]["place"] != "machine" || made[0]["author"] != c.principalOf("h-author") {
		t.Fatalf("rows %v", made)
	}
	if got := c.list(author, ""); len(got) != 4 || got[0]["id"] != made[0]["id"] || got[3]["id"] != made[3]["id"] {
		t.Fatalf("list %v", got)
	}

	first, rev := made[0]["id"].(string), made[0]["revision"].(float64)
	rec := c.post(author, set("all", "", "/machine/env/BW_X", "two", rev))
	replaced := decode[map[string]any](t, rec, http.StatusOK)
	if replaced["id"] != first || replaced["value"] != "two" || replaced["revision"].(float64) <= made[3]["revision"].(float64) {
		t.Fatalf("replaced %v", replaced)
	}
	if got := c.list(author, ""); len(got) != 4 || got[3]["id"] != first {
		t.Fatalf("the replaced row is the newest: %v", got)
	}
	page := decode[listPage[map[string]any]](t, c.do(c.api, call{method: "GET",
		path: prefix + "/clusters/" + c.cluster + "/changes?limit=3", token: author}), http.StatusOK)
	if len(page.Items) != 3 || page.Next == "" || len(c.list(author, "?limit=3&cursor="+page.Next)) != 1 {
		t.Fatalf("paging %v", page)
	}

	wantProblem(t, c.undo(author, first, rev), http.StatusConflict, "conflict")
	rec = c.undo(c.robot, first, replaced["revision"].(float64))
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, c.undo(author, first, replaced["revision"].(float64)), http.StatusNotFound, "not-found")
	again := decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_X", "one")), http.StatusCreated)
	if again["revision"].(float64) <= replaced["revision"].(float64) {
		t.Fatalf("a revision was used twice: %v", again)
	}
}

// §3.7 "Refusals of a write": each answer of this part, the first that applies, and nothing stored.
func TestChangeRefusals(t *testing.T) {
	c := newChangeEnv(t, nil)
	c.imported("document", "h-importer")
	author, importer, viewer := c.human("h-author"), c.human("h-importer"), c.human("h-viewer")
	held := decode[map[string]any](t, c.post(importer, set(c.machine, "", "/machine/env/BW_X", "one")), http.StatusCreated)
	other := c.createCluster(c.api, importer, "k-cluster-other-changes-1")
	elsewhere := decode[machineBody](t, c.do(c.api, machineCall(importer, "k-machine-other-changes-1", other,
		"9c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c")), http.StatusCreated).ID

	env := func(place string, base ...float64) string { return set(place, "", "/machine/env/BW_Y", "v", base...) }
	for _, tc := range []struct {
		name, token, body string
		status            int
		code, rule        string
	}{
		{"a viewer", viewer, env("all"), 403, "forbidden", ""},
		{"a viewer's unknown machine", viewer, env(id.New(id.Machine)), 403, "forbidden", ""},
		{"an unknown machine", author, env(id.New(id.Machine)), 404, "not-found", ""},
		{"another cluster's machine", author, env(elsewhere), 404, "not-found", ""},
		{"a service at a machine", c.robot, env(c.machine), 403, "forbidden", "own-text"},
		{"another author at a machine", author, env(c.machine), 403, "forbidden", "own-text"},
		{"own-text before stale-base", author, set(c.machine, "", "/machine/env/BW_X", "v", 999), 403, "forbidden", "own-text"},
		{"a row not seen", importer, set(c.machine, "", "/machine/env/BW_X", "v"), 409, "conflict", "stale-base"},
		{"a row that moved", importer, set(c.machine, "", "/machine/env/BW_X", "v", 999), 409, "conflict", "stale-base"},
		{"a row that went", importer, env(c.machine, 1), 409, "conflict", "stale-base"},
		{"a block that holds a row", importer, set(c.machine, "", "/machine/env", "v"), 409, "conflict", "overlaps"},
		{"a setting inside a row", importer, set(c.machine, "", "/machine/env/BW_X/a", "v"), 409, "conflict", "overlaps"},
		{"the role", author, set("all", "", "/machine/type", "worker"), 422, "validation-failed", "role-not-here"},
		{"a block that holds the role", author, set("all", "", "/machine", "{}"), 422, "validation-failed", "role-not-here"},
		{"a secret field", author, set("all", "", "/machine/token", "not-a-real-token"), 422, "validation-failed", "secret-not-here"},
		{"a reference", author, set("all", "", "/machine/env/BW_Y", "!bwref registry/pass"), 422, "validation-failed", "secret-not-here"},
		{"reference text in quotes", author, set("all", "", "/machine/env/BW_Y", `"!bwref registry/pass"`), 422, "validation-failed", "secret-not-here"},
		{"a reference in a second document", author, set("all", "", "/machine/env/BW_Y", "a\n---\n!bwref registry/pass"), 422, "validation-failed", "secret-not-here"},
		{"reference text behind an escape", author, set("all", "", "/machine/env/BW_Y", `"\x21bwref registry/pass"`), 422, "validation-failed", "secret-not-here"},
		{"a secret field not one node", author, set("all", "", "/cluster/secretboxEncryptionSecret", "!!binary bm90LWEtcmVhbC10b2tlbg=="), 422, "validation-failed", "secret-not-here"},
		{"reference text as binary", author, set("all", "", "/machine/certSANs", "[!!binary IWJ3cmVmIHg=]"), 422, "validation-failed", "secret-not-here"},
		{"an escape in a second document", author, set("all", "", "/machine/env/BW_Y", "a\n---\n"+`"\x21bwref x"`), 422, "validation-failed", "secret-not-here"},
		{"a place and an empty machine", author, `{"place":"all","machine":"","act":"set","document":"","pointer":"/machine/env/BW_Y","value":"v"}`, 400, "invalid-request", ""},
		{"a path that patches", author, set("all", "", "/machine/env/$patch", "delete"), 422, "validation-failed", "not-a-setting"},
		{"a block", author, set("all", "", "/machine/env", "{a: b}"), 422, "validation-failed", "not-a-setting"},
		{"a merge key", author, set("all", "", "/machine/env", "{<<: {a: b}}"), 422, "validation-failed", "not-a-setting"},
		{"a delete", author, set("all", "", "/machine/env", "{$patch: delete}"), 422, "validation-failed", "not-a-setting"},
		{"no value", author, set("all", "", "/machine/env/BW_Y", "null"), 422, "validation-failed", "not-a-setting"},
		{"two documents", author, set("all", "", "/machine/env/BW_Y", "a\n---\nb"), 422, "validation-failed", "not-a-setting"},
		{"a document with no name", author, set("all", "HostnameConfig/", "/hostname", "x"), 400, "invalid-request", ""},
		{"a document with no kind", author, set("all", "/x", "/hostname", "x"), 400, "invalid-request", ""},
		{"the version", author, set("all", "", "/version", "v1alpha1"), 422, "validation-failed", "not-a-setting"},
		{"a document's kind", author, set("all", "KubeNodeConfig", "/kind", "x"), 422, "validation-failed", "not-a-setting"},
		{"the whole document", author, set("all", "KubeNodeConfig", "", "x"), 422, "validation-failed", "not-a-setting"},
		{"an unknown field", author, set("all", "", "/machine/nosuch", "x"), 422, "validation-failed", "not-decodable"},
		{"a wrong type", author, set("all", "", "/machine/time/disabled", "maybe"), 422, "validation-failed", "not-decodable"},
		{"an unknown document", author, set("all", "NoSuchConfig", "/x", "y"), 422, "validation-failed", "not-decodable"},
		{"not YAML", author, set("all", "", "/machine/env/BW_Y", "[unclosed"), 422, "validation-failed", "not-decodable"},
		{"a card", author, set(c.machine, "LinkConfig/eth0", "/up", "true"), 422, "validation-failed", "not-built"},
		{"a card's driver settings", author, set("all", "EthernetConfig/eth0", "/channels/rx", "1"), 422, "validation-failed", "not-built"},
		{"a name for a card", author, set("all", "LinkAliasConfig/net0", "/selector/match", "x"), 422, "validation-failed", "not-built"},
		{"a card's shared address", author, set("all", "HCloudVIPConfig/10.0.0.1", "/link", "eth0"), 422, "validation-failed", "not-built"},
		{"the old card list", author, set("all", "", "/machine/network/interfaces", "x"), 422, "validation-failed", "not-built"},
		{"attach a profile", author, `{"place":"all","act":"attach","profile":"prf_aaaaaaaaaaaaaaaaaaaaaaaaaa","revision":"prv_aaaaaaaaaaaaaaaaaaaaaaaaaa"}`, 422, "validation-failed", "not-built"},
		{"detach a profile", author, `{"place":"all","act":"detach","profile":"prf_aaaaaaaaaaaaaaaaaaaaaaaaaa"}`, 422, "validation-failed", "not-built"},
	} {
		before := c.rows()
		rec := c.post(tc.token, tc.body)
		p := wantProblem(t, rec, tc.status, tc.code)
		if rule, _ := p["rule"].(string); rule != tc.rule {
			t.Errorf("%s: rule %q; want %q (%s)", tc.name, rule, tc.rule, rec.Body)
		}
		if c.rows() != before {
			t.Errorf("%s: a row was written", tc.name)
		}
	}
	// What the two named answers carry.
	stale := wantProblem(t, c.post(importer, set(c.machine, "", "/machine/env/BW_X", "v")), 409, "conflict")
	if stale["change"] != held["id"] || stale["revision"] != held["revision"] || stale["author"] != held["author"] || stale["at"] != held["at"] {
		t.Errorf("stale-base %v; want the row %v", stale, held)
	}
	if over := wantProblem(t, c.post(importer, set(c.machine, "", "/machine/env", "v")), 409, "conflict"); over["change"] != held["id"] {
		t.Errorf("overlaps %v", over)
	}
	// Controls: a path that only starts alike is another setting, and another place is another row.
	decode[map[string]any](t, c.post(importer, set(c.machine, "", "/machine/env/BW_XY", "v")), http.StatusCreated)
	decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_X", "v")), http.StatusCreated)
	// A step that YAML would read as no string is a name like any other.
	decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/null", "v")), http.StatusCreated)
}

// ownBase is an import base with a setting of each shape: a value, a reference, a list, and a block
// left out as a whole.
func ownBase() *seededBase {
	return &seededBase{document: "version: v1alpha1\nmachine:\n  type: worker\n  env:\n    BW_X: a\n    BW_PASS: !bwref registry/pass\n" +
		"  certSANs:\n    - a.example\n  kubelet:\n    extraArgs:\n      $patch: delete\n",
		embedded: "[]", references: []string{"registry/pass"}}
}

// §3.7: "Use the wider value" and "Leave it out here" are stored with no value, at each place, and
// replace the row that is there.
func TestChangeUnsetAndLeaveOut(t *testing.T) {
	c := newChangeEnv(t, ownBase())
	c.imported("document", "h-importer")
	importer, author := c.human("h-importer"), c.human("h-author")
	made := []map[string]any{}
	for _, tc := range []struct{ token, body string }{
		{importer, unvalued("unset", c.machine, "", "/machine/env/BW_X")},
		{importer, unvalued("unset", c.machine, "", "/machine/certSANs")},
		{importer, unvalued("unset", c.machine, "", "/machine/kubelet/extraArgs")}, // a delete says something
		{importer, unvalued("leave-out", c.machine, "", "/machine/env/BW_NEW")},
		{author, unvalued("leave-out", "all", "", "/machine/env/BW_X")},
		{author, unvalued("leave-out", "all", "", "/machine/certSANs")},
		{author, unvalued("leave-out", "controlplane", "", "/machine/nodeLabels/a")},
		{c.robot, unvalued("leave-out", "worker", "KubeNodeConfig", "")},
		// A caller who does not pass is judged without the machine's own text.
		{author, unvalued("leave-out", "worker", "", "/machine/env/BW_PASS")},
	} {
		row := decode[map[string]any](t, c.post(tc.token, tc.body), http.StatusCreated)
		if _, ok := row["value"]; ok || !strings.Contains(tc.body, `"act":"`+fmt.Sprint(row["act"])+`"`) {
			t.Errorf("%s: %v", tc.body, row)
		}
		made = append(made, row)
	}
	if n := count(t, c.db, "SELECT count(*) FROM waiting_change WHERE text = ''"); n != len(made) {
		t.Errorf("%d rows with no text; want %d", n, len(made))
	}
	for _, r := range c.list(importer, "") {
		if _, ok := r["value"]; ok {
			t.Errorf("listed %v", r)
		}
	}
	// A row of one act is replaced by another at its revision.
	at, rev := made[4]["id"], made[4]["revision"].(float64)
	typed := decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_X", "v", rev)), http.StatusOK)
	left := decode[map[string]any](t, c.post(author, unvalued("leave-out", "all", "", "/machine/env/BW_X", typed["revision"].(float64))), http.StatusOK)
	if typed["id"] != at || left["id"] != at || left["act"] != "leave-out" || left["value"] != nil {
		t.Errorf("replaced %v then %v", typed, left)
	}
}

// §3.7 "Refusals of a write" for the acts that take no value: the first that applies answers, and
// no row changes.
func TestChangeBareRefusals(t *testing.T) {
	c := newChangeEnv(t, ownBase())
	c.imported("document", "h-importer")
	author, importer, viewer := c.human("h-author"), c.human("h-importer"), c.human("h-viewer")
	decode[map[string]any](t, c.post(importer, set(c.machine, "", "/machine/env/BW_HELD", "one")), http.StatusCreated)
	typed := decode[map[string]any](t, c.post(importer, set(c.machine, "", "/machine/env/BW_W", "one")), http.StatusCreated)

	un := func(place, pointer string, base ...float64) string {
		return unvalued("unset", place, "", pointer, base...)
	}
	out := func(place, pointer string, base ...float64) string {
		return unvalued("leave-out", place, "", pointer, base...)
	}
	for _, tc := range []struct {
		name, token, body string
		status            int
		code, rule        string
	}{
		{"a viewer", viewer, out("all", "/machine/env/BW_Y"), 403, "forbidden", ""},
		{"an unknown machine", author, out(id.New(id.Machine), "/machine/env/BW_Y"), 404, "not-found", ""},
		{"a value with unset", author, `{"place":"all","act":"unset","document":"","pointer":"/machine/env/BW_Y","value":"v"}`, 400, "invalid-request", ""},
		{"a value with leave-out", author, `{"place":"all","act":"leave-out","document":"","pointer":"/machine/env/BW_Y","value":"v"}`, 400, "invalid-request", ""},
		{"no pointer", author, `{"place":"all","act":"unset","document":""}`, 400, "invalid-request", ""},
		{"no JSON pointer", author, out("all", "machine"), 400, "invalid-request", ""},
		{"a document with no name", author, unvalued("unset", "all", "HostnameConfig/", "/hostname"), 400, "invalid-request", ""},
		{"a card", author, unvalued("unset", "all", "LinkConfig/eth0", "/up"), 422, "validation-failed", "not-built"},
		{"a whole card", author, unvalued("leave-out", "all", "LinkConfig/eth0", ""), 422, "validation-failed", "not-built"},
		{"the old card list", author, out("all", "/machine/network/interfaces"), 422, "validation-failed", "not-built"},
		{"the block of the old card list", author, out("all", "/machine/network"), 422, "validation-failed", "not-built"},
		{"not-built before own-text", author, un(c.machine, "/machine/network"), 422, "validation-failed", "not-built"},
		{"another author at a machine", author, un(c.machine, "/machine/env/BW_X"), 403, "forbidden", "own-text"},
		{"a service at a machine", c.robot, out(c.machine, "/machine/env/BW_X"), 403, "forbidden", "own-text"},
		{"own-text before stale-base", author, out(c.machine, "/machine/env/BW_HELD", 999), 403, "forbidden", "own-text"},
		{"a row not seen", importer, un(c.machine, "/machine/env/BW_HELD"), 409, "conflict", "stale-base"},
		{"a row that moved", importer, out(c.machine, "/machine/env/BW_HELD", 999), 409, "conflict", "stale-base"},
		{"a block that holds a row", importer, out(c.machine, "/machine/env"), 409, "conflict", "overlaps"},
		{"the role", author, out("all", "/machine/type"), 422, "validation-failed", "role-not-here"},
		{"a block that holds the role", importer, un("all", "/machine"), 422, "validation-failed", "role-not-here"},
		{"the whole machine config", author, out("all", ""), 422, "validation-failed", "role-not-here"},
		{"unset over a reference", importer, un(c.machine, "/machine/env/BW_PASS"), 422, "validation-failed", "secret-not-here"},
		{"leave-out over a reference", importer, out("worker", "/machine/env/BW_PASS"), 422, "validation-failed", "secret-not-here"},
		{"a secret before nothing-here", importer, un("all", "/machine/env/BW_PASS"), 422, "validation-failed", "secret-not-here"},
		{"a secret before not-a-setting", importer, out("all", "/machine/env/BW_PASS/$patch"), 422, "validation-failed", "secret-not-here"},
		{"unset at a wider place", importer, un("all", "/machine/env/BW_X"), 409, "conflict", "nothing-here"},
		{"unset of what is not said", importer, un(c.machine, "/machine/env/BW_NONE"), 409, "conflict", "nothing-here"},
		{"unset inside a list", importer, un(c.machine, "/machine/certSANs/0"), 409, "conflict", "nothing-here"},
		{"unset inside a value", importer, un(c.machine, "/machine/env/BW_X/a"), 409, "conflict", "nothing-here"},
		{"unset of a waiting value", importer, un(c.machine, "/machine/env/BW_W", typed["revision"].(float64)), 409, "conflict", "nothing-here"},
		{"nothing-here before not-a-setting", importer, un("all", "/machine/env/$patch"), 409, "conflict", "nothing-here"},
		{"a path that patches", author, out("all", "/machine/env/$patch"), 422, "validation-failed", "not-a-setting"},
		{"the version", author, out("all", "/version"), 422, "validation-failed", "not-a-setting"},
		{"unset of the version", importer, un(c.machine, "/version"), 422, "validation-failed", "not-a-setting"},
		{"a document's kind", author, unvalued("leave-out", "all", "KubeNodeConfig", "/kind"), 422, "validation-failed", "not-a-setting"},
		{"an unknown field", author, out("all", "/machine/nosuch"), 422, "validation-failed", "not-decodable"},
		{"an unknown document", author, unvalued("leave-out", "all", "NoSuchConfig", ""), 422, "validation-failed", "not-decodable"},
		{"inside a list", author, out("all", "/machine/certSANs/0"), 422, "validation-failed", "not-decodable"},
		{"below a value", author, out("all", "/machine/time/disabled/x"), 422, "validation-failed", "not-decodable"},
	} {
		before := c.list(importer, "")
		rec := c.post(tc.token, tc.body)
		p := wantProblem(t, rec, tc.status, tc.code)
		if rule, _ := p["rule"].(string); rule != tc.rule {
			t.Errorf("%s: rule %q; want %q (%s)", tc.name, rule, tc.rule, rec.Body)
		}
		if after := c.list(importer, ""); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: the list changed: %v", tc.name, after)
		}
	}
	// What "nothing here" says: under a block that this place leaves out, it names the block.
	for pointer, want := range map[string]string{
		"/machine/env/BW_NONE":            "This place says nothing of its own here.",
		"/machine/kubelet/extraArgs/a":    "This place leaves out /machine/kubelet/extraArgs as a whole. Take that out first.",
		"/machine/kubelet/extraArgs/a/b":  "This place leaves out /machine/kubelet/extraArgs as a whole. Take that out first.",
		"/machine/kubelet/extraConfig/ab": "This place says nothing of its own here.",
	} {
		p := wantProblem(t, c.post(importer, un(c.machine, pointer)), 409, "conflict")
		if p["rule"] != "nothing-here" || p["detail"] != want {
			t.Errorf("%s: %v", pointer, p)
		}
	}
	// A full list takes no new row of these acts either.
	mustExec(t, c.db, `INSERT INTO waiting_change (id, cluster, act, place, document, pointer, text, author, at, revision)
		SELECT 'chg_' || substr(translate(md5(n::text), '0189', 'abcd') || 'aaaaaaaaaaaaaaaaaaaaaaaaaa', 1, 26), $1, 'set', 'worker', '',
			'/machine/env/F' || n, 'v', $2, now(), 1000000 + n FROM generate_series(1, 998) n`, c.cluster, c.principalOf("h-author"))
	if p := wantProblem(t, c.post(author, out("all", "/machine/env/BW_Y")), 409, "conflict"); p["rule"] != "list-full" || c.rows() != maxChanges {
		t.Errorf("%v, %d rows", p, c.rows())
	}
}

// §3.7 test 4: two machines that differ only in what a caller may not read give that caller the same
// answer to every write of these acts.
func TestChangeBareSaysNothingHidden(t *testing.T) {
	plain := ownBase()
	plain.document, plain.references = "machine:\n  type: worker\n", nil
	answers := func(who string) (out [2][]string) {
		for i, base := range []*seededBase{ownBase(), plain} {
			c := newChangeEnv(t, base)
			c.imported("document", "h-importer")
			token := c.human(who)
			for _, act := range []string{"unset", "leave-out"} {
				for _, place := range []string{"all", "worker", c.machine} {
					for _, pointer := range []string{"/machine/env/BW_X", "/machine/env/BW_PASS", "/machine/kubelet/extraArgs/a"} {
						rec := c.post(token, unvalued(act, place, "", pointer))
						var body map[string]any
						if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
							t.Fatal(err)
						}
						out[i] = append(out[i], fmt.Sprint(act, " ", pointer, ": ", rec.Code, body["rule"], body["detail"]))
					}
				}
			}
		}
		return out
	}
	if got := answers("h-author"); !slices.Equal(got[0], got[1]) {
		t.Errorf("%q\n%q", got[0], got[1])
	}
	// Control: the caller who passes is told the two apart.
	if got := answers("h-importer"); slices.Equal(got[0], got[1]) {
		t.Errorf("control: %q", got[0])
	}
}

// §3.7: an own text that cannot be read as settings refuses no write; the comparison is to tell why.
func TestChangeUnsetOverUnreadableText(t *testing.T) {
	c := newChangeEnv(t, &seededBase{document: "machine:\n  type: worker\n  env:\n    <<: {BW_X: a}\n", embedded: "[]"})
	c.imported("document", "h-importer")
	decode[map[string]any](t, c.post(c.human("h-importer"), unvalued("unset", c.machine, "", "/machine/env/BW_NONE")), http.StatusCreated)
}

// §3.7: a cluster of a Talos version this build does not render is told so, a value no parser takes
// too, and no stored text is read: the reference at this setting changes no answer.
func TestChangeUnrenderedContract(t *testing.T) {
	c := newChangeEnv(t, &seededBase{document: "machine:\n  type: worker\n  env:\n    BW_PASS: !bwref registry/pass\n",
		embedded: "[]", references: []string{"registry/pass"}})
	c.imported("document", "h-importer")
	mustExec(t, c.db, `UPDATE cluster SET contract = 'v1.99' WHERE id = $1`, c.cluster)
	for value, rule := range map[string]string{"v": "contract", "[unclosed": "contract", "null": "not-a-setting"} {
		p := wantProblem(t, c.post(c.human("h-importer"), set(c.machine, "", "/machine/env/BW_PASS", value)), 422, "validation-failed")
		if p["rule"] != rule || c.rows() != 0 {
			t.Errorf("%q: %v, %d rows", value, p, c.rows())
		}
	}
	for _, tc := range []struct{ act, pointer, rule string }{
		{"unset", "/machine/env/BW_PASS", "contract"},
		{"leave-out", "/machine/env/BW_PASS", "contract"},
		{"unset", "/machine/env/BW_NONE", "contract"},
		{"leave-out", "/machine/env/$patch", "not-a-setting"},
	} {
		p := wantProblem(t, c.post(c.human("h-importer"), unvalued(tc.act, c.machine, "", tc.pointer)), 422, "validation-failed")
		if p["rule"] != tc.rule || c.rows() != 0 {
			t.Errorf("%s %s: %v, %d rows", tc.act, tc.pointer, p, c.rows())
		}
	}
}

// §3.7: a write that waited for a publication judges what that one left.
func TestChangeAfterPublication(t *testing.T) {
	c := newChangeEnv(t, nil)
	author := c.human("h-author")
	tx, err := c.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // a rolled-back transaction after Commit is the no-op
	mustExec(t, tx, `SELECT FROM machine_state WHERE machine = $1 FOR UPDATE`, c.machine)
	written := make(chan *httptest.ResponseRecorder, 1)
	go func() { written <- c.post(author, set("all", "", "/machine/env/BW_OWN", "v")) }()
	waitForLockWaits(t, c.db, 1)
	c.attach("own-entry", "machine:\n  env:\n    BW_OWN: !bwref registry/own\n", "registry/own")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if p := wantProblem(t, <-written, 422, "validation-failed"); p["rule"] != "secret-not-here" {
		t.Errorf("%v", p)
	}
}

// §3.7 "Secrets": a hide of the machine's own text, asked for while a write runs, waits for the
// write: the check of the caller and the scan of the references see that text the same way.
func TestChangeHideInBetween(t *testing.T) {
	c := newChangeEnv(t, &seededBase{document: "machine:\n  type: worker\n  env:\n    BW_PASS: !bwref registry/pass\n",
		embedded: "[]", references: []string{"registry/pass"}})
	c.imported("machine", "h-importer") // read by any author, until a hide
	author, warden := c.human("h-author"), c.human("h-approver")
	body := set(c.machine, "", "/machine/env/BW_PASS", "v")
	tx, err := c.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // a rolled-back transaction after Commit is the no-op
	mustExec(t, tx, `LOCK TABLE waiting_change IN ACCESS EXCLUSIVE MODE`)
	written, hidden := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() { written <- c.post(author, body) }()
	// The write has checked the caller and waits to read the list.
	waitForLockWaits(t, c.db, 1)
	// A publication of the cluster locks every machine state so, and waits too: the write reads the
	// sources and the import bases of one state.
	if _, err := c.db.Exec(`SELECT FROM machine_state WHERE machine = $1 FOR UPDATE NOWAIT`, c.machine); err == nil {
		t.Error("the write holds no machine state")
	}
	go func() { hidden <- c.do(c.api, hideCall(warden, "k-hide-race-change-00001", c.applied.ibr, "racing")) }()
	waitForLockWaits(t, c.db, 2)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if p := wantProblem(t, <-written, 422, "validation-failed"); p["rule"] != "secret-not-here" || c.rows() != 0 {
		t.Errorf("the write: %v, %d rows", p, c.rows())
	}
	if rec := <-hidden; rec.Code != http.StatusCreated {
		t.Errorf("the hide: %d %s", rec.Code, rec.Body)
	}
	if p := wantProblem(t, c.post(author, body), 403, "forbidden"); p["rule"] != "own-text" {
		t.Errorf("after the hide: %v", p)
	}
}

// §3.7 "What is stored": the table takes no row that names no target, two targets, or a text where
// its act has none.
func TestChangeRowShape(t *testing.T) {
	c := newChangeEnv(t, nil)
	for name, row := range map[string]string{
		"no target":                  `'set', NULL, NULL, NULL, NULL, NULL, ''`,
		"a document without a path":  `'set', '', NULL, NULL, NULL, NULL, 'v'`,
		"a setting and a card":       `'set', '', '/a', 'eth0', NULL, NULL, 'v'`,
		"a setting and a fragment":   `'set', '', '/a', NULL, 'f', NULL, 'v'`,
		"an attach of nothing":       `'attach', NULL, NULL, NULL, NULL, 'frv', ''`,
		"an attach with no revision": `'attach', NULL, NULL, NULL, 'f', NULL, ''`,
		"a revision without attach":  `'detach', NULL, NULL, NULL, 'f', 'frv', ''`,
		"a text where there is none": `'unset', '', '/a', NULL, NULL, NULL, 'v'`,
	} {
		_, err := c.db.Exec(`INSERT INTO waiting_change (id, cluster, place, act, document, pointer, card, fragment, item_revision, text, author, at, revision)
			VALUES ($1, $2, 'all', `+row+`, $3, now(), 1)`, id.New(id.Change), c.cluster, c.principalOf("h-author"))
		if err == nil || !strings.Contains(err.Error(), "check constraint") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// §3.7 "Refusals of a write" 404: no such cluster.
func TestChangeUnknownCluster(t *testing.T) {
	c := newChangeEnv(t, nil)
	c.cluster = id.New(id.Cluster)
	wantProblem(t, c.post(c.human("h-author"), set("all", "", "/machine/env/BW_Y", "v")), 404, "not-found")
	rec := c.do(c.api, call{method: "GET", path: prefix + "/clusters/" + c.cluster + "/changes", token: c.human("h-viewer")})
	wantProblem(t, rec, 404, "not-found")
}

// §3.7: the limits and a full list, which a replacement still passes.
func TestChangeLimits(t *testing.T) {
	c := newChangeEnv(t, nil)
	author := c.human("h-author")
	long := strings.Repeat("a", 1100)
	wantProblem(t, c.post(author, set("all", "", "/machine/env/"+long, "v")), 422, "validation-failed")
	wantProblem(t, c.post(author, set("all", long, "/x", "v")), 422, "validation-failed")
	wantProblem(t, c.post(author, set("all", "", "/machine/env/BW_Y", strings.Repeat("a", 64<<10+1))), 422, "validation-failed")

	// A pointer has at most 64 steps, whatever the act.
	deep := func(steps int) string { return "/machine/kubelet/extraConfig" + strings.Repeat("/bwdeep", steps-3) }
	for name, body := range map[string]string{
		"set":       set("all", "", deep(65), "v"),
		"unset":     unvalued("unset", "all", "", deep(65)),
		"leave-out": unvalued("leave-out", "all", "", deep(65)),
	} {
		p := wantProblem(t, c.post(author, body), 422, "validation-failed")
		if detail, _ := p["detail"].(string); p["rule"] != "too-long" || !strings.Contains(detail, "64 steps") || strings.Contains(detail, "bwdeep") {
			t.Errorf("%s: %v", name, p)
		}
	}
	decode[map[string]any](t, c.post(author, set("worker", "", deep(64), "v")), http.StatusCreated)

	// A value nests at most 64 deep: a deeper one is no setting, and no answer or log holds it.
	nested := func(levels int, v string) string {
		return strings.Repeat("[", levels) + v + strings.Repeat("]", levels)
	}
	rec := c.post(author, set("all", "", "/machine/certSANs", nested(65, changeSentinel)))
	if p := wantProblem(t, rec, 422, "validation-failed"); p["rule"] != "not-a-setting" || p["path"] != "/machine/certSANs" ||
		strings.Contains(rec.Body.String(), changeSentinel) || c.logged(changeSentinel) {
		t.Errorf("65 deep: %v", p)
	}
	if p := wantProblem(t, c.post(author, set("all", "", "/machine/certSANs", nested(64, "a"))), 422, "validation-failed"); p["rule"] != "not-decodable" {
		t.Errorf("64 deep: %v", p)
	}
	// A list of nearly 64 KiB at the greatest depth is more than a text may hold before its entries
	// (compilation §2.3): it is stored nowhere, and no answer or log holds it.
	many := set("worker", "", deep(64)+"x", nested(64, changeSentinel+strings.Repeat(", a", (64<<10-200)/3)))
	rows := count(t, c.db, "SELECT count(*) FROM waiting_change")
	acts := count(t, c.db, "SELECT count(*) FROM act")
	rec = c.post(author, many)
	if p := wantProblem(t, rec, 422, "validation-failed"); p["rule"] != "text-too-large" || p["path"] != deep(64)+"x" ||
		p["detail"] != "This value is too large to be kept at this place." ||
		strings.Contains(rec.Body.String(), changeSentinel) || c.logged(changeSentinel) {
		t.Errorf("many items: %v", p)
	}
	if count(t, c.db, "SELECT count(*) FROM waiting_change") != rows || count(t, c.db, "SELECT count(*) FROM act") != acts {
		t.Error("the refused value left a row or an act")
	}
	// Both bounds at once, with a value of nearly 64 KiB: the largest request that is taken.
	largest := set("worker", "", deep(64)+"x", nested(64, "a"+strings.Repeat("a", 64<<10-129)))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	taken := c.post(author, largest)
	runtime.ReadMemStats(&after)
	stored := decode[map[string]any](t, taken, http.StatusCreated)["value"].(string)
	t.Logf("largest change: %d MB allocated, %s, %d bytes stored", (after.TotalAlloc-before.TotalAlloc)>>20, time.Since(start).Round(time.Millisecond), len(stored))
	mustExec(t, c.db, `DELETE FROM waiting_change`)

	held := decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_X", "one")), http.StatusCreated)
	mustExec(t, c.db, `INSERT INTO waiting_change (id, cluster, act, place, document, pointer, text, author, at, revision)
		SELECT 'chg_' || substr(translate(md5(n::text), '0189', 'abcd') || 'aaaaaaaaaaaaaaaaaaaaaaaaaa', 1, 26), $1, 'set', 'worker', '',
			'/machine/env/F' || n, 'v', $2, now(), 1000000 + n FROM generate_series(1, 999) n`, c.cluster, held["author"])
	p := wantProblem(t, c.post(author, set("all", "", "/machine/env/BW_Z", "v")), 409, "conflict")
	if p["rule"] != "list-full" {
		t.Errorf("%v", p)
	}
	decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_X", "two", held["revision"].(float64))), http.StatusOK)
}

// §3.7 "Secrets": a value that extraction would take, or one at a setting where a text that counts
// holds a reference, is stored nowhere. The control value is where it may be.
func TestChangeTakesNoSecret(t *testing.T) {
	c := newChangeEnv(t, &seededBase{document: "machine:\n  type: worker\n  env:\n    BW_PASS: !bwref registry/pass\n",
		embedded: "[]", references: []string{"registry/pass"}})
	c.imported("document", "h-importer")
	author, importer := c.human("h-author"), c.human("h-importer")
	c.attach("own-entry", "machine:\n  env:\n    BW_OWN: !bwref registry/own\n", "registry/own")

	acts, records := count(t, c.db, "SELECT count(*) FROM act"), count(t, c.db, "SELECT count(*) FROM idempotency_record")
	for name, tc := range map[string]struct{ token, body string }{
		"a secret field":                   {importer, set(c.machine, "", "/machine/registries/config/reg.example.test/auth/password", changeSentinel)},
		"the machine's own reference":      {importer, set(c.machine, "", "/machine/env/BW_PASS", changeSentinel)},
		"that reference at a wider place":  {importer, set("worker", "", "/machine/env/BW_PASS", changeSentinel)},
		"an attached fragment's reference": {author, set("all", "", "/machine/env/BW_OWN", changeSentinel)},
		"under a reference":                {author, set("all", "", "/machine/env/BW_OWN/x", changeSentinel)},
		"a leave-out over a reference":     {author, unvalued("leave-out", "all", "", "/machine/env/BW_OWN")},
		"an unset over a reference":        {importer, unvalued("unset", c.machine, "", "/machine/env/BW_PASS")},
	} {
		rec := c.post(tc.token, tc.body)
		if p := wantProblem(t, rec, 422, "validation-failed"); p["rule"] != "secret-not-here" {
			t.Errorf("%s: %v", name, p)
		}
		if strings.Contains(rec.Body.String(), changeSentinel) {
			t.Errorf("%s: the answer holds the value", name)
		}
	}
	if calls, created := c.f.paths(); calls != 0 || len(created) != 0 {
		t.Errorf("%d generations were written", calls)
	}
	if c.rows() != 0 || count(t, c.db, "SELECT count(*) FROM act") != acts ||
		count(t, c.db, "SELECT count(*) FROM idempotency_record") != records || c.logged(changeSentinel) {
		t.Errorf("a refused value left a row, an act, a record or a log line")
	}
	// A caller who does not pass is judged without the machine's own text, so its reference does not count.
	decode[map[string]any](t, c.post(author, set("worker", "", "/machine/env/BW_PASS", "plain")), http.StatusCreated)

	// Control: the value is stored and listed where it may be, and the act never holds it.
	decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_OK", changeSentinel)), http.StatusCreated)
	if n := count(t, c.db, "SELECT count(*) FROM waiting_change WHERE text LIKE '%' || $1 || '%'", changeSentinel); n != 1 {
		t.Errorf("control: %d rows hold the value", n)
	}
	if n := count(t, c.db, "SELECT count(*) FROM idempotency_record WHERE convert_from(body, 'UTF8') LIKE '%' || $1 || '%'", changeSentinel); n != 1 {
		t.Errorf("control: %d records hold the answer", n)
	}
	rec := c.do(c.api, call{method: "GET", path: prefix + "/acts?limit=500", token: c.human("h-viewer")})
	if rec.Code != 200 || strings.Contains(rec.Body.String(), changeSentinel) || !strings.Contains(rec.Body.String(), "/machine/env/BW_OK") {
		t.Errorf("acts: %d %s", rec.Code, rec.Body)
	}
	if c.logged(changeSentinel) {
		t.Error("a log line holds the value")
	}
}

// attach gives the machine a fragment of its cluster, of document with one reference, under a new
// assignment revision.
func (c *changeEnv) attach(name, document, reference string) {
	t := c.t
	t.Helper()
	frv, asr := id.New(id.FragmentRevision), id.New(id.AssignmentRevision)
	for _, stmts := range [][]struct {
		q    string
		args []any
	}{{
		{`INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
			VALUES ($1, $2, $3, 'site', $4, $5, '[]', now())`, []any{frv, c.cluster, name, document, c.seed}},
		{`INSERT INTO fragment_reference (revision, name, kind, version, generation) VALUES ($1, $2, 'string', 1, $3)`,
			[]any{frv, reference, "gen/" + c.cluster + "/" + id.New(id.Ingestion) + "/v"}},
	}, {
		{`INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`,
			[]any{asr, c.cluster, c.machine, c.seed}},
		{`INSERT INTO assignment_revision_fragment (revision, layer, position, fragment) VALUES ($1, 'site', 0, $2)`, []any{asr, name}},
	}} {
		tx, err := c.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range stmts {
			mustExec(t, tx, s.q, s.args...)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	c.fragmentHead(name, "site", frv, 1)
	mustExec(t, c.db, `UPDATE assignment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE machine = $1`, c.machine, asr)
}

// §9.4: the reason of a value that Talos cannot read never holds the typed text, also where the
// text imitates the reader's own message.
func TestChangeNotDecodableHidesValue(t *testing.T) {
	c := newChangeEnv(t, nil)
	author := c.human("h-author")
	for _, value := range []string{changeSentinel, `"` + changeSentinel + ` into ` + changeSentinel + `"`,
		`"cannot unmarshal !!str x into ` + changeSentinel + `"`} {
		rec := c.post(author, set("all", "", "/machine/time/disabled", value))
		if p := wantProblem(t, rec, 422, "validation-failed"); p["rule"] != "not-decodable" || strings.Contains(rec.Body.String(), changeSentinel) {
			t.Errorf("%s: %v", value, p)
		}
	}
	if c.logged(changeSentinel) {
		t.Error("a log line holds the value")
	}
}

// §3.7 "Who gets what", the list: a caller who passes reads a machine's value, and every other
// caller reads the row without it. At a wider place a person with author reads it.
func TestChangeListValues(t *testing.T) {
	c := newChangeEnv(t, nil)
	c.imported("document", "h-importer")
	importer := c.human("h-importer")
	decode[map[string]any](t, c.post(importer, set("all", "", "/machine/env/BW_X", "wide")), http.StatusCreated)
	decode[map[string]any](t, c.post(importer, set(c.machine, "", "/machine/env/BW_X", "own")), http.StatusCreated)
	for name, tc := range map[string]struct {
		token string
		want  []any
	}{
		"the importer":   {importer, []any{"wide", "own"}},
		"another author": {c.human("h-author"), []any{"wide", nil}},
		"a warden":       {c.human("h-approver"), []any{"wide", nil}},
		"a viewer":       {c.human("h-viewer"), []any{nil, nil}},
		"a service":      {c.robot, []any{nil, nil}},
	} {
		rows := c.list(tc.token, "")
		got := []any{}
		for _, r := range rows {
			got = append(got, r["value"])
			if r["pointer"] != "/machine/env/BW_X" || r["author"] == nil || r["at"] == nil {
				t.Errorf("%s: row %v", name, r)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: values %v; want %v", name, got, tc.want)
		}
	}
	// A service writes at a wider place and reads no value back.
	wrote := decode[map[string]any](t, c.post(c.robot, set("worker", "", "/machine/env/BW_X", "robot")), http.StatusCreated)
	if _, ok := wrote["value"]; ok {
		t.Errorf("a service read a value: %v", wrote)
	}
}

// §3.7: a repeat answers the stored row; after a warden hid the copy, or the role was lost, it does
// not give the value.
func TestChangeRepeat(t *testing.T) {
	c := newChangeEnv(t, nil)
	c.imported("machine", "h-importer")
	// The importer is a warden and reads a hidden copy, the author does not: the one is the control.
	author, importer := c.human("h-author"), c.human("h-importer")
	body, k := set(c.machine, "", "/machine/env/BW_X", changeSentinel), "k-change-repeat-000001"
	held, kh := set(c.machine, "", "/machine/env/BW_Z", "v"), "k-change-repeat-000003"
	first := c.post(author, body, k)
	again := c.post(author, body, k)
	if first.Code != 201 || again.Code != 201 || again.Header().Get("Idempotent-Replayed") != "true" || again.Body.String() != first.Body.String() {
		t.Fatalf("repeat: %d %s", again.Code, again.Body)
	}
	decode[map[string]any](t, c.post(importer, held, kh), http.StatusCreated)
	c.hide(c.applied.ibr)
	rec := c.post(author, body, k)
	if p := wantProblem(t, rec, 403, "forbidden"); p["rule"] != "own-text" || strings.Contains(rec.Body.String(), changeSentinel) {
		t.Fatalf("after the hide: %v", p)
	}
	if rec := c.post(importer, held, kh); rec.Code != 201 || rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("the warden's repeat: %d %s", rec.Code, rec.Body)
	}

	c.endGrantAfter(t, "h-viewer", auth.Author, func(viewer string) {
		body, k := set("all", "", "/machine/env/BW_Y", changeSentinel), "k-change-repeat-000002"
		decode[map[string]any](t, c.post(viewer, body, k), http.StatusCreated)
	}, func(viewer string) {
		rec := c.post(viewer, set("all", "", "/machine/env/BW_Y", changeSentinel), "k-change-repeat-000002")
		if wantProblem(t, rec, 403, "forbidden"); strings.Contains(rec.Body.String(), changeSentinel) {
			t.Errorf("after the role: %s", rec.Body)
		}
	})
}

// endGrantAfter grants sub role on the cluster, runs while, ends the grant and runs after.
func (c *changeEnv) endGrantAfter(t *testing.T, sub string, role auth.Role, while, after func(token string)) {
	t.Helper()
	g := c.grant(sub, role, c.cluster)
	while(c.human(sub))
	c.endGrant(g)
	after(c.human(sub))
}

// §3.7: of two writes at once with the same baseRevision one is refused.
func TestChangeAtOnce(t *testing.T) {
	c := newChangeEnv(t, nil)
	author := c.human("h-author")
	for i := range 8 {
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for j := range codes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				k := fmt.Sprintf("k-change-at-once-%02d-%02d", i, j)
				codes[j] = c.do(c.api, call{method: "POST", path: prefix + "/clusters/" + c.cluster + "/changes", token: author, key: k,
					body: set("all", "", fmt.Sprintf("/machine/env/BW_%d", i), fmt.Sprint(j))}).Code
			}()
		}
		wg.Wait()
		slices.Sort(codes)
		if !slices.Equal(codes, []int{201, 409}) {
			t.Fatalf("round %d: %v", i, codes)
		}
	}
}

// §3.7: a second replacement of a row, sent while the first is in flight, sees what the first left.
func TestChangeReplacedInFlight(t *testing.T) {
	c := newChangeEnv(t, nil)
	author := c.human("h-author")
	row := decode[changeBody](t, c.post(author, set("all", "", "/machine/env/BW_X", "v")), http.StatusCreated)
	rev := float64(row.Revision)
	tx, err := c.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // a rolled-back transaction after Commit is the no-op
	mustExec(t, tx, `LOCK TABLE waiting_change IN ACCESS EXCLUSIVE MODE`)
	first, second := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() {
		first <- c.post(author, unvalued("leave-out", "all", "", "/machine/env/BW_X", rev), "k-change-in-flight-001")
	}()
	waitForLockWaits(t, c.db, 1)
	go func() {
		second <- c.post(author, set("all", "", "/machine/env/BW_X", "w", rev), "k-change-in-flight-002")
	}()
	waitForLockWaits(t, c.db, 2)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := decode[changeBody](t, <-first, http.StatusOK); got.Act != "leave-out" {
		t.Errorf("the first: %+v", got)
	}
	if p := wantProblem(t, <-second, 409, "conflict"); p["rule"] != "stale-base" {
		t.Errorf("the second: %v", p)
	}
}

// §11 rule 8: this server replaces a row of an act that a newer one wrote.
func TestChangeReplacesAnotherAct(t *testing.T) {
	c := newChangeEnv(t, nil)
	author := c.human("h-author")
	row := decode[changeBody](t, c.post(author, set("all", "", "/machine/env/BW_X", "v")), http.StatusCreated)
	mustExec(t, c.db, `UPDATE waiting_change SET act = 'unset', text = '' WHERE id = $1`, row.ID)
	replaced := set("all", "", "/machine/env/BW_X", "w", float64(row.Revision))
	if got := decode[changeBody](t, c.post(author, replaced), http.StatusOK); got.Act != "set" {
		t.Errorf("%+v", got)
	}
	var act string
	if err := c.db.QueryRow(`SELECT act FROM waiting_change WHERE id = $1`, row.ID).Scan(&act); err != nil || act != "set" {
		t.Errorf("%q %v", act, err)
	}
}

// §3.7: the list judges who reads a value of the state it reads the rows of.
func TestChangeListOfOneState(t *testing.T) {
	c := newChangeEnv(t, nil)
	c.imported("machine", "h-importer") // read by any author, until a hide
	author := c.human("h-author")
	row := decode[changeBody](t, c.post(author, set("all", "", "/machine/env/BW_X", "v")), http.StatusCreated)
	decode[changeBody](t, c.post(author, set(c.machine, "", "/machine/env/BW_X", "own")), http.StatusCreated)
	later := false
	c.api.o.inSnapshot = func(int) error {
		if later {
			return nil
		}
		later = true
		c.hide(c.applied.ibr)
		_, err := c.db.Exec(`UPDATE waiting_change SET text = 'later' WHERE id = $1`, row.ID)
		return err
	}
	list := func() (got []string) {
		rec := c.do(c.api, call{method: "GET", path: prefix + "/clusters/" + c.cluster + "/changes", token: author})
		for _, r := range decode[listPage[changeBody]](t, rec, 200).Items {
			value := "withheld"
			if r.Value != nil {
				value = *r.Value
			}
			got = append(got, value)
		}
		return got
	}
	if got := list(); !later || !slices.Equal(got, []string{"v", "own"}) {
		t.Errorf("read one state: %v %v", later, got)
	}
	// Control: the next read sees both changes.
	if got := list(); !slices.Equal(got, []string{"later", "withheld"}) {
		t.Errorf("after: %v", got)
	}
}

// §10.5: a write and an Undo record one act each, holding the place, the act and the target.
func TestChangeActs(t *testing.T) {
	c := newChangeEnv(t, nil)
	author := c.human("h-author")
	row := decode[map[string]any](t, c.post(author, set("controlplane", "", "/machine/env/BW_X", "v")), http.StatusCreated)
	if rec := c.undo(author, row["id"].(string), row["revision"].(float64)); rec.Code != 204 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	rec := c.do(c.api, call{method: "GET", path: prefix + "/acts?limit=500", token: c.human("h-viewer")})
	acts := decode[listPage[map[string]any]](t, rec, 200).Items
	last := acts[len(acts)-2:]
	for i, action := range []string{"change.set", "change.undo"} {
		got, err := json.Marshal(last[i]["change"])
		if err != nil {
			t.Fatal(err)
		}
		subjects, _ := last[i]["subjects"].([]any)
		if last[i]["action"] != action || !slices.Contains(subjects, any(c.cluster)) || !slices.Contains(subjects, row["id"]) ||
			string(got) != `{"act":"set","document":"","place":"controlplane","pointer":"/machine/env/BW_X"}` {
			t.Errorf("act %d: %+v %s", i, last[i], got)
		}
	}
	// §10.6: a role on another cluster only reads no act of this one.
	other := c.createCluster(c.api, c.human("h-importer"), "k-cluster-other-changes-2")
	c.grant("h-viewer", auth.Viewer, other)
	token, err := c.iss.MintWithoutGroup("h-viewer", "bw-viewers", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, c.do(c.api, call{method: "GET", path: prefix + "/acts", token: token}), 403, "forbidden")
}

// §12.2: recovery mode accepts a change as it accepts a draft.
func TestChangeInRecoveryMode(t *testing.T) {
	c := newChangeEnv(t, nil)
	mustExec(t, c.db, `UPDATE installation_state SET recovery_mode = true`)
	author := c.human("h-author")
	row := decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_X", "v")), http.StatusCreated)
	if rec := c.undo(author, row["id"].(string), row["revision"].(float64)); rec.Code != 204 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

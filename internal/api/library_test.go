package api

// Saving in the library (persistence-api.md §3.1.3): a library fragment's head moved with no draft
// and no cluster.

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/compile"
)

func libraryPath(name string) string { return prefix + "/library/fragments/" + name }

// saveBody is a library save's body; an empty contract or base is left out.
func saveBody(t *testing.T, doc, contract, base string) string {
	t.Helper()
	m := map[string]any{"document": doc}
	if contract != "" {
		m["contract"] = contract
	}
	if base != "" {
		m["baseRevision"] = base
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (ie *ingestEnv) save(token, name, body, k string) *httptest.ResponseRecorder {
	rec := ie.do(ie.api, call{method: "PUT", path: libraryPath(name), token: token, key: k, body: body})
	ie.bodies = append(ie.bodies, rec.Body.String())
	return rec
}

func (ie *ingestEnv) takeOut(token, name, base, k string) *httptest.ResponseRecorder {
	p := libraryPath(name)
	if base != "" {
		p += "?baseRevision=" + base
	}
	return ie.do(ie.api, call{method: "DELETE", path: p, token: token, key: k})
}

// saved checks a save's answer: the head as its GET gives it, with its ETag.
func (ie *ingestEnv) saved(t *testing.T, rec *httptest.ResponseRecorder, status int) fragmentBody {
	t.Helper()
	b := decode[fragmentBody](t, rec, status)
	get := ie.do(ie.api, call{method: "GET", path: prefix + "/fragments/" + b.ID, token: ie.human("h-author")})
	if get.Code != http.StatusOK || get.Body.String() != rec.Body.String() || get.Header().Get("ETag") != rec.Header().Get("ETag") ||
		rec.Header().Get("ETag") == "" || b.Scope != scopeLibrary || b.Cluster != nil || b.Revision == nil || b.RevisionNumber == nil {
		t.Fatalf("save answered %s (ETag %q); the head reads %d %s (ETag %q)", rec.Body, rec.Header().Get("ETag"),
			get.Code, get.Body, get.Header().Get("ETag"))
	}
	return b
}

// rowsOf is every row of each table, as text.
func (ie *ingestEnv) rowsOf(t *testing.T, tables ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range tables {
		var s string
		if err := ie.db.QueryRow(`SELECT coalesce(string_agg(t::text, E'\n' ORDER BY t::text), '') FROM ` + table + ` t`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		out[table] = s
	}
	return out
}

// libraryRows counts what a save writes, and the claims it must not.
func (ie *ingestEnv) libraryRows(t *testing.T) [5]int {
	t.Helper()
	var n [5]int
	for i, q := range []string{`SELECT count(*) FROM fragment_revision`, `SELECT count(*) FROM fragment`,
		`SELECT count(*) FROM act WHERE action LIKE 'library.%'`,
		`SELECT count(*) FROM idempotency_record WHERE key LIKE 'k-library-%'`, `SELECT count(*) FROM staging_claim`} {
		n[i] = count(t, ie.db, q)
	}
	return n
}

// adopted records the draft's cluster's adoption of a library fragment at frv.
func (ie *ingestEnv) adopted(t *testing.T, name, frg, frv string) {
	t.Helper()
	mustExec(t, ie.db, `INSERT INTO library_adoption (cluster, kind, name, fragment, fragment_revision, adoption_revision, etag_token)
		VALUES ($1, 'fragment', $2, $3, $4, 3, 'm3oxmlfh6phr7aigshdydcb4ji')`, ie.cluster, name, frg, frv)
}

const libraryDoc = "machine:\n  nodeLabels:\n    tier: edge\n"

// Test 1: a save moves the head and writes its revision, act and record; no draft, adoption, release
// or machine row changes, and the provider is not written to.
func TestLibrarySave(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	old, frg := seedShared(t, ie, "ntp", "v1.14", true, false)
	ie.adopted(t, "ntp", frg, old)
	others := []string{"cluster", "machine", "draft", "draft_entry", "draft_source_entry", "library_adoption", "release",
		"release_machine", "release_source", "staging_claim", "operation"}
	before, written := ie.rowsOf(t, others...), ie.rowsOf(t, "fragment", "fragment_revision")

	body := saveBody(t, libraryDoc, "v1.14", "")
	rec := ie.save(author, "labels", body, "k-library-new-0123456789")
	first := ie.saved(t, rec, http.StatusCreated)
	if first.Name != "labels" || first.Layer != "global" || *first.RevisionNumber != 1 || first.HeadRevision != 1 ||
		first.Contract == nil || *first.Contract != "v1.14" {
		t.Fatalf("a new name %+v", first)
	}
	var doc, embedded, by string
	if err := ie.db.QueryRow(`SELECT r.document, r.embedded::text, a.principal FROM fragment_revision r
		JOIN act a ON r.id = ANY (a.subjects) WHERE r.id = $1 AND r.cluster IS NULL AND a.action = 'library.fragment.save'
		AND a.role = 'author' AND $2 = ANY (a.subjects)`, *first.Revision, first.ID).Scan(&doc, &embedded, &by); err != nil {
		t.Fatal(err)
	}
	if doc != libraryDoc || embedded != "[]" || by == "" {
		t.Fatalf("revision document %q embedded %s by %q", doc, embedded, by)
	}

	// An existing head keeps its layer and contract.
	kept := ie.saved(t, ie.save(author, "ntp", saveBody(t, libraryDoc, "", old), "k-library-again-012345"), http.StatusOK)
	if kept.ID != frg || kept.Layer != "cluster" || *kept.RevisionNumber != 2 || kept.HeadRevision != 2 || *kept.Contract != "v1.14" ||
		*kept.Revision == old {
		t.Fatalf("an existing name %+v", kept)
	}

	// The next save names the revision the last one wrote, and the ETag moves.
	next := ie.save(author, "labels", saveBody(t, libraryDoc, "v1.14", *first.Revision), "k-library-next-0123456")
	if b := ie.saved(t, next, http.StatusOK); b.HeadRevision != 2 || next.Header().Get("ETag") == rec.Header().Get("ETag") {
		t.Fatalf("the next save %+v, ETag %q", b, next.Header().Get("ETag"))
	}

	// A repeat answers the record and writes nothing.
	rows := ie.libraryRows(t)
	again := ie.save(author, "labels", body, "k-library-new-0123456789")
	if again.Code != http.StatusCreated || again.Body.String() != rec.Body.String() || again.Header().Get("Idempotent-Replayed") != "true" ||
		ie.libraryRows(t) != rows {
		t.Fatalf("replay %d %v %s", again.Code, again.Header(), again.Body)
	}

	for table, rows := range ie.rowsOf(t, others...) {
		if rows != before[table] {
			t.Errorf("a save changed %s", table)
		}
	}
	for table, rows := range ie.rowsOf(t, "fragment", "fragment_revision") {
		if rows == written[table] {
			t.Errorf("control: %s did not change", table)
		}
	}
	if calls, _ := ie.f.paths(); calls != 0 || ie.f.encrypts != 0 {
		t.Errorf("the provider was written to: %d creates, %d encryptions", calls, ie.f.encrypts)
	}
}

// A name whose only revision a draft holds, unpublished, has its contract already: the first save
// keeps it and takes the next number.
func TestLibrarySaveContract(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	seedShared(t, ie, "drafted", "v1.14", false, false)
	for i, c := range []struct{ name, contract, rule string }{
		{"fresh", "", "library-contract"},
		{"fresh", "v1.13", "library-contract"},
		{"drafted", "v1.13", "library-contract-fixed"},
	} {
		p := wantProblem(t, ie.save(author, c.name, saveBody(t, libraryDoc, c.contract, ""), "k-library-contract-"+string(rune('a'+i))),
			http.StatusUnprocessableEntity, "validation-failed")
		if p["rule"] != c.rule || p["path"] != "contract" {
			t.Errorf("%s %q: %v", c.name, c.contract, p)
		}
	}
	b := ie.saved(t, ie.save(author, "drafted", saveBody(t, libraryDoc, "", ""), "k-library-drafted-0123"), http.StatusCreated)
	if *b.Contract != "v1.14" || *b.RevisionNumber != 2 {
		t.Fatalf("a drafted name %+v", b)
	}
}

// What a save refuses before its text: a stale or missing base, a member it does not have, a bad
// name, and a server with no digest key. A key already used answers as the key's, before the text is
// read.
func TestLibrarySaveRefusals(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	first := ie.saved(t, ie.save(author, "labels", saveBody(t, libraryDoc, "v1.14", ""), "k-library-first-012345"), http.StatusCreated)
	other := ie.saved(t, ie.save(author, "other", saveBody(t, libraryDoc, "v1.14", ""), "k-library-other-012345"), http.StatusCreated)
	rows := ie.libraryRows(t)

	for i, c := range []struct{ name, base string }{
		{"labels", ""}, {"labels", *other.Revision}, {"new-name", *first.Revision},
	} {
		p := wantProblem(t, ie.save(author, c.name, saveBody(t, libraryDoc, "v1.14", c.base), "k-library-stale-"+string(rune('a'+i))),
			http.StatusConflict, "conflict")
		if p["rule"] != "stale-base" || p["name"] != c.name {
			t.Errorf("%s from %q: %v", c.name, c.base, p)
		}
	}
	for i, member := range []string{`"layer":"global"`, `"marks":[]`, `"declarations":{}`, `"scope":"library"`} {
		body := `{"contract":"v1.14",` + member + `,"document":"machine: {}\n"}`
		wantProblem(t, ie.save(author, "members", body, "k-library-member-"+string(rune('a'+i))), http.StatusBadRequest, "invalid-request")
	}
	wantProblem(t, ie.save(author, "Bad_Name", saveBody(t, libraryDoc, "v1.14", ""), "k-library-badname-0123"),
		http.StatusBadRequest, "invalid-request")

	// The same key with a text a check refuses is another request, never that check's answer.
	secret := saveBody(t, "machine:\n  token: bw-synthetic-reused\n", "v1.14", "")
	wantProblem(t, ie.save(author, "labels", secret, "k-library-first-012345"), http.StatusUnprocessableEntity, "idempotency-key-reused")

	bare := ie.build(options{})
	bare.d.ing = nil
	wantProblem(t, ie.do(bare, call{method: "PUT", path: libraryPath("bare"), token: author, key: "k-library-nokey-012345",
		body: saveBody(t, libraryDoc, "v1.14", "")}), http.StatusServiceUnavailable, "dependency-unavailable")

	if got := ie.libraryRows(t); got != rows {
		t.Fatalf("a refusal wrote rows: %v, were %v", got, rows)
	}
}

// Test 2, and test 9's references: a secret in a field identification knows, or a reference written
// any way, is library-reference and leaves nothing; its look-alike without one is saved.
func TestLibrarySaveRefusesSecrets(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	const value = "bw-synthetic-secret-canary"
	b64 := base64.StdEncoding.EncodeToString([]byte(value))
	etcd := "apiVersion: v1alpha1\nkind: KubeEtcdEncryptionConfig\nconfig:\n  apiVersion: apiserver.config.k8s.io/v1\n" +
		"  kind: EncryptionConfiguration\n  resources:\n    - resources: [secrets]\n      providers:\n        - secretbox:\n" +
		"            keys:\n              - name: key1\n                %s: " + b64 + "\n"
	wireguard := "apiVersion: v1alpha1\nkind: WireguardConfig\nname: wg0\n%slistenPort: 51820\n"
	env := func(v string) string { return "machine:\n  env:\n    A: " + v + "\n" }
	type secretCase struct{ name, refused, accepted string }
	field := func(name, head, leaf, v string) secretCase {
		return secretCase{name, head + leaf + ": " + v + "\n", env(v)}
	}
	cases := []secretCase{
		field("machine token", "machine:\n  ", "token", value),
		field("machine CA key", "machine:\n  ca:\n    ", "key", b64),
		field("cluster token", "cluster:\n  ", "token", value),
		field("cluster secret", "cluster:\n  ", "secret", b64),
		field("secretbox secret", "cluster:\n  ", "secretboxEncryptionSecret", b64),
		field("aescbc secret", "cluster:\n  ", "aescbcEncryptionSecret", b64),
		field("cluster CA key", "cluster:\n  ca:\n    ", "key", b64),
		field("etcd CA key", "cluster:\n  etcd:\n    ca:\n      ", "key", b64),
		field("service account key", "cluster:\n  serviceAccount:\n    ", "key", b64),
		{"etcd encryption provider key", strings.Replace(etcd, "%s", "secret", 1), env(b64)},
		{"wireguard private key", strings.Replace(wireguard, "%s", "privateKey: "+b64+"\n", 1), strings.Replace(wireguard, "%s", "", 1)},
		{"a reference", env("!bwref registry/pass"), env("registry/pass")},
		{"an alias of a reference", "machine:\n  env:\n    A: &a !bwref registry/pass\n    B: *a\n", "machine:\n  env:\n    A: &a x\n    B: *a\n"},
		{"a merged reference", "machine:\n  env: &e\n    A: !bwref registry/pass\n  nodeLabels:\n    <<: *e\n", env("x")},
		{"a list of merges", "machine:\n  env: &e\n    A: !bwref registry/pass\n  nodeLabels:\n    <<: [*e]\n", env("y")},
		{"reference text in quotes", env(`"!bwref registry/pass"`), env(`"bwref registry/pass"`)},
		{"reference text behind an escape", env(`"\x21bwref registry/pass"`), env(`"\x21 registry/pass"`)},
		{"an escaped reference tag", env("!bwr%65f registry/pass"), env("!!str registry/pass")},
		{"reference text in an embedded document", "machine:\n  files:\n    - path: /var/x\n      op: create\n      content: |\n        a: !bwref registry/pass\n",
			"machine:\n  files:\n    - path: /var/x\n      op: create\n      content: |\n        a: registry/pass\n"},
		{"a reference in a second document", env("x") + "---\napiVersion: v1alpha1\nkind: SideroLinkConfig\napiUrl: !bwref registry/pass\n",
			env("x") + "---\napiVersion: v1alpha1\nkind: SideroLinkConfig\napiUrl: https://a.example.test\n"},
		{"a secret field not one node", "cluster:\n  secretboxEncryptionSecret: !!binary " + b64 + "\n",
			env("!!binary " + b64)},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows := ie.libraryRows(t)
			name := "secret-" + string(rune('a'+i))
			rec := ie.save(author, name, saveBody(t, c.refused, "v1.14", ""), "k-library-secret-"+string(rune('a'+i)))
			p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
			if paths, _ := p["paths"].([]any); p["rule"] != "library-reference" || len(paths) == 0 {
				t.Fatalf("%v", p)
			}
			for _, s := range []string{value, b64} {
				if strings.Contains(rec.Body.String(), s) || ie.logged(s) {
					t.Fatal("the answer or a log holds the value")
				}
			}
			if got := ie.libraryRows(t); got != rows {
				t.Fatalf("a refused secret left rows: %v, were %v", got, rows)
			}
			ie.saved(t, ie.save(author, name, saveBody(t, c.accepted, "v1.14", ""), "k-library-accepted-"+string(rune('a'+i))),
				http.StatusCreated)
		})
	}
	// A binary scalar is no reference, so it is saved; composition refuses it (internal/compile).
	ie.saved(t, ie.save(author, "binary-text", saveBody(t, env("!!binary IWJ3cmVmIHJlZ2lzdHJ5L3Bhc3M="), "v1.14", ""),
		"k-library-binary-012345"), http.StatusCreated)
	if calls, _ := ie.f.paths(); calls != 0 || ie.f.encrypts != 0 {
		t.Errorf("the provider was written to: %d creates, %d encryptions", calls, ie.f.encrypts)
	}
	if !ie.logged("/library/fragments/secret-") {
		t.Error("control: the log holds no refused save")
	}
}

// Test 9: each check of a text, with no value in the refusal. The first check answers as the draft
// route does.
func TestLibrarySaveChecks(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	const value = "bw-synthetic-value-canary"
	refused := func(t *testing.T, name, doc, k, rule string) []string {
		t.Helper()
		rows := ie.libraryRows(t)
		rec := ie.save(author, name, saveBody(t, doc, "v1.14", ""), k)
		p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
		if p["rule"] != rule {
			t.Fatalf("%v; want rule %s", p, rule)
		}
		if strings.Contains(rec.Body.String(), value) || ie.logged(value) {
			t.Fatalf("the answer or a log holds the value: %s", rec.Body)
		}
		if got := ie.libraryRows(t); got != rows {
			t.Fatalf("a refused text left rows: %v, were %v", got, rows)
		}
		var paths []string
		list, _ := p["paths"].([]any)
		for _, v := range list {
			paths = append(paths, v.(string))
		}
		return paths
	}

	for i, c := range []struct{ name, doc, rule string }{
		{"only a comment", "# " + value + "\n", "parse"},
		{"two empty documents", "---\n---\n", "schema-unloadable"},
		{"a JSON patch", "- op: add\n  path: /machine/env\n  value: {A: " + value + "}\n", "schema-unloadable"},
		{"a scalar", value + "\n", "schema-unloadable"},
		{"an unknown field", "machine:\n  nonsense: " + value + "\n", "schema-unloadable"},
		{"a wrong type", "machine:\n  env: " + value + "\n", "schema-unloadable"},
		{"a whole document deleted", "apiVersion: v1alpha1\nkind: SideroLinkConfig\n$patch: delete\n", "schema-unloadable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := "k-library-ingress-" + string(rune('a'+i))
			paths := refused(t, "ingress", c.doc, k, c.rule)
			draft := ie.putFragment("ingress", `{"scope":"library","contract":"v1.14",`+fragmentPut(t, "cluster", c.doc, []string{}, nil)[1:],
				ie.etag, "k-draft-ingress-"+string(rune('a'+i))+"-0123")
			p := wantProblem(t, draft, http.StatusUnprocessableEntity, "validation-failed")
			var theirs []string
			list, _ := p["paths"].([]any)
			for _, v := range list {
				theirs = append(theirs, v.(string))
			}
			if p["rule"] != c.rule || !slices.Equal(paths, theirs) {
				t.Fatalf("the draft route answers %v %v; the save %v", p["rule"], theirs, paths)
			}
		})
	}

	for i, c := range []struct {
		name, doc, rule string
		paths           []string
	}{
		{"a document twice", "machine:\n  env:\n    A: " + value + "\n---\nmachine:\n  env:\n    B: b\n", "fragment-unreadable",
			[]string{"doc[0]", "doc[1]"}},
		{"a null", "null\n", "fragment-unreadable", []string{"doc[0]"}},
		{"an empty block", "{}\n", "rejected", []string{"doc[0]"}},
		{"a version alone", "version: v1alpha1\n", "rejected", []string{"doc[0]"}},
		{"two versions beside a null", "version: null\n---\nversion: v1alpha1\n---\nversion: v1beta1\n", "fragment-unreadable",
			[]string{"doc[1]/version", "doc[2]/version"}},
		{"a secret repeated", "---\n---\nmachine:\n  token: " + value + "\n  env:\n    A: " + value + "\n", "library-reference",
			[]string{"doc[1]/machine/env/A"}},
		// The first document is empty and is not stored; the positions are still the submitted ones.
		{"two versions", "---\n---\nversion: v1alpha1\nmachine:\n  env:\n    A: " + value + "\n---\nversion: v1beta1\n---\n", "fragment-unreadable",
			[]string{"doc[1]/version", "doc[2]/version"}},
		// The third document says nothing of the setting in dispute. The paths come document by document,
		// within one a block before what is inside it, and each once.
		{"a setting twice", "machine:\n  env:\n    A: a\n---\nmachine:\n  env:\n    A: " + value + "\n---\nmachine:\n  env:\n    B: b\n",
			"fragment-unreadable", []string{"doc[0]", "doc[0]/machine/env/A", "doc[1]", "doc[1]/machine/env/A", "doc[2]"}},
		// Two settings are refused and both stand under each delete: each delete is named once.
		{"a delete stated again", "machine:\n  env:\n    $patch: delete\n---\nmachine:\n  env:\n    $patch: delete\n---\nmachine:\n  env:\n    A: " + value + "\n    B: b\n",
			"fragment-unreadable", []string{"doc[0]", "doc[0]/machine/env", "doc[1]", "doc[1]/machine/env",
				"doc[2]", "doc[2]/machine/env/A", "doc[2]/machine/env/B"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if paths := refused(t, "later", c.doc, "k-library-later-"+string(rune('a'+i))+"-0123", c.rule); !slices.Equal(paths, c.paths) {
				t.Fatalf("paths %q; want %q", paths, c.paths)
			}
		})
	}

	// The draft route counts the same.
	repeat := "---\n---\nmachine:\n  token: " + value + "\n  env:\n    A: " + value + "\n"
	draft := ie.putFragment("repeat", fragmentPut(t, "cluster", repeat, []string{}, nil), ie.etag, "k-draft-repeat-012345")
	if p := wantProblem(t, draft, http.StatusUnprocessableEntity, "validation-failed"); !slices.Equal(p["paths"].([]any), []any{"doc[1]/machine/env/A"}) {
		t.Fatalf("%v", p)
	}

	// What a check accepts beside those: two documents, a delete, a list ending in a block of text
	// and an empty block beside a document, each stored as written.
	for i, doc := range []string{
		"machine:\n  env:\n    A: a\n---\n{}\n",
		"machine:\n  env:\n    A: a\n---\napiVersion: v1alpha1\nkind: SideroLinkConfig\napiUrl: https://a.example.test\n",
		"version: v1alpha1\n---\napiVersion: v1alpha1\nkind: SideroLinkConfig\napiUrl: https://a.example.test\n",
		"machine:\n  sysctls:\n    $patch: delete\n",
		"machine:\n  files:\n    - path: /var/x\n      op: create\n      content: |\n        one\n        two\n",
	} {
		b := ie.saved(t, ie.save(author, "accepted-"+string(rune('a'+i)), saveBody(t, doc, "v1.14", ""),
			"k-library-good-"+string(rune('a'+i))+"-01234"), http.StatusCreated)
		var stored string
		if err := ie.db.QueryRow(`SELECT document FROM fragment_revision WHERE id = $1`, *b.Revision).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if stored != doc {
			t.Errorf("stored %q; want %q", stored, doc)
		}
	}
}

// Test 9, the last check: a field the contract's node does not know, a $patch aside. The pinned
// library decodes all it loads, so the test takes one field out of the contract's data.
func TestLibrarySaveContractDecode(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	const doc = "machine:\n  env:\n    A: bw-synthetic-decode-canary\n"
	ie.saved(t, ie.save(author, "whole", saveBody(t, doc, "v1.14", ""), "k-library-whole-012345"), http.StatusCreated)

	whole := compile.DecodeData["v1.14"]
	raw, err := json.Marshal(whole)
	if err != nil {
		t.Fatal(err)
	}
	var narrowed compile.Documents
	if err := json.Unmarshal(raw, &narrowed); err != nil {
		t.Fatal(err)
	}
	machine := narrowed["v1alpha1"][""].Fields["machine"]
	if machine == nil || machine.Fields["env"] == nil {
		t.Fatal("the data holds no machine.env to take out")
	}
	delete(machine.Fields, "env")
	compile.DecodeData["v1.14"] = narrowed
	t.Cleanup(func() { compile.DecodeData["v1.14"] = whole })

	rows := ie.libraryRows(t)
	rec := ie.save(author, "narrow", saveBody(t, doc, "v1.14", ""), "k-library-narrow-01234")
	p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
	paths, _ := p["paths"].([]any)
	if p["rule"] != string(compile.RuleDecode) || !slices.Equal(paths, []any{"doc[0]/machine/env"}) ||
		strings.Contains(rec.Body.String(), "canary") || ie.logged("canary") || ie.libraryRows(t) != rows {
		t.Fatalf("%v", p)
	}
	ie.saved(t, ie.save(author, "patched", saveBody(t, "machine:\n  sysctls:\n    $patch: delete\n", "v1.14", ""),
		"k-library-patched-0123"), http.StatusCreated)
}

// A draft can store a new name's first revision between a save's check and its write. The text is not
// checked under the write's locks: the save is to be asked again, and checks against the stored contract.
func TestLibrarySaveMeetsFirstDraft(t *testing.T) {
	var between func()
	ie := newFragmentEnv(t, options{afterPrepare: func() {
		if f := between; f != nil {
			between = nil
			f()
		}
	}})
	author := ie.human("h-author")
	between = func() {
		ie.putFragment("raced", `{"scope":"library","contract":"v1.14",`+fragmentPut(t, "cluster", "machine:\n  env:\n    A: a\n", []string{}, nil)[1:],
			ie.etag, "k-raced-draft-012345")
	}
	body := saveBody(t, "machine:\n  env:\n    B: b\n", "", "")
	wantProblem(t, ie.save(author, "raced", body, "k-raced-save-0123456"), http.StatusServiceUnavailable, "transient-conflict")
	ie.saved(t, ie.save(author, "raced", body, "k-raced-save-0123456"), http.StatusCreated)
}

// Test 3: of two saves with one base, and of two creations of one new name, one is refused.
func TestLibrarySaveConcurrent(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	old, frg := seedShared(t, ie, "ntp", "v1.14", true, false)
	for _, c := range []struct {
		name, base, hold string
		arg              string
		want             []int
	}{
		{"ntp", old, `SELECT 1 FROM fragment WHERE id = $1 FOR UPDATE`, frg, []int{http.StatusOK, http.StatusConflict}},
		{"made", "", `SELECT pg_advisory_xact_lock(1651995254, hashtext('fragment/library/' || $1::text))`, "made",
			[]int{http.StatusCreated, http.StatusConflict}},
	} {
		revisions := count(t, ie.db, `SELECT count(*) FROM fragment_revision`)
		tx, err := ie.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback() })
		mustExec(t, tx, c.hold, c.arg)
		codes := make(chan int, 2)
		for _, k := range []string{"k-library-" + c.name + "-one-0123", "k-library-" + c.name + "-two-0123"} {
			body := saveBody(t, libraryDoc, "v1.14", c.base)
			go func() {
				codes <- ie.do(ie.api, call{method: "PUT", path: libraryPath(c.name), token: author, key: k, body: body}).Code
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
		if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision`); n != revisions+1 {
			t.Fatalf("%s: %d revisions, were %d", c.name, n, revisions)
		}
	}
}

// Test 4: a save and a publication that holds a library entry of the name, held at one lock in both
// orders: one moves the head, the other is refused, and neither deadlocks.
func TestLibrarySaveMeetsPublication(t *testing.T) {
	for _, existing := range []bool{true, false} {
		for _, saveFirst := range []bool{true, false} {
			name := map[bool]string{true: "a head", false: "a new name"}[existing] + ", " +
				map[bool]string{true: "save first", false: "publication first"}[saveFirst]
			t.Run(name, func(t *testing.T) {
				p := newPublishEnv(t)
				saver := p.buildWith(deps{ing: &fakeIngester{latest: 1}, timers: testTimers, runs: &sync.WaitGroup{}, owner: p.owner}, options{})
				base := ""
				var head string
				if existing {
					f := p.sharedFragment("ntp")
					head, base = f.head, f.newer
					p.adopt("fragment", "ntp", f.head, f.older, 4)
					p.share("fragment", "ntp", p.sharedRevision("ntp"), 2, 4)
				} else {
					p.share("fragment", "ntp", p.sharedRevision("ntp"), nil, nil)
				}
				p.selectToo(nil, "cluster/ntp")
				p.compiled()
				// A head there is, both lock. A new name's two inserts meet: the first is held with its
				// head inserted, a save at the act order's lock and a publication, which writes no act,
				// before its commit.
				reached, let := make(chan struct{}), make(chan struct{})
				var release func() error
				switch {
				case existing:
					tx, err := p.db.Begin()
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = tx.Rollback() })
					mustExec(t, tx, `SELECT 1 FROM fragment WHERE id = $1 FOR UPDATE`, head)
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
				waiting := 1
				saved, published := make(chan *httptest.ResponseRecorder, 1), make(chan *refusal, 1)
				body, token := saveBody(t, libraryDoc, "v1.14", base), p.human("h-author")
				save := func() {
					saved <- p.do(saver, call{method: "PUT", path: libraryPath("ntp"), token: token, key: "k-library-race-0123456", body: body})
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
				go one()
				if !existing && !saveFirst {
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
				} else if p := wantProblem(t, rec, http.StatusConflict, "conflict"); ref != nil || p["rule"] != "stale-base" {
					t.Fatalf("save %v, publication %+v", p, ref)
				}
				if p.logged("deadlocked") {
					t.Fatal("a deadlock was retried")
				}
			})
		}
	}
}

// Test 7, the fragment's half: taken out, the head stays with no revision and adoptions keep theirs;
// a later save brings the name back with its layer and contract.
func TestLibraryTakeOut(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := ie.human("h-author")
	first := ie.saved(t, ie.save(author, "labels", saveBody(t, libraryDoc, "v1.14", ""), "k-library-first-012345"), http.StatusCreated)
	other := ie.saved(t, ie.save(author, "other", saveBody(t, libraryDoc, "v1.14", ""), "k-library-other-012345"), http.StatusCreated)
	ie.adopted(t, "labels", first.ID, *first.Revision)
	before := ie.rowsOf(t, "library_adoption", "fragment_revision", "draft", "draft_source_entry")

	for i, base := range []string{"", *other.Revision} {
		p := wantProblem(t, ie.takeOut(author, "labels", base, "k-library-stale-"+string(rune('a'+i))), http.StatusConflict, "conflict")
		if p["rule"] != "stale-base" || p["name"] != "labels" {
			t.Errorf("from %q: %v", base, p)
		}
	}
	wantProblem(t, ie.takeOut(author, "no-such", *first.Revision, "k-library-nosuch-01234"), http.StatusNotFound, "not-found")

	const k = "k-library-remove-012345"
	rec := ie.takeOut(author, "labels", *first.Revision, k)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("take out: %d %q", rec.Code, rec.Body)
	}
	again := ie.takeOut(author, "labels", *first.Revision, k)
	if again.Code != http.StatusNoContent || again.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay: %d %v", again.Code, again.Header())
	}
	// The base is part of the request (§7.1).
	wantProblem(t, ie.takeOut(author, "labels", *other.Revision, k), http.StatusUnprocessableEntity, "idempotency-key-reused")
	wantProblem(t, ie.takeOut(author, "labels", *first.Revision, "k-library-gone-0123456"), http.StatusNotFound, "not-found")

	if n := count(t, ie.db, `SELECT count(*) FROM fragment WHERE id = $1 AND head_revision_id IS NULL AND head_revision = 2`, first.ID); n != 1 {
		t.Fatal("the head did not stay with no revision")
	}
	if n := count(t, ie.db, `SELECT count(*) FROM act WHERE action = 'library.fragment.remove' AND $1 = ANY (subjects)`, first.ID); n != 1 {
		t.Fatalf("%d removal acts", n)
	}
	for table, rows := range ie.rowsOf(t, "library_adoption", "fragment_revision", "draft", "draft_source_entry") {
		if rows != before[table] {
			t.Errorf("taking out changed %s", table)
		}
	}

	back := ie.saved(t, ie.save(author, "labels", saveBody(t, libraryDoc, "", ""), "k-library-back-0123456"), http.StatusOK)
	if back.ID != first.ID || back.Layer != "global" || *back.Contract != "v1.14" || *back.RevisionNumber != 2 || back.HeadRevision != 3 {
		t.Fatalf("brought back %+v", back)
	}
}

// Test 8: a person needs author on the whole installation and a service publisher; the act records
// the role that admitted the caller.
func TestLibrarySaveRoles(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	body := saveBody(t, libraryDoc, "v1.14", "")
	person := ie.human("h-viewer")
	ie.grant("h-viewer", auth.Author, ie.cluster)
	service := func(name string, role auth.Role) string {
		return ie.issueService(name, []auth.Role{role}, nil, auth.DefaultExpiry).Token
	}
	author, publisher := service("library-author", auth.Author), service("library-publisher", auth.Publisher)
	for i, token := range []string{person, author} {
		wantProblem(t, ie.save(token, "refused", body, "k-library-refused-"+string(rune('a'+i))), http.StatusForbidden, "forbidden")
		wantProblem(t, ie.takeOut(token, "refused", "", "k-library-unrefused-"+string(rune('a'+i))), http.StatusForbidden, "forbidden")
	}
	byService := ie.save(publisher, "by-service", body, "k-library-service-0123")
	if byService.Code != http.StatusCreated {
		t.Fatalf("%d %s", byService.Code, byService.Body)
	}
	ie.grant("h-viewer", auth.Author)
	ie.saved(t, ie.save(person, "by-person", body, "k-library-person-01234"), http.StatusCreated)
	for name, role := range map[string]string{"by-service": "publisher", "by-person": "author"} {
		if n := count(t, ie.db, `SELECT count(*) FROM act a JOIN fragment f ON f.id = ANY (a.subjects)
			WHERE f.name = $1 AND a.action = 'library.fragment.save' AND a.role = $2`, name, role); n != 1 {
			t.Errorf("%s: %d acts as %s", name, n, role)
		}
	}
}

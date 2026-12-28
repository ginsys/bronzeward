package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// The reads of a configuration of persistence-api.md §3.1.2.

type configurationEnv struct{ *buildEnv }

// importedText is the generated text with extra composed into it, as one import holds them.
func importedText(t *testing.T, generated, extra string) string {
	t.Helper()
	var p compile.Preview
	c, err := p.Compose([]compile.Part{{Text: storedAs(t, generated)}, {Text: storedAs(t, extra)}})
	if err != nil {
		t.Fatal(err)
	}
	return string(c.Text.Documents())
}

// newConfigurationEnv is a machine that runs a release made from the imported text and the fragment. mark is
// a setting of the last document of the import that is a secret, or "".
func newConfigurationEnv(t *testing.T, imported, fragment, mark string) configurationEnv {
	t.Helper()
	b := newBuildEnv(t)
	var marks []ingest.Path
	if mark != "" {
		marks = append(marks, ingest.Path{Doc: strings.Count(imported, "\n---\n"), Pointer: []string{mark}})
	}
	b.ibr = b.importBase(b.machine, imported, marks...)
	b.fragment("network", "site", fragment)
	rel, base := b.published()
	b.adopted(rel, base)
	return configurationEnv{b}
}

func (e configurationEnv) ask(token string) string {
	e.t.Helper()
	rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/configuration?machine=" + e.machine, token: token})
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("ETag") != "" {
		e.t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	e.noSecretIn(rec.Body.String())
	return rec.Body.String()
}

func (e configurationEnv) read(token string) configurationBody {
	e.t.Helper()
	var b configurationBody
	if err := json.Unmarshal([]byte(e.ask(token)), &b); err != nil {
		e.t.Fatal(err)
	}
	return b
}

// line is what the answer says of a setting: who decides, the outcome, and each side in it.
func (b configurationBody) line(document, pointer string) string {
	i := slices.IndexFunc(b.Settings, func(s configurationSetting) bool { return s.Document == document && s.Pointer == pointer })
	if i < 0 {
		return ""
	}
	said := func(v configurationValue) string {
		switch {
		case v.Value != nil:
			return *v.Value
		case v.Deleted:
			return "(deleted)"
		case v.Secret:
			return "(secret)"
		}
		return "-"
	}
	s := b.Settings[i]
	out := s.DecidedBy + " " + said(s.configurationValue)
	for _, of := range []struct {
		name  string
		sides []configurationSide
	}{{"beats", s.Beats}, {"same", s.Same}, {"sides", s.Sides}} {
		for _, o := range of.sides {
			out += "; " + of.name + " " + o.Place + " " + o.Fragment + " " + said(o.configurationValue)
			if o.Withheld {
				out += "withheld"
			}
		}
	}
	return out
}

func reading(b configurationBody) string {
	show := func(s *string) string {
		if s == nil {
			return "null"
		}
		return *s
	}
	readable := "null"
	if b.Readable != nil {
		readable = fmt.Sprint(*b.Readable)
	}
	return fmt.Sprintf("%s %t %s %s", show(b.OwnText), b.OwnTextNotRead, readable, show(b.Reason))
}

var identifier = regexp.MustCompile(`\b([a-z]{2,4})_[a-z2-7]{26}\b`)

// TestConfigurationKeepsValues: two machines differ only in a value of their import. A caller who may not
// read that text gets the same answer for both. The author's two answers are the control.
func TestConfigurationKeepsValues(t *testing.T) {
	generated := generatedConfig(t, "1.37.1")
	mtu := func(n string) string { return yamlDoc("LinkConfig", "name: zz0\nmtu: "+n+"\n") }
	racked := func(v string) string { return yamlDoc("KubeNodeConfig", "labels:\n  keep: k\n  rack: "+v+"\n") }
	for _, c := range []struct {
		name, one, other, fragment string
		mark                       string // of other
		want                       string // the author's reading of other
	}{
		{"one equals the fragment's", label("tier", "a"), label("tier", "z"), label("tier", "a"), "", "read false true null"},
		{"an address with fewer parts", external("https://example.test/a.yaml?v=1"), external("https://example.test"),
			external("https://example.test/b.yaml?v=2"), "", "read false true null"},
		{"a secret that is no text makes the machine unreadable", mtu("1500"), mtu("1400"), label("tier", "a"), "mtu",
			"read false false " + unreadSecret},
		{"a null, which says nothing", racked("r1"), racked("nothing"), label("rack", "r1"), "", "read false true null"},
		{"a block that holds only a null", label("rack", "r1"), label("rack", "nothing"), label("rack", "r1"), "", "read false true null"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var viewer, author [2]string
			for i, extra := range []string{c.one, c.other} {
				imported := strings.Replace(importedText(t, generated, extra), "rack: nothing", "rack: null", 1) // Talos writes no null
				e := newConfigurationEnv(t, imported, c.fragment, []string{"", c.mark}[i])
				e.readableBase(e.ibr)
				viewer[i] = identifier.ReplaceAllString(e.ask(e.human("h-viewer")), "$1")
				author[i] = identifier.ReplaceAllString(e.ask(e.human("h-author")), "$1")
				b := e.read(e.human("h-author"))
				if got := reading(b); i == 1 && got != c.want {
					t.Errorf("an author reads %s, want %s", got, c.want)
				}
				if (b.TwoForms == nil) == *b.Readable {
					t.Errorf("readable %t, two forms %#v", *b.Readable, b.TwoForms)
				}
			}
			if viewer[0] != viewer[1] {
				t.Errorf("a viewer can tell the two apart:\n%s\n%s", viewer[0], viewer[1])
			}
			if author[0] == author[1] {
				t.Error("an author reads the same of both")
			}
		})
	}
}

// TestConfigurationReaders: what each caller gets of a machine's own text.
func TestConfigurationReaders(t *testing.T) {
	const tierDoc = "KubeNodeConfig"
	e := newConfigurationEnv(t, importedText(t, generatedConfig(t, "1.37.1"), label("tier", "mine")+"---\n"+label("own", "yes")), label("tier", "shared"), "")
	elsewhere := e.createCluster(e.api, e.human("h-importer"), "k-cluster-b-0123456789")
	e.grant("h-viewer", auth.Author, elsewhere)
	const (
		all    = "read false true null | order shared; beats machine  mine | place \"yes\""
		keys   = "keys true null null | withheld -; sides machine  -withheld; sides all network shared | withheld -; sides machine  -withheld"
		hidden = "hidden true null null | place shared | "
	)
	expect := func(when string, want map[string]string) {
		t.Helper()
		for _, name := range slices.Sorted(maps.Keys(want)) {
			token := e.robot
			if name != "service" {
				token = e.human(name) // h-viewer is also an author of the other cluster
			}
			b := e.read(token)
			if got := reading(b) + " | " + b.line(tierDoc, "/labels/tier") + " | " + b.line(tierDoc, "/labels/own"); got != want[name] {
				t.Errorf("%s, %s:\n got %s\nwant %s", when, name, got, want[name])
			}
		}
	}
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER USER`)
	mustExec(t, e.db, `UPDATE import_base_revision SET author = $2 WHERE id = $1`, e.ibr, e.principalOf("h-importer"))
	e.readableBase(e.ibr)
	expect("read from the machine", map[string]string{"h-viewer": keys, "h-author": all, "h-approver": all, "service": keys})
	mustExec(t, e.db, `UPDATE staging_claim SET mode = 'encrypted', source = 'document', review = 'continued', continued_by = $2
		WHERE id = (SELECT ingestion FROM operation WHERE result ->> 'importBaseRevision' = $1)`, e.ibr, e.principalOf("h-importer"))
	expect("a file", map[string]string{"h-importer": all, "h-author": keys, "h-approver": keys})
	e.hide(e.ibr)
	expect("a hidden file", map[string]string{"h-importer": all, "h-author": hidden, "h-viewer": hidden, "h-approver": keys, "service": hidden})
}

// TestConfigurationSettings reads one machine that has each kind of outcome.
func TestConfigurationSettings(t *testing.T) {
	e := newConfigurationEnv(t, importedText(t, generatedConfig(t, "1.37.1"),
		label("tier", "mine")+"---\n"+label("gone", "x")+"---\n"+label("alike", "y")+"---\n"+times("[a.example.test]")+"---\n"+
			"machine:\n  sysctls: {vm.x: \"1\"}\n"),
		label("tier", "shared")+"---\n"+yamlDoc("KubeNodeConfig", "labels:\n  gone:\n    $patch: delete\n  alike: y\n")+"---\n"+
			times("[b.example.test]")+"---\n"+buildFragment(""), "")
	mustExec(t, e.db, `UPDATE machine SET name = 'node-a' WHERE id = $1`, e.machine)
	e.readableBase(e.ibr)
	before := e.rows()
	b, seen := e.read(e.human("h-author")), e.read(e.human("h-viewer"))
	if after := e.rows(); after != before {
		t.Errorf("the reads changed rows: %s, then %s", before, after)
	}
	for _, c := range []struct{ document, pointer, author, viewer string }{
		{"KubeNodeConfig", "/labels/tier", "order shared; beats machine  mine", "withheld -; sides machine  -withheld; sides all network shared"},
		{"KubeNodeConfig", "/labels/alike", `place "y"; same all network y`, "withheld -; sides machine  -withheld; sides all network y"},
		// The release does not show a label that a fragment deletes, so no key says that the import had it.
		{"KubeNodeConfig", "/labels/gone", "order (deleted); beats machine  x", "place (deleted)"},
		{"TimeSyncConfig", "/ntp/servers", "together - a.example.test\n- b.example.test; sides machine  - a.example.test; sides all network [b.example.test]",
			"withheld -; sides machine  -withheld; sides all network [b.example.test]"},
		{"", "/cluster/token", "place (secret)", "withheld -; sides machine  -withheld"},
		{"", "/machine/registries/config/reg.example.test/auth/password", "place (secret)", "place (secret)"},
	} {
		if got := b.line(c.document, c.pointer); got != c.author {
			t.Errorf("%s%s, an author:\n got %s\nwant %s", c.document, c.pointer, got, c.author)
		}
		if got := seen.line(c.document, c.pointer); got != c.viewer {
			t.Errorf("%s%s, a viewer:\n got %s\nwant %s", c.document, c.pointer, got, c.viewer)
		}
	}
	if !b.Compared || b.TwoForms == nil || len(b.TwoForms) != 0 || b.Hostname == nil || *b.Hostname != "node-a" {
		t.Errorf("compared %t, two forms %+v, host name %v", b.Compared, b.TwoForms, b.Hostname)
	}
	if seen.Compared || seen.TwoForms != nil || seen.Hostname != nil || seen.At != nil {
		t.Errorf("a viewer reads compared %t, two forms %+v, host name %v, at %v", seen.Compared, seen.TwoForms, seen.Hostname, seen.At)
	}
	if b.Release == nil || b.Machine.Role != nil || len(b.Refused) != 0 {
		t.Errorf("release %+v, role %v, refused %+v", b.Release, b.Machine.Role, b.Refused)
	}
	// Another published revision of the fragment.
	frv := id.New(id.FragmentRevision)
	mustExec(t, e.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, $2, 'network', 'site', $3, $4, '[]', now())`, frv, e.cluster, label("tier", "newer")+"---\n"+yamlDoc("SysctlConfig", "params: {vm.x: \"2\"}\n")+
		"---\n"+yamlDoc("HostnameConfig", "auto: \"off\"\nhostname: given\n"), e.seed)
	mustExec(t, e.db, `UPDATE fragment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE cluster = $1 AND name = 'network'`, e.cluster, frv)
	if b = e.read(e.human("h-author")); b.line("KubeNodeConfig", "/labels/tier") != "order newer; beats machine  mine" {
		t.Errorf("a newer revision of the fragment: %s", b.line("KubeNodeConfig", "/labels/tier"))
	}
	if b.Hostname != nil {
		t.Errorf("the fragment names the host, and the answer fills in %q", *b.Hostname)
	}
	if len(b.TwoForms) != 1 || !b.TwoForms[0].OldIn[0].Own || b.TwoForms[0].NewerIn[0].Fragment != "network" {
		t.Errorf("two forms %+v", b.TwoForms)
	}
}

// TestConfigurationRelease: whether what the machine runs was made from the texts that the answer reads. An
// operation gave the machine the release; after an adoption it holds its import base as it was.
func TestConfigurationRelease(t *testing.T) {
	s := newSplitEnv(t)
	e := configurationEnv{s.buildEnv}
	expect := func(when string, operation, adoption bool) {
		t.Helper()
		for source, want := range map[string]bool{"operation": operation, "adoption": adoption} {
			mustExec(t, e.db, `UPDATE machine_state SET applied_source = $2 WHERE machine = $1`, e.machine, source)
			for _, name := range []string{"h-author", "h-viewer"} {
				if b := e.read(e.human(name)); b.Release == nil || b.Release.SameTexts != want {
					t.Errorf("%s, applied by an %s, %s: release %+v, want the same texts %t", when, source, name, b.Release, want)
				}
			}
		}
	}
	expect("no fragment", true, true)
	with := s.republish("k-with-0123456789abcdefg", func() {
		s.fragment("one", "cluster", label("one", "a"))
		s.fragment("two", "cluster", label("two", "a"))
		s.assign("one", "two")
	})
	expect("two fragments published since", false, false)
	s.state("applied_release", with)
	expect("a release with these fragments", true, false)
	s.republish("k-order-0123456789abcdef", func() { s.assign("two", "one") })
	expect("another order", false, false)
	s.republish("k-newer-0123456789abcdef", func() {
		s.fragment("one", "cluster", label("one", "b"))
		s.assign("one", "two")
	})
	expect("a newer revision", false, false)
	s.republish("k-none-0123456789abcdefg", func() { s.assign() })
	expect("no fragment any more", false, true)
	s.republish("k-thinned-0123456789abcd", func() { s.thin(s.root, splitPath) })
	expect("another revision of the import base", false, false)
}

// rows is a count of every table.
func (e configurationEnv) rows() (out string) {
	e.t.Helper()
	if err := e.db.QueryRow(`SELECT string_agg(relname || ' ' || (xpath('/row/n/text()',
			query_to_xml(format('SELECT count(*) AS n FROM %I.%I', nspname, relname), false, true, '')))[1]::text, ', ' ORDER BY relname)
		FROM pg_class JOIN pg_namespace n ON n.oid = relnamespace WHERE relkind = 'r' AND nspname = current_schema()`).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// TestConfigurationKeys: a viewer reads a key of the machine's own text only where the release shows it.
func TestConfigurationKeys(t *testing.T) {
	e := configurationEnv{newBuildEnv(t)}
	imported := importedText(t, generatedConfig(t, "1.37.1"), label("tier", "a")+"  "+redactedName+": b\n")
	const installer = "installer: {}\n"
	if strings.Count(imported, installer) != 1 {
		t.Fatal("the generated configuration has no installer block")
	}
	e.ibr = e.importBase(e.machine, strings.Replace(imported, installer, "installer: {image: \"\"}\n", 1)+"---\n"+times("[]"))
	e.fragment("network", "site", label("disk", "d"))
	e.adopted(e.published())
	// A release shows a mark in the place of a name that is a secret.
	mustExec(t, e.db, `ALTER TABLE release_machine DISABLE TRIGGER USER`)
	mustExec(t, e.db, `UPDATE release_machine SET redacted = replace(redacted, $1, '<redacted>')`, redactedName)
	e.readableBase(e.ibr)
	if got := e.read(e.human("h-author")).line("KubeNodeConfig", "/labels/"+redactedName); got == "" {
		t.Error("an author reads no label with that name")
	}
	if strings.Contains(e.ask(e.human("h-viewer")), redactedName) {
		t.Error("a viewer reads a name that is a secret")
	}
	b := e.read(e.human("h-viewer"))
	for _, c := range []struct {
		document, pointer string
		named             bool
	}{{"KubeNodeConfig", "/labels/tier", true}, {"", "/persist", true}, {"TimeSyncConfig", "/ntp/servers", false}, {"UnattendedInstallConfig", "/installer/image", false},
		{"KubeNodeConfig", "/labels/node-role.kubernetes.io~1control-plane", true}, {"UnattendedInstallConfig", "/provisioning/wipe", true}} {
		if got := b.line(c.document, c.pointer); (got != "") != c.named {
			t.Errorf("%s%s: %q", c.document, c.pointer, got)
		}
	}
	// A release without a redacted configuration shows nothing.
	mustExec(t, e.db, `UPDATE release_machine SET redacted = NULL`)
	if b = e.read(e.human("h-viewer")); reading(b) != "not-shown true null null" || b.line("KubeNodeConfig", "/labels/tier") != "" {
		t.Errorf("without a redacted configuration: %s, %s", reading(b), b.line("KubeNodeConfig", "/labels/tier"))
	}
}

// TestConfigurationNotRead: texts that cannot be read as settings, a machine without an import base, and
// the requests that are refused.
func TestConfigurationNotRead(t *testing.T) {
	const odd = "machine:\n    sysctls: {$patch: replace, vm.x: \"1\"}\n"
	e := newConfigurationEnv(t, strings.Replace(generatedConfig(t, "1.37.1"), "machine:\n", odd, 1), label("tier", "a"), "")
	e.readableBase(e.ibr)
	author, viewer := e.read(e.human("h-author")), e.read(e.human("h-viewer"))
	if reading(author) != "read false false "+unreadText || len(author.Settings) != 0 {
		t.Errorf("an author reads %s and %d settings", reading(author), len(author.Settings))
	}
	if reading(viewer) != "keys true null null" || viewer.line("KubeNodeConfig", "/labels/tier") != "place a" || viewer.line("", "/cluster/token") != "" {
		t.Errorf("a viewer reads %s, %s, %s", reading(viewer), viewer.line("KubeNodeConfig", "/labels/tier"), viewer.line("", "/cluster/token"))
	}
	f := newConfigurationEnv(t, generatedConfig(t, "1.37.1"), odd, "")
	f.readableBase(f.ibr)
	for name, want := range map[string]string{"h-author": "read false false " + unreadText, "h-viewer": "keys true false " + unreadText} {
		if b := f.read(f.human(name)); reading(b) != want || len(b.Settings) != 0 {
			t.Errorf("with such a fragment %s reads %s and %d settings, want %s", name, reading(b), len(b.Settings), want)
		}
	}
	empty := decode[machineBody](t, e.do(e.api, machineCall(e.human("h-importer"), "k-machine-two-0123456", e.cluster,
		"1c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c")), http.StatusCreated).ID
	full := e.machine
	e.machine = empty
	if b := e.read(e.human("h-viewer")); reading(b) != "null false false "+noBase || b.Release != nil {
		t.Errorf("without an import base: %s, %+v", reading(b), b.Release)
	}
	at := prefix + "/clusters/" + e.cluster + "/configuration"
	other := prefix + "/clusters/" + e.createCluster(e.api, e.human("h-importer"), "k-cluster-b-0123456789") + "/configuration?machine=" + full
	busy := e.env.build(options{inSnapshot: func(int) error { return &pgconn.PgError{Code: "40001"} }})
	wantProblem(t, e.do(busy, call{method: "GET", path: at + "?machine=" + full, token: e.human("h-viewer")}), http.StatusServiceUnavailable, "transient-conflict")
	for _, c := range []struct {
		path, user string
		status     int
		code       string
	}{
		{at, "h-viewer", http.StatusBadRequest, "invalid-request"},
		{at + "?place=site", "h-viewer", http.StatusBadRequest, "invalid-request"},
		{at + "?place=all&place=all", "h-viewer", http.StatusBadRequest, "invalid-request"},
		{at + "?place=all", "", http.StatusForbidden, "forbidden"},
		{at + "?machine=" + full + "&place=all", "h-viewer", http.StatusBadRequest, "invalid-request"},
		{at + "?machine=" + full + "&machine=" + empty, "h-viewer", http.StatusBadRequest, "invalid-request"},
		{at + "?machine=" + id.New(id.Machine), "h-viewer", http.StatusNotFound, "not-found"},
		{other, "h-viewer", http.StatusNotFound, "not-found"},
		{at + "?machine=" + full, "", http.StatusForbidden, "forbidden"},
	} {
		token := e.roleless()
		if c.user != "" {
			token = e.human(c.user)
		}
		rec := e.do(e.api, call{method: "GET", path: c.path, token: token})
		wantProblem(t, rec, c.status, c.code)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %v", c.path, rec.Header())
		}
	}
}

// TestConfigurationMarksSecrets: a secret that a stored text holds as text, from before the pinned machinery
// knew its field, is no value in the answer.
func TestConfigurationMarksSecrets(t *testing.T) {
	token := "machine:\n  registries:\n    config:\n      reg.example.test:\n        auth: {password: plain-in-the-fragment}\n"
	m := storedShape{fragments: []shapeText{{"cluster", token}}}.build(t, shapeBase(t, "v1.14", machine.TypeWorker))
	at, texts, err := storedTexts(m)
	if err != nil {
		t.Fatal(err)
	}
	a := placedAnswer{texts: texts}
	fragments, ok := a.fragments(at)
	if !ok || !a.mark(0) {
		t.Fatal("the texts cannot be read")
	}
	read, err := readAsPlaces(at, texts)
	if err != nil {
		t.Fatal(err)
	}
	const password = "/machine/registries/config/reg.example.test/auth/password"
	all, err := a.settings(read)
	if err != nil {
		t.Fatal(err)
	}
	b := configurationBody{Settings: all}
	if got := b.line("", "/machine/token") + ", " + b.line("", password); got != "place (secret), place (secret)" {
		t.Errorf("an author reads %s", got)
	}
	// The own text speaks of the block around the fragment's setting, so the winner is not told there either.
	own := places.Key{Pointer: "/machine/registries"}
	if b.Settings, err = a.withheld(fragments, []places.Key{own}); err != nil {
		t.Fatal(err)
	}
	if got := b.line("", password); got != "withheld -; sides machine  -withheld; sides all frv0 (secret)" {
		t.Errorf("another caller reads %s", got)
	}
}

// TestConfigurationMarksAliases: a value that is the same node as such a secret is none either, wherever its
// text names it, and in what Talos put together from it.
func TestConfigurationMarksAliases(t *testing.T) {
	const plain = "plain-in-the-fragment"
	first := "machine:\n  registries:\n    config:\n      reg.example.test:\n        auth: &all {password: &p " + plain + "}\n" +
		"  sysctls: {vm.x: *p, vm.y: \"1\"}\n  certSANs: [*p]\n" +
		"---\napiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels: {tier: a}\n"
	m := storedShape{fragments: []shapeText{{"cluster", first}, {"role", "machine:\n  certSANs: [b.example.test]\n"}}}.build(t, shapeBase(t, "v1.14", machine.TypeWorker))
	at, texts, err := storedTexts(m)
	if err != nil {
		t.Fatal(err)
	}
	a := placedAnswer{texts: texts}
	fragments, ok := a.fragments(at)
	if !ok || !a.mark(0) {
		t.Fatal("the texts cannot be read")
	}
	read, err := readAsPlaces(at, texts)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := a.settings(read)
	if err != nil {
		t.Fatal(err)
	}
	other, err := a.withheld(fragments, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, all := range map[string][]configurationSetting{"an author": mine, "another caller": other} {
		b := configurationBody{Settings: all}
		out, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), plain) {
			t.Errorf("%s reads the secret: vm.x %s; certSANs %s", name, b.line("", "/machine/sysctls/vm.x"), b.line("", "/machine/certSANs"))
		}
		if got := b.line("", "/machine/sysctls/vm.y"); got != "place \"1\"" {
			t.Errorf("%s reads %s beside it", name, got)
		}
	}
	for _, c := range []struct{ auth, extra, want string }{
		{"{password: &p x}", "{a: *p, b: y}", " a"},
		{"{password: *p}", "{a: &p x, b: y}", " a"},
		{"&p {password: x}", "{a: *p, b: y}", " a"},
		{"{password: x}", "{a: &p y, b: *p}", ""},
		{"{password: *p}", "{&p x: y}", "refused"}, // the name of a setting
	} {
		first, second := "  registries: {config: {reg.example.test: {auth: "+c.auth+"}}}\n", "  kubelet: {extraConfig: "+c.extra+"}\n"
		if strings.Contains(c.extra, "&") {
			first, second = second, first
		}
		got := ""
		paths, err := ingest.SecretPaths(storedAs(t, "machine:\n"+first+second))
		for _, p := range paths {
			if p.Pointer[1] == "kubelet" {
				got += " " + strings.Join(p.Pointer[3:], "/")
			}
		}
		if err != nil {
			got = "refused"
		}
		if got != c.want {
			t.Errorf("%+v: got %q (%v)", c, got, err)
		}
	}
	// The name of a document is in the answer beside each of its settings.
	for _, c := range []struct{ text, want string }{{"name: &k wg0\nprivateKey: *k\n", "refused"}, {"name: wg0\nprivateKey: x\n", "read"}} {
		_, err := ingest.SecretPaths(storedAs(t, yamlDoc("WireguardConfig", c.text)))
		if got := map[bool]string{true: "read", false: "refused"}[err == nil]; got != c.want {
			t.Errorf("%q is %s: %v", c.text, got, err)
		}
	}
}

// TestConfigurationOfStoredShapes: an answer has a line for each setting that today's order decides, also
// for one that today's composition leaves out.
func TestConfigurationOfStoredShapes(t *testing.T) {
	lines := map[string]string{
		"a role fragment restates a container without its yes/no setting": "ContainerConfig/web /security/machinedAccess together (deleted); sides all frv0 true",
	}
	// The ingestion stores no fragment that deletes a whole document, the host name's own form aside
	// (compilation.md §2.3 step 3), so these reach no route.
	refused := []string{"a fragment deletes a document, and one after it gives a list twice", "one fragment gives an empty document and deletes it"}
	generated := shapeBase(t, "v1.15", machine.TypeWorker)
	for _, s := range storedShapes {
		if slices.Contains(refused, s.name) {
			continue
		}
		at, texts, err := storedTexts(s.build(t, generated))
		if err != nil {
			t.Fatal(err)
		}
		read, err := readAsPlaces(at, texts)
		if err != nil {
			t.Fatal(err)
		}
		if read.unread != "" {
			continue
		}
		a := placedAnswer{texts: texts}
		if _, ok := a.fragments(at); !ok || !a.mark(0) {
			t.Fatalf("%s: the texts cannot be read", s.name)
		}
		var b configurationBody
		if b.Settings, err = a.settings(read); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		for k := range read.by {
			if !slices.ContainsFunc(b.Settings, func(s configurationSetting) bool { return k.Meets(places.Key(s.configurationKey)) }) {
				t.Errorf("%s: no line for %v", s.name, k)
			}
		}
		if want, ok := lines[s.name]; ok {
			f := strings.SplitN(want, " ", 3)
			if got := b.line(f[0], f[1]); got != f[2] {
				t.Errorf("%s:\n got %s\nwant %s", s.name, got, f[2])
			}
			delete(lines, s.name)
		}
	}
	if len(lines) != 0 {
		t.Errorf("shapes not read: %v", lines)
	}
}

// TestConfigurationFaults: each fault of a machine's selections is named to every role, beside the settings
// that the other texts give. The role is the recorded one.
func TestConfigurationFaults(t *testing.T) {
	e := newConfigurationEnv(t, generatedConfig(t, "1.37.1"), label("tier", "a"), "")
	e.readableBase(e.ibr)
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER USER`)
	mustExec(t, e.db, `UPDATE import_base_revision SET machine_role = 'controlplane' WHERE id = $1`, e.ibr)
	if b := e.read(e.human("h-viewer")); len(b.Refused) != 0 || b.Machine.Role == nil || *b.Machine.Role != "controlplane" {
		t.Errorf("refused %+v, role %v", b.Refused, b.Machine.Role)
	}
	f := e.sharedFragment("ntp")
	e.adopt("fragment", "ntp", f.head, f.newer, 1)
	e.adoptedSharedProfile("shared-set", f.older)
	mustExec(t, e.db, `UPDATE assignment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE machine = $1`, e.machine,
		e.publishEnv.assignmentRevision([]string{"standard", "gone-set", "shared-set"}, "role/network", "site/gone", "cluster/ntp"))
	mustExec(t, e.db, `UPDATE fragment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE cluster = $1 AND name = 'base'`,
		e.cluster, e.fragmentRevision(e.cluster, "base", "global"))
	want := "pin-moved standard base 0, no-revision gone-set 0, no-revision gone site 0, other-layer network role 0, two-revisions ntp 2"
	for _, name := range []string{"h-viewer", "h-author"} {
		b := e.read(e.human(name))
		var got []string
		for _, r := range b.Refused {
			got = append(got, strings.Join(strings.Fields(fmt.Sprint(r.Cause, " ", r.Profile, " ", r.Fragment, " ", r.Layer, " ", len(r.Sources))), " "))
		}
		if strings.Join(got, ", ") != want || b.line("KubeNodeConfig", "/labels/tier") != "place a" {
			t.Errorf("%s reads %s and %s", name, strings.Join(got, ", "), b.line("KubeNodeConfig", "/labels/tier"))
		}
	}
}

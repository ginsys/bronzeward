package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/machine"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// The comparison of persistence-api.md §3.7.

// comparisonEnv is a configuration environment whose machine is a worker, with the rows written
// straight into the store: a comparison judges a stored row, however it got there.
type comparisonEnv struct{ configurationEnv }

const comparedTier = "KubeNodeConfig"

// comparisonImport is the machine's own text: a setting that no fragment gives, and one and a list
// that the fragment gives too.
func comparisonImport(t *testing.T, own string) string {
	t.Helper()
	extra := "version: v1alpha1\nmachine:\n  env:\n    BW_OWN: " + own + "\n  certSANs:\n    - a.example\n---\n" +
		yamlDoc(comparedTier, "labels:\n  tier: mine\n")
	return importedText(t, generatedConfig(t, "1.37.1"), extra)
}

func comparisonFragment() string {
	return "version: v1alpha1\nmachine:\n  certSANs:\n    - b.example\n---\n" + yamlDoc(comparedTier, "labels:\n  tier: shared\n")
}

func newComparisonEnv(t *testing.T, imported, fragment, mark string) comparisonEnv {
	t.Helper()
	e := comparisonEnv{newConfigurationEnv(t, imported, fragment, mark)}
	e.role("worker")
	e.readableBase(e.ibr)
	return e
}

func (e comparisonEnv) role(role string) {
	t := e.t
	t.Helper()
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE import_base_revision SET machine_role = nullif($2, '') WHERE id = $1`, e.ibr, role)
	mustExec(t, e.db, `ALTER TABLE import_base_revision ENABLE TRIGGER immutable_rows`)
}

// row stores a waiting row at place, a wider place or the machine where place is "".
func (e comparisonEnv) row(place, act, document, pointer, text string) string {
	e.t.Helper()
	change, machine := id.New(id.Change), ""
	if place == "" {
		place, machine = "machine", e.machine
	}
	e.human("h-author")
	mustExec(e.t, e.db, `INSERT INTO waiting_change (id, cluster, act, place, machine, document, pointer, text, author, at, revision)
		VALUES ($1, $2, $3, $4, nullif($5, ''), $6, $7, $8, $9, now(),
		(SELECT coalesce(max(revision), 0) + 1 FROM waiting_change WHERE cluster = $2))`,
		change, e.cluster, act, place, machine, document, pointer, text, e.principalOf("h-author"))
	return change
}

func (e comparisonEnv) empty() { mustExec(e.t, e.db, `DELETE FROM waiting_change`) }

func (e comparisonEnv) compare(token string) (string, comparisonBody) {
	e.t.Helper()
	rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/changes/comparison?machine=" + e.machine, token: token})
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("ETag") != "" {
		e.t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	e.noSecretIn(rec.Body.String())
	var b comparisonBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		e.t.Fatal(err)
	}
	return rec.Body.String(), b
}

func outcome(v configurationValue) string {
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

// said is one side of a comparison: a waiting one is marked.
func said(sides ...comparedValue) string {
	var out []string
	for _, v := range sides {
		s := v.DecidedBy + " " + outcome(v.configurationValue)
		of := func(name string, list []configurationSide) {
			for _, o := range list {
				s += "; " + name + " " + o.Place
				if o.Waiting {
					s += " waiting"
					if o.Revision != "" {
						s += " WITH A REVISION"
					}
				}
				s += " " + outcome(o.configurationValue)
			}
		}
		if v.From != nil {
			of("from", []configurationSide{*v.From})
		}
		of("beats", v.Beats)
		of("same", v.Same)
		of("sides", v.Sides)
		out = append(out, s)
	}
	return strings.Join(out, "")
}

// line is what the answer says of one setting: stored, would, whether that differs, and its rows.
func (b comparisonBody) line(document, pointer string) string {
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Document == document && s.Pointer == pointer })
	if i < 0 {
		return ""
	}
	s := b.Settings[i]
	part := func(v *comparedValue) string {
		if v == nil {
			return "none"
		}
		return said(*v)
	}
	changed := "?"
	if s.Changed != nil {
		changed = fmt.Sprint(*s.Changed)
	}
	return fmt.Sprintf("%s => %s | %s %d", part(s.Stored), part(s.Would), changed, len(s.Changes))
}

// changed is the settings that the answer says differ.
func (b comparisonBody) changed() (out []string) {
	for _, s := range b.Settings {
		if s.Changed != nil && *s.Changed {
			out = append(out, s.Document+" "+s.Pointer)
		}
	}
	return out
}

func TestComparisonSettings(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	author := e.human("h-author")
	const (
		tier = "order shared; from all shared; beats machine mine"
		own  = "place a; from machine a"
	)
	for _, c := range []struct {
		name                     string
		place, act, doc, pointer string
		text                     string
		want                     string
		changed                  []string
	}{
		{"a value typed", "", "set", "", "/machine/env/BW_NEW", "typed",
			"none => place typed; from machine waiting typed | true 1", []string{" /machine/env/BW_NEW"}},
		{"another value of its own", "", "set", "", "/machine/env/BW_OWN", "b",
			own + " => place b; from machine waiting b | true 1", []string{" /machine/env/BW_OWN"}},
		{"the value it has", "", "set", "", "/machine/env/BW_OWN", "a",
			own + " => place a; from machine waiting a | false 1", nil},
		{"its own value where the fragment wins today", "", "set", comparedTier, "/labels/tier", "mine",
			tier + " => place mine; from machine waiting mine; beats all shared | true 1", []string{comparedTier + " /labels/tier"}},
		{"typed at all machines where the machine says its own", "all", "set", "", "/machine/env/BW_OWN", "z",
			own + " => place a; from machine a; beats all waiting z | false 1", nil},
		{"left out where nothing says it", "", "leave-out", comparedTier, "/labels/gone", "",
			"none => place (deleted); from machine waiting (deleted) | false 1", nil},
		{"left out here", "", "leave-out", comparedTier, "/labels/tier", "",
			tier + " => place (deleted); from machine waiting (deleted); beats all shared | true 1", []string{comparedTier + " /labels/tier"}},
		{"the wider value where there is none", "", "unset", "", "/machine/env/BW_OWN", "",
			own + " => none | true 1", []string{" /machine/env/BW_OWN"}},
		{"the wider value over the fragment", "", "unset", comparedTier, "/labels/tier", "",
			tier + " => place shared; from all shared | false 1", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := comparisonEnv{configurationEnv{e.buildEnv}}
			e.t = t
			e.empty()
			change := e.row(c.place, c.act, c.doc, c.pointer, c.text)
			raw, b := e.compare(author)
			if got := b.line(c.doc, c.pointer); got != c.want {
				t.Errorf("got  %s\nwant %s\n%s", got, c.want, raw)
			}
			if got := b.changed(); !slices.Equal(got, c.changed) {
				t.Errorf("changed %q; want %q", got, c.changed)
			}
			if b.Reason != "" || b.Unreadable != "" {
				t.Errorf("reason %q %s", b.Reason, raw)
			}
			if b.Compared == nil || !*b.Compared || b.Withheld || len(b.Changes) != 1 || b.Changes[0].ID != change || !b.Changes[0].Reaches ||
				b.Blocked == nil || len(b.Blocked) != 0 || b.Refused == nil || b.Release == nil {
				t.Errorf("answer %s", raw)
			}
		})
	}
}

// A row that the settings have no room for is named, without its value, and the rest is compared.
func TestComparisonBlocked(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	author := e.human("h-author")
	const sentinel = "BWSYNTH-typed-value"
	unfit := []string{
		e.row("", "set", "", "/machine/udev/rules", "[&x "+sentinel+", *x]"),    // stored before an alias was refused
		e.row("", "set", "", "/machine/kubelet/extraConfig"+deep(62), sentinel), // and before a pointer had a bound
		e.row("", "unset", "", "/machine/env/BW_GONE", ""),                      // the own text says nothing there
		e.row("", "set", "", "/machine/type", "controlplane"),                   // the role is not changed here
		e.row("", "set", "LinkConfig/eth0", "/mtu", "1400"),                     // a card is not built
		e.row("all", "set", "", "/machine/nosuch", sentinel),
		e.row("worker", "set", "", "/machine/time/disabled", sentinel),
		e.row("", "set", "", "/machine/env/BW_OWN/deeper", sentinel),
		e.row("", "set", "", "/machine/token", sentinel), // a secret stands there
		e.row("all", "unset", "", "/machine/token", ""),
		e.row("", "set", "", "/machine/env/BW_INT", "!!int x"), // tags that the text does not fit
		e.row("all", "set", "", "/machine/env/BW_TAG", "!foo x"),
	}
	good := e.row("", "set", "", "/machine/env/BW_GOOD", "fine")
	e.row("all", "set", "", "/machine/kubelet/extraConfig"+deep(61), "fine") // at the bound
	raw, b := e.compare(author)
	var got []string
	for _, x := range b.Blocked {
		got = append(got, x.Change)
		if x.Kind != blockedDoesNotFit || x.Message == "" || len(x.Settings) != 1 || strings.Contains(x.Message, sentinel) {
			t.Errorf("blocked %+v", x)
		}
	}
	slices.Sort(got)
	slices.Sort(unfit)
	if !slices.Equal(got, unfit) || len(b.Changes) != len(unfit)+2 {
		t.Errorf("blocked %v; want %v\n%s", got, unfit, raw)
	}
	if line := b.line("", "/machine/env/BW_GOOD"); line != "none => place fine; from machine waiting fine | true 1" {
		t.Errorf("the row %s: %s", good, line)
	}
	if strings.Contains(raw, sentinel) {
		t.Errorf("a value that was not applied is shown: %s", raw)
	}
}

func deep(steps int) string { return strings.Repeat("/a", steps) }

// What the rules of places refuse of the result cannot be saved, and the first row that takes part is
// named (§3.7).
func TestComparisonUndecided(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), label("tier", "shared"), "")
	author := e.human("h-author")
	for name, text := range map[string]string{"another list": "[c.example]", "the list it has": "[a.example]"} {
		e.empty()
		e.row("", "set", "", "/machine/certSANs", text)
		first := e.row("all", "set", "", "/machine/certSANs", "[b.example]")
		raw, b := e.compare(author)
		if len(b.Blocked) != 1 || b.Blocked[0].Kind != blockedPlace || b.Blocked[0].Change != first || b.Blocked[0].Message == "" {
			t.Errorf("%s: blocked %+v", name, b.Blocked)
		}
		if line := b.line("", "/machine/certSANs"); !strings.Contains(line, " => undecided -") || !strings.Contains(line, "sides machine waiting") ||
			!strings.HasSuffix(line, "| true 2") {
			t.Errorf("%s: %s\n%s", name, line, raw)
		}
	}
}

// A caller who does not pass gets the rows and the settings that they touch, and nothing of the
// machine's own text: two machines that differ in it alone are answered alike.
func TestComparisonWithheld(t *testing.T) {
	var answers, controls [2]string
	for i, own := range []string{"BWSYNTH-one", "BWSYNTH-other"} {
		e := newComparisonEnv(t, comparisonImport(t, own), comparisonFragment(), "")
		e.row("", "set", "", "/machine/env/BW_OWN", "typed")
		e.row("", "unset", comparedTier, "/labels", "")
		e.row("all", "leave-out", "", "/machine/certSANs", "")
		e.row("controlplane", "set", "", "/machine/env/BW_CP", "typed")
		raw, b := e.compare(e.human("h-viewer"))
		if !b.Withheld || b.Compared != nil || b.Blocked != nil || b.Refused != nil || b.Reason != "" || b.Release == nil || len(b.Changes) != 3 {
			t.Errorf("a viewer reads %s", raw)
		}
		if strings.Contains(raw, "warnings") {
			t.Errorf("a viewer reads warnings or their number: %s", raw)
		}
		var got []string
		for _, s := range b.Settings {
			got = append(got, fmt.Sprintf("%s %s %d", s.Document, s.Pointer, len(s.Changes)))
			if s.Stored != nil || s.Would != nil || s.Changed != nil {
				t.Errorf("a viewer reads %s", raw)
			}
		}
		want := []string{" /machine/certSANs 1", " /machine/env/BW_OWN 1", comparedTier + " /labels/tier 1"}
		if !slices.Equal(got, want) {
			t.Errorf("settings %q; want %q", got, want)
		}
		if strings.Contains(raw, "BWSYNTH") || strings.Contains(raw, `"typed"`) || strings.Contains(raw, "shared") {
			t.Errorf("a value is shown: %s", raw)
		}
		answers[i] = identifier.ReplaceAllString(raw, "$1")
		// Those rows stand where today's order decides, which tells nothing of the machine's own setting.
		e.empty()
		e.row("", "set", "", "/machine/env/BW_OWN", "typed")
		controls[i] = identifier.ReplaceAllString(func() string { r, _ := e.compare(e.human("h-author")); return r }(), "$1")
		e.hide(e.ibr)
		if raw, b := e.compare(e.human("h-author")); b.Settings == nil || strings.Contains(raw, "BWSYNTH") {
			t.Errorf("after a hide: %s", raw)
		}
	}
	if answers[0] != answers[1] {
		t.Errorf("a viewer can tell the two apart:\n%s\n%s", answers[0], answers[1])
	}
	if controls[0] == controls[1] {
		t.Error("an author reads the same of both")
	}
}

func TestComparisonNothingCompared(t *testing.T) {
	// A secret that is no text: the stored cluster cannot be read, which is never "no change".
	mtu := yamlDoc("LinkConfig", "name: zz0\nmtu: 1400\n")
	e := newComparisonEnv(t, importedText(t, generatedConfig(t, "1.37.1"), mtu), label("tier", "shared"), "mtu")
	e.row("", "set", "", "/machine/env/BW_X", "v")
	raw, b := e.compare(e.human("h-author"))
	if b.Compared == nil || *b.Compared || b.Reason != unreadSecret || b.Unreadable != unreadableStored || len(b.Settings) != 0 || len(b.Changes) != 1 {
		t.Errorf("unreadable: %s", raw)
	}

	e = newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	author := e.human("h-author")
	e.row("worker", "set", "", "/machine/env/BW_W", "v")
	e.role("")
	raw, b = e.compare(author)
	if len(b.Changes) != 1 || b.Changes[0].Reaches || len(b.changed()) != 0 || b.line("", "/machine/env/BW_W") != "" {
		t.Errorf("no role: %s", raw)
	}

	e.machine = decode[machineBody](t, e.do(e.api,
		machineCall(e.human("h-importer"), "k-machine-none-0123456", e.cluster, "2c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c")), http.StatusCreated).ID
	raw, b = e.compare(author)
	if b.Compared == nil || *b.Compared || b.Reason != noBase || b.Unreadable != unreadableStored || b.Release != nil || len(b.Settings) != 0 {
		t.Errorf("no import base: %s", raw)
	}
}

// A comparison judges a stored value as the write judged the typed one, so what the write stores has
// to pass again and stay as it is.
func TestComparisonTypedAgain(t *testing.T) {
	decodes := func(doc []byte) (string, error) { return compile.Setting("v1.14", doc) }
	judged := func(pointer []string, value string) ingest.Typed {
		t.Helper()
		in, err := ingest.Read(strings.NewReader(value), ingest.MaxDocument)
		if err != nil {
			t.Fatal(err)
		}
		typed, err := ingest.Type(in, "", pointer, decodes)
		if err != nil || typed.Fault != "" {
			t.Fatalf("%q: %v %q %s", value, err, typed.Fault, typed.Reason)
		}
		return typed
	}
	env, names := []string{"machine", "env", "A"}, []string{"machine", "certSANs"}
	for _, value := range []string{"a", `"quoted"`, "'null'", "123", "true", "|\n  two\n  lines\n", "|+\n  kept\n\n", "# c\na # d", `"a: b"`, "ü"} {
		if first := judged(env, value); judged(env, first.Text).Text != first.Text {
			t.Errorf("%q is stored as %q, which reads as another", value, first.Text)
		}
	}
	for _, value := range []string{"[a, b]", "- a\n- b\n", "[]"} {
		if first := judged(names, value); judged(names, first.Text).Text != first.Text {
			t.Errorf("%q is stored as %q, which reads as another", value, first.Text)
		}
	}
}

// Publications, plans and releases are the same with and without waiting rows (§3.7, test 1).
func TestComparisonNoPublicationReadsARow(t *testing.T) {
	imported := generatedConfig(t, "1.37.1")
	generations := regexp.MustCompile(`s-[a-z0-9]{26}`)
	instants := regexp.MustCompile(`\d{4}-\d\d-\d\dT[0-9:.]+(Z|\+\d\d:\d\d)`)
	published := func(rows bool, tier string) string {
		e := comparisonEnv{configurationEnv{newBuildEnv(t)}}
		e.ibr = e.importBase(e.machine, imported)
		e.fragment("network", "site", label("tier", tier))
		extra := (&itemEnv{comparisonEnv: e}).item(true, "extra", "cluster", labels("extra", "x"))
		if rows {
			e.row("", "set", "", "/machine/env/BW_NEW", "typed")
			e.row("all", "leave-out", "", "/machine/certSANs", "")
			var network string
			if err := e.db.QueryRow(`SELECT id FROM fragment WHERE cluster = $1 AND name = 'network'`, e.cluster).Scan(&network); err != nil {
				t.Fatal(err)
			}
			for _, r := range [][]any{{"detach", network, nil, 901}, {"attach", extra.head, extra.revision, 902}} {
				mustExec(t, e.db, `INSERT INTO waiting_change (id, cluster, act, place, fragment, item_revision, text, author, at, revision)
					VALUES ($1, $2, $3, 'all', $4, $5, '', $6, now(), $7)`,
					id.New(id.Change), e.cluster, r[0], r[1], r[2], e.principalOf("h-author"), r[3])
			}
		}
		rel, _ := e.published()
		plan := decode[planBody](t, e.plan(e.robot, "k-comparison-plan-0123", adoptBody(rel, e.machine, "")), http.StatusCreated)
		var release string
		if err := e.db.QueryRow(`SELECT redacted::text FROM release_machine WHERE release = $1 AND machine = $2`, rel, e.machine).
			Scan(&release); err != nil {
			t.Fatal(err)
		}
		if plan.Release != rel {
			t.Errorf("the plan is for %s, not for %s", plan.Release, rel)
		}
		body, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		return instants.ReplaceAllString(generations.ReplaceAllString(identifier.ReplaceAllString(release+string(body), "$1"), "s"), "t")
	}
	without := published(false, "shared")
	if with := published(true, "shared"); with != without {
		t.Errorf("with rows:\n%s\nwithout:\n%s", with, without)
	}
	if published(false, "drafted") == without {
		t.Error("the control: a drafted change does not change the release")
	}
}

func noReferences(string) ([]places.Key, error) { return nil, nil }

// A secret that stands as the name of a setting is in no pointer, also for a caller who does not pass.
func TestComparisonSecretName(t *testing.T) {
	const plain = "BWSYNTH-named"
	m := storedShape{fragments: []shapeText{{"cluster", "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {&p " + plain + ": y}}\n" +
		"  registries: {config: {reg.example.test: {auth: {password: *p}}}}\n"}}}.build(t, shapeBase(t, "v1.14", machine.TypeWorker))
	b := comparisonBody{Settings: []comparisonSetting{}}
	row := waitingRow{id: "r", place: "machine", act: "leave-out", key: places.Key{Pointer: "/machine/kubelet/extraConfig"}}
	if err := b.touched(m, []waitingRow{row}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil || strings.Contains(string(raw), plain) || len(b.Settings) != 1 || b.Settings[0].Pointer != row.key.Pointer {
		t.Errorf("%v %s", err, raw)
	}
}

// What a stored text holds as a secret stays one where the text is written out with a change in it,
// also where an alias of it stands elsewhere.
func TestComparisonSecretAlias(t *testing.T) {
	const plain = "BWSYNTH-aliased"
	m := storedShape{}.build(t, shapeBase(t, "v1.14", machine.TypeWorker))
	m.sources["ibr"] = storedSource{document: "version: v1alpha1\nmachine:\n  type: worker\n  token: t\n  certSANs: [a.example]\n" +
		"  registries: {config: {reg.example.test: {auth: {password: &p " + plain + "}}}}\n  sysctls: {vm.x: *p}\n"}
	rows := []waitingRow{
		{id: "own", place: "machine", act: "set", key: places.Key{Pointer: "/machine/env/A"}, text: "v"},
		{id: "all", place: "all", act: "set", key: places.Key{Pointer: "/machine/sysctls/vm.x"}, text: "other"},
	}
	b := comparisonBody{Settings: []comparisonSetting{}, Compared: new(bool)}
	if err := b.compare(m, "v1.14", rows, waitingItems{}, noReferences); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil || !*b.Compared || strings.Contains(string(raw), plain) {
		t.Errorf("%v %s", err, raw)
	}
}

// A warning names no value that the page hides: where a text holds a secret as itself under an anchor, a
// card's name can be that value by an alias, by a number or written out of the alias, and no card is named.
// The warning of the eviction limits names only the five signals, and stays.
func TestComparisonSecretAliasWarning(t *testing.T) {
	const plain, password = "BWSYNTH-aliased", "/machine/registries/config/reg.example.test/auth/password"
	route := func(name, last string) string {
		return "      - {interface: " + name + ", routes: [{network: 0.0.0.0/0, gateway: 192.0.2." + last + "}]}\n"
	}
	vlan := "      - {interface: eth0, vlans: [{vlanId: *p, routes: [{network: 0.0.0.0/0, gateway: 192.0.2.1}]}]}\n"
	first := route("*p", "1") + route("eth1", "2")
	limit := "---\napiVersion: v1alpha1\nkind: KubeletConfig\nconfig:\n  evictionHard: {memory.available: 1Gi}\n"
	const nameless = "two-default-gateways: Two cards have a default gateway of the same priority (IPv4). " +
		"Only one is used. Take one away or give one another metric."
	set := waiting("r", "machine", "set", "/machine/env/A", "v")
	auth := func(password string) string { return "{username: u, password: " + password + "}" }
	named := route("eth0", "1") + route("eth1", "2")
	for name, c := range map[string]struct {
		auth, interfaces string
		row              waitingRow
		want             []string
	}{
		"an alias":  {auth("&p " + plain), first, set, []string{nameless}},
		"binary":    {auth("&p !!binary QldTWU5USC1iaW4="), first, set, []string{nameless}},
		"taken out": {auth("&p " + plain), first, waiting("r", "machine", "unset", password, ""), []string{nameless}},
		"a VLAN id": {auth("&p 37"), vlan + route("eth1", "2"), set, []string{nameless}},
		"no anchor": {auth(plain), named, set, []string{twoGatewaysSaid}},
		// An anchor on a block around the secret gives it to another place too. A text that merges such a
		// block reads as no settings: nothing of it is shown, and no warning is given.
		"a block anchored": {"&a " + auth(plain), named, set, []string{nameless}},
		"merged":           {"{<<: *a, username: u}", first, set, nil},
		"the limits": {auth("&p " + plain), first + limit, set, []string{nameless, "eviction-limits: This list of eviction limits may " +
			"switch others off: nodefs.available, nodefs.inodesFree, imagefs.available, imagefs.inodesFree. " +
			"Add them, or set mergeDefaultEvictionSettings to true."}},
	} {
		t.Run(name, func(t *testing.T) {
			m := storedShape{}.build(t, shapeBase(t, "v1.14", machine.TypeWorker))
			env := ""
			if name == "merged" {
				env = "  env: &a {password: &p " + plain + "}\n"
			}
			m.sources["ibr"] = storedSource{document: "version: v1alpha1\nmachine:\n  type: worker\n  token: t\n" + env +
				"  registries: {config: {reg.example.test: {auth: " + c.auth + "}}}\n" +
				"  network:\n    interfaces:\n" + c.interfaces}
			b := comparisonBody{Settings: []comparisonSetting{}, Compared: new(bool)}
			if err := b.compare(m, "v1.14", []waitingRow{c.row}, waitingItems{}, noReferences); err != nil {
				t.Fatal(err)
			}
			if got := warned(b); !slices.Equal(got, c.want) {
				t.Errorf("%q\n%s", got, mustJSON(t, b))
			}
		})
	}
}

// comparedUnit is the comparison of one stored shape with rows, whose places hold no reference.
func comparedUnit(t *testing.T, s storedShape, rows ...waitingRow) (string, comparisonBody) {
	t.Helper()
	return comparedOn(t, machine.TypeWorker, s, rows...)
}

func comparedOn(t *testing.T, kind machine.Type, s storedShape, rows ...waitingRow) (string, comparisonBody) {
	t.Helper()
	m := s.build(t, shapeBase(t, "v1.14", kind))
	b := comparisonBody{Settings: []comparisonSetting{}, Blocked: []comparisonBlocked{}, Compared: new(bool)}
	if err := b.compare(m, "v1.14", rows, waitingItems{}, noReferences); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), b
}

func waiting(id, place, act, pointer, text string) waitingRow {
	return waitingRow{id: id, place: place, act: act, key: places.Key{Pointer: pointer}, text: text}
}

// What the own text no longer says is shown so, also where the value reads the same without it. A list
// that two texts give is put together today, and the own one of the two goes with it.
func TestComparisonSourceGone(t *testing.T) {
	env := "version: v1alpha1\nmachine:\n  env: {A: v}\n"
	raw, b := comparedUnit(t, storedShape{extra: env, fragments: []shapeText{{"cluster", env}}},
		waiting("r", "machine", "unset", "/machine/env/A", ""))
	if line := b.line("", "/machine/env/A"); !strings.HasSuffix(line, "=> place v; from all v | false 1") || !strings.Contains(line, "machine v") {
		t.Errorf("%s\n%s", line, raw)
	}
	rules := "version: v1alpha1\nmachine:\n  udev:\n    rules: [A]\n"
	raw, b = comparedUnit(t, storedShape{extra: rules, fragments: []shapeText{{"cluster", rules}}},
		waiting("r", "machine", "unset", "/machine/udev/rules", ""))
	if line := b.line("", "/machine/udev/rules"); !*b.Compared || !strings.HasSuffix(line, "| true 1") {
		t.Errorf("a list: %s\n%s", line, raw)
	}
}

// A row can leave a whole document out. The text with it holds a delete of the document, which has no
// value: it is compared like any other, and a secret in a document after it stays one.
func TestComparisonDocumentLeftOut(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte("BWSYNTH-wireguard-key-0123456789"))
	shape := storedShape{extra: label("keep", "a") + "---\n" +
		yamlDoc("WireguardConfig", "name: wg0\nprivateKey: "+key+"\nlistenPort: 51820\n")}
	leaveOut := func(place, document string) waitingRow {
		return waitingRow{id: "r", place: place, act: "leave-out", key: places.Key{Document: document}}
	}
	// At the workers the document comes from all machines: a machine's own text would win over them.
	wider := storedShape{extra: yamlDoc("WireguardConfig", "name: wg0\nprivateKey: "+key+"\nlistenPort: 51820\n"),
		fragments: []shapeText{{"cluster", label("keep", "a")}}}
	for place, shape := range map[string]storedShape{"worker": wider, "machine": shape} {
		raw, b := comparedUnit(t, shape, leaveOut(place, "KubeNodeConfig"))
		line := b.line("KubeNodeConfig", "/labels/keep")
		// Nothing of the setting is left: no value, only the leave-out where a side says it.
		want := map[string]string{"worker": "place a; from all a => place (deleted); from role waiting (deleted); beats all a | true 1",
			"machine": "place a; from machine a => none | true 1"}[place]
		if !*b.Compared || line != want {
			t.Errorf("at %s: compared %v %q", place, *b.Compared, line)
		}
		if strings.Contains(raw, key) || !strings.Contains(b.line("WireguardConfig/wg0", "/privateKey"), "(secret)") {
			t.Errorf("at %s, the key: %q", place, b.line("WireguardConfig/wg0", "/privateKey"))
		}
	}
	raw, b := comparedUnit(t, shape, leaveOut("all", "KubeAuditPolicyConfig"))
	if !*b.Compared || len(b.changed()) > 0 || len(b.Blocked) > 0 {
		t.Errorf("a document that is stored nowhere: %s", raw)
	}
}

// The search of a text with waiting changes passes over a delete of a whole document where it stands: a
// secret after it is marked at its own place, also behind empty documents. A delete beside anything else
// stays refused, and so does the delete itself for the search of a stored text.
func TestComparisonDocumentDeleteSearch(t *testing.T) {
	text := func(s string) ingest.Sanitized {
		out, err := ingest.Rebuilt(s, ingest.Declarations{})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	deleted := yamlDoc("KubeNodeConfig", "$patch: delete\n")
	secret := yamlDoc("WireguardConfig", "name: wg0\nprivateKey: c3ludGhldGlj\n")
	for doc, s := range map[int]string{1: deleted + "---\n" + secret, 2: "---\n---\n" + deleted + "---\n" + secret} {
		paths, err := ingest.SecretPathsPastDeletes(text(s))
		elsewhere := func(p ingest.Path) bool { return p.Doc != doc || !slices.Equal(p.Pointer, []string{"privateKey"}) }
		if err != nil || len(paths) == 0 || slices.ContainsFunc(paths, elsewhere) {
			t.Errorf("document %d: %v %v", doc, err, paths)
		}
	}
	// A stored name can be a plain number or date: the delete that an edit writes still names it as
	// text. A binary name is read otherwise than it is written, so its delete stays refused.
	for name, read := range map[string]bool{"123": true, "true": true, "2026-01-01": true, "!!binary YXBw": false} {
		stored := storedAs(t, yamlDoc("UserVolumeConfig", "name: "+name+"\n"))
		keys, err := places.Keys(places.Text{Body: stored})
		if err != nil {
			t.Fatal(err)
		}
		body, _, err := places.Edit(stored, []places.Change{{Act: places.ActLeaveOut, Key: places.Key{Document: keys[0].Document}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ingest.SecretPathsPastDeletes(body); (err == nil) != read {
			t.Errorf("name %s: %v\n%s", name, err, body.Documents())
		}
	}
	if _, err := ingest.SecretPaths(text(deleted)); err == nil {
		t.Error("the search of a stored text reads the delete")
	}
	for name, s := range map[string]string{
		"a member beside it":  yamlDoc("KubeNodeConfig", "$patch: delete\nlabels: {a: b}\n"),
		"a version no string": "apiVersion: 1\nkind: KubeNodeConfig\n$patch: delete\n",
	} {
		if _, err := ingest.SecretPathsPastDeletes(text(s)); err == nil {
			t.Errorf("%s: read", name)
		}
	}
}

// A stored text that starts with empty documents keeps its password hidden where a row leaves it out.
func TestComparisonSecretBehindEmptyDocuments(t *testing.T) {
	const password = "BWSYNTH-behind"
	const pointer = "/machine/registries/config/reg.example.test/auth/password"
	text := "---\n---\n" + yamlDoc("HostnameConfig", "$patch: delete\n") +
		"---\nversion: v1alpha1\nmachine:\n  registries: {config: {reg.example.test: {auth: {password: " + password + "}}}}\n"
	raw, b := comparedUnit(t, storedShape{fragments: []shapeText{{"cluster", text}}}, waiting("r", "worker", "leave-out", pointer, ""))
	if !*b.Compared || strings.Contains(raw, password) || !strings.Contains(b.line("", pointer), "(secret)") {
		t.Errorf("compared %v %q", *b.Compared, b.line("", pointer))
	}
}

// A null of a library text gives no setting, so a leave-out of its block meets none there.
func TestComparisonLibraryNull(t *testing.T) {
	m := storedShape{fragments: []shapeText{{"cluster", yamlDoc("KubeNodeConfig", "labels: {keep: a, gone: null}\n")}}}.
		build(t, shapeBase(t, "v1.14", machine.TypeWorker))
	b := comparisonBody{Settings: []comparisonSetting{}}
	row := waitingRow{id: "r", place: "worker", act: "leave-out", key: places.Key{Document: "KubeNodeConfig", Pointer: "/labels"}}
	if err := b.touched(m, []waitingRow{row}); err != nil {
		t.Fatal(err)
	}
	if len(b.Settings) != 1 || b.Settings[0].Pointer != "/labels/keep" {
		t.Errorf("%+v", b.Settings)
	}
}

// A row that stands at, around or inside a setting that today's order still decides is compared, save
// where one text gives a value there and another a block. A row beside it is compared also then (§3.7).
// TestComparisonOrderRules and TestComparisonNested read what the answers say.
func TestComparisonTodaysOrder(t *testing.T) {
	const x = "/machine/kubelet/extraConfig/X"
	kubelet := func(v string) string {
		return "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: " + v + "}}\n"
	}
	two := func(a, b string) []shapeText { return []shapeText{{"role", kubelet(a)}, {"role", kubelet(b)}} }
	cases := map[string]struct {
		fragments []shapeText
		rows      []waitingRow
	}{
		"a leave-out inside what a later text gives": {append([]shapeText{{"cluster", kubelet("{child: old}")}}, two("{$patch: delete}", "second")...),
			[]waitingRow{waiting("r", "machine", "leave-out", x+"/child", "")}},
		"an empty block over a child that two texts give": {two("{child: old}", "{child: other}"),
			[]waitingRow{waiting("r", "all", "set", x, "{}")}},
		"two leave-outs over an uncovered pair": {append([]shapeText{{"cluster", kubelet("{child: old}")}, {"cluster", kubelet("{$patch: delete}")}},
			two("first", "second")...),
			[]waitingRow{waiting("cause", "worker", "leave-out", x+"/child", ""), waiting("other", "machine", "leave-out", x+"/unused", "")}},
	}
	for _, pair := range [][2]string{{"first", "second"}, {"[first]", "[second]"}, {"first", "{$patch: delete}"}, {"{}", "{$patch: delete}"}} {
		for _, below := range []string{"", "/child", "/child/deeper"} {
			cases[fmt.Sprint(pair, below)] = struct {
				fragments []shapeText
				rows      []waitingRow
			}{two(pair[0], pair[1]), []waitingRow{waiting("r", "worker", "leave-out", x+below, "")}}
		}
	}
	// Here a text gives a value where another gives settings inside it.
	clashing := map[string]string{"a leave-out inside what a later text gives": "todays-order",
		"two leave-outs over an uncovered pair": "todays-order"}
	for name, c := range cases {
		raw, b := comparedUnit(t, storedShape{fragments: c.fragments}, c.rows...)
		if b.Reason != clashing[name] || *b.Compared != (clashing[name] == "") || len(b.Settings) == 0 {
			t.Errorf("%s: %s", name, raw)
		}
		raw, b = comparedUnit(t, storedShape{fragments: c.fragments}, waiting("beside", "machine", "set", "/machine/env/A", "v"))
		if !*b.Compared || !slices.Equal(b.changed(), []string{" /machine/env/A"}) {
			t.Errorf("%s, a row beside: %s", name, raw)
		}
	}
}

// A block that today's order decides, one text deleting it and others setting inside it, stands around
// its settings: a row inside it and beside those takes nothing of it away.
func TestComparisonTodaysOrderAround(t *testing.T) {
	const x = "/machine/kubelet/extraConfig/X"
	kubelet := func(v string) shapeText {
		return shapeText{"role", "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: " + v + "}}\n"}
	}
	raw, b := comparedUnit(t, storedShape{fragments: []shapeText{kubelet("{child: first}"), kubelet("{$patch: delete}"), kubelet("{child: second}")}},
		waiting("r", "machine", "leave-out", x+"/other", ""))
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == x+"/child" })
	if !*b.Compared || len(b.Blocked) != 0 || len(b.changed()) != 0 || i < 0 || b.Settings[i].Would.DecidedBy != "order" {
		t.Errorf("%s", raw)
	}
}

// A value against a block is not compared, also where one text holds the document twice. The answer
// lists what today's order decides and a row meets, and the setting where the two stand, each with the
// stored value and the rows.
func TestComparisonClashListed(t *testing.T) {
	const doc, x = "KubeAuditPolicyConfig", "/configuration/X"
	audit := func(v string) string { return yamlDoc(doc, "configuration: {X: "+v+"}\n") }
	block := shapeText{"role", audit("{child: c}")}
	for name, c := range map[string]struct {
		shape        storedShape
		act, pointer string
		want         []string
	}{
		"a value and a block": {storedShape{fragments: []shapeText{{"role", audit("b")}, block}}, "leave-out", x + "/child",
			[]string{x + " - [r]", x + "/child c [r]"}},
		"two values in a document held twice": {storedShape{fragments: []shapeText{{"role", audit("a") + "---\n" + audit("b")}, block}},
			"leave-out", x + "/child", []string{x + " - [r]", x + "/child c [r]"}},
		"a value that the same text deletes": {storedShape{fragments: []shapeText{{"role", audit("a") + "---\n" + audit("{$patch: delete}")}, block}},
			"leave-out", x + "/child", []string{x + " - [r]", x + "/child c [r]"}},
		"a value and a block in one text": {storedShape{fragments: []shapeText{{"role", audit("a") + "---\n" + audit("{child: d}")}, {"role", audit("b")}}},
			"leave-out", x + "/child", []string{x + " b [r]"}},
		"a row beside what the order decides": {storedShape{extra: audit("{anchor: own}"), fragments: []shapeText{{"machine", audit("scalar")},
			{"role", audit("{anchor: own, child: a}")}, {"role", audit("{anchor: own, child: b}")}}}, "leave-out", x + "/other",
			[]string{x + " - [r]"}},
	} {
		raw, b := comparedOn(t, machine.TypeControlPlane, c.shape,
			waitingRow{id: "r", place: "machine", act: c.act, key: places.Key{Document: doc, Pointer: c.pointer}})
		var got []string
		for _, s := range b.Settings {
			if s.Document != doc {
				continue
			}
			value := "-"
			if s.Stored != nil && s.Stored.Value != nil {
				value = *s.Stored.Value
			}
			got = append(got, fmt.Sprint(s.Pointer, " ", value, " ", s.Changes))
		}
		if b.Reason != "todays-order" || !slices.Equal(got, c.want) {
			t.Errorf("%s: %q %q, want %q (%d bytes)", name, b.Reason, got, c.want, len(raw))
		}
	}
}

// A block that a row names is listed, also where it holds settings and nothing of it changes (§3.7).
func TestComparisonNamedBlock(t *testing.T) {
	const x = "/machine/kubelet/extraConfig/X"
	kubelet := "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: {child: old}}}\n"
	raw, b := comparedUnit(t, storedShape{extra: kubelet, fragments: []shapeText{{"cluster", kubelet}}},
		waiting("r", "machine", "unset", x, ""))
	if line := b.line("", x); line != "none => none | false 1" {
		t.Errorf("%q\n%s", line, raw)
	}
}

// A setting left out inside a value takes nothing away, also not the value.
func TestComparisonLeftOutInsideAValue(t *testing.T) {
	mine := "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: mine}}\n"
	raw, b := comparedUnit(t, storedShape{extra: mine, fragments: []shapeText{{"cluster", mine}}},
		waiting("r", "all", "leave-out", "/machine/kubelet/extraConfig/X/child", ""))
	if line := b.line("", "/machine/kubelet/extraConfig/X"); !*b.Compared || !strings.HasSuffix(line, "| false 1") || len(b.changed()) != 0 {
		t.Errorf("%s\n%s", line, raw)
	}
}

// A number where Talos takes a text is written as one, by a row or by a fragment.
func TestComparisonSpelledByTalos(t *testing.T) {
	stored := storedShape{fragments: []shapeText{{"cluster", "version: v1alpha1\nmachine:\n  env: {B: 123}\n"}}}
	raw, b := comparedUnit(t, stored, waiting("r", "machine", "set", "/machine/env/A", "123"))
	if !*b.Compared || !slices.Equal(b.changed(), []string{" /machine/env/A"}) {
		t.Errorf("a row: %s", raw)
	}
	raw, b = comparedUnit(t, stored, waiting("r", "machine", "set", "/machine/env/B", "123"))
	if !*b.Compared || len(b.changed()) != 0 {
		t.Errorf("a fragment: %s", raw)
	}
	// Many at once, of a fragment and of rows.
	var rows []waitingRow
	var want []string
	numbers := "version: v1alpha1\nmachine:\n  env:\n"
	for i := range 20 {
		numbers += fmt.Sprintf("    B%02d: %d\n", i, i)
		rows = append(rows, waiting(fmt.Sprint(i), "machine", "set", fmt.Sprintf("/machine/env/A%02d", i), fmt.Sprint(i)))
		want = append(want, fmt.Sprintf(" /machine/env/A%02d", i))
	}
	raw, b = comparedUnit(t, storedShape{fragments: []shapeText{{"cluster", numbers}}}, rows...)
	if !*b.Compared || !slices.Equal(b.changed(), want) {
		t.Errorf("many: %s", raw)
	}
}

// What cannot be saved names the first row whose own value or leave-out takes part, and none where no row
// does: its setting then lists the rows that stand there.
func TestComparisonBlamedRow(t *testing.T) {
	list := func(name string) string { return "version: v1alpha1\nmachine:\n  certSANs: [" + name + "]\n" }
	env := func(v string) string { return "version: v1alpha1\nmachine:\n  env: {A: " + v + "}\n" }
	const x = "/machine/kubelet/extraConfig/X"
	kubeletX := func(v string) string {
		return "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: " + v + "}}\n"
	}
	for _, c := range []struct {
		name  string
		shape storedShape
		rows  []waitingRow
		want  []string
	}{
		{"beside a row that does not fit", storedShape{extra: list("a.example")},
			[]waitingRow{waiting("unfit", "all", "set", "/machine/certSANs", "[&x c.example, *x]"),
				waiting("takes", "worker", "set", "/machine/certSANs", "[c.example]")},
			[]string{blockedDoesNotFit + " unfit", blockedPlace + " takes"}},
		{"the first of two that take part", storedShape{extra: list("a.example")},
			[]waitingRow{waiting("second", "machine", "set", "/machine/certSANs", "[c.example]"),
				waiting("first", "all", "set", "/machine/certSANs", "[b.example]")},
			[]string{blockedPlace + " first"}},
		{"not a sibling that leaves out", storedShape{fragments: []shapeText{{"site", kubeletX("old")}}},
			[]waitingRow{waiting("sibling", "all", "leave-out", x+"/unused", ""), waiting("child", "worker", "set", x+"/child", "new")},
			[]string{blockedPlace + " child"}},
		{"not a leave-out that lost", storedShape{fragments: []shapeText{{"cluster", kubeletX("old")}}},
			[]waitingRow{waiting("leave", "all", "leave-out", x+"/child", ""), waiting("child", "worker", "set", x+"/child", "new")},
			[]string{blockedPlace + " child"}},
		{"a removed value", storedShape{extra: env("y"), fragments: []shapeText{{"cluster", env("x")}, {"cluster", env("y")}}},
			[]waitingRow{waiting("other", "machine", "set", "/machine/env/B", "b"), waiting("removes", "machine", "unset", "/machine/env/A", "")},
			[]string{blockedPlace + " "}},
		{"a removed value, beside a weaker one", storedShape{extra: env("y"), fragments: []shapeText{{"role", env("x")}, {"role", env("y")}}},
			[]waitingRow{waiting("wider", "all", "set", "/machine/env/A", "z"), waiting("removes", "machine", "unset", "/machine/env/A", "")},
			[]string{blockedPlace + " "}},
	} {
		raw, b := comparedUnit(t, c.shape, c.rows...)
		var got []string
		for _, x := range b.Blocked {
			got = append(got, x.Kind+" "+x.Change)
			if x.Kind == blockedPlace && !slices.ContainsFunc(b.Settings, func(s comparisonSetting) bool {
				return s.configurationKey == x.Settings[0] && len(s.Changes) > 0
			}) {
				t.Errorf("%s: %v lists no row\n%s", c.name, x.Settings, raw)
			}
		}
		slices.Sort(got)
		if !*b.Compared || !slices.Equal(got, c.want) {
			t.Errorf("%s: blocked %q; want %q\n%s", c.name, got, c.want, raw)
		}
	}
}

// A value that Talos writes as the stored one is no change, and one that it does not write at all, as
// an empty text, does not keep the machine from being compared.
func TestComparisonWrittenByTalos(t *testing.T) {
	const host = "version: v1alpha1\nmachine:\n  network: {hostname: \"\"}\n"
	raw, b := comparedUnit(t, storedShape{fragments: []shapeText{{"cluster", "version: v1alpha1\nmachine:\n  env: {B: 123}\n"}}},
		waiting("quoted", "machine", "set", "/machine/env/B", `"123"`))
	if !*b.Compared || len(b.changed()) != 0 {
		t.Errorf("quoted number: %s", raw)
	}
	raw, b = comparedUnit(t, storedShape{fragments: []shapeText{{"cluster", host}}})
	if !*b.Compared {
		t.Errorf("stored empty text: %s", raw)
	}
	raw, b = comparedUnit(t, storedShape{}, waiting("image", "machine", "set", "/machine/kubelet/image", `""`),
		waiting("labels", "machine", "set", "/machine/nodeLabels", "{}"))
	if !*b.Compared || len(b.Blocked) != 0 {
		t.Errorf("empty values of rows: %s", raw)
	}
}

// Talos writes some settings as an empty text where no text gives them: the machine is compared, the
// setting reads as one that nothing stands at or that is left out, and nothing and that text are the same.
func TestComparisonEmptyText(t *testing.T) {
	entry := func(b comparisonBody, doc, pointer string) (comparisonSetting, bool) {
		i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Document == doc && s.Pointer == pointer })
		if i < 0 {
			return comparisonSetting{}, false
		}
		return b.Settings[i], true
	}
	gone := func(name string, s storedShape, doc, pointer, act, place string) {
		t.Helper()
		row := waiting("r", place, act, pointer, "")
		row.key.Document = doc
		raw, b := comparedUnit(t, s, row)
		x, ok := entry(b, doc, pointer)
		if !*b.Compared || !ok || x.Stored == nil || x.Stored.Value == nil || *x.Stored.Value == `""` ||
			x.Would != nil && (!x.Would.Deleted || x.Would.Value != nil) || !*x.Changed {
			t.Errorf("%s: %s %s", name, act, raw)
		}
	}
	for _, s := range [][2]string{{"KubeletConfig", "/image"}, {"KubeNetworkConfig", "/dnsDomain"}, {"KubeClusterConfig", "/clusterName"}} {
		for _, act := range []string{"unset", "leave-out"} {
			gone(s[0], storedShape{}, s[0], s[1], act, "machine")
		}
	}
	const domain = "/cluster/network/dnsDomain"
	old := func(body string) storedShape {
		return storedShape{fragments: []shapeText{{"cluster", "version: v1alpha1\ncluster:\n  network: {" + body + "}\n"}}}
	}
	for _, place := range []string{"all", "machine"} {
		gone("an old form at "+place, old("dnsDomain: example.test"), "", domain, "leave-out", place)
	}

	raw, b := comparedUnit(t, storedShape{}, waiting("subnets", "all", "set", "/cluster/network/podSubnets", "[10.9.0.0/16]"),
		waiting("domain", "all", "leave-out", domain, ""))
	if x, ok := entry(b, "", domain); !*b.Compared || !ok || *x.Changed {
		t.Errorf("nothing stood: %s", raw)
	}
	raw, b = comparedUnit(t, old("podSubnets: [10.9.0.0/16]"))
	if x, ok := entry(b, "", "/cluster/network/podSubnets"); !*b.Compared || !ok || *x.Changed {
		t.Errorf("an old form beside the newer document: %s", raw)
	}
	// An empty text that a row types is a value like another.
	raw, b = comparedUnit(t, storedShape{}, waiting("env", "machine", "set", "/machine/env/BW_EMPTY", `""`))
	if x, ok := entry(b, "", "/machine/env/BW_EMPTY"); !*b.Compared || !ok || x.Would == nil || x.Would.Value == nil || !*x.Changed {
		t.Errorf("a typed empty text: %s", raw)
	}
}

// A text stored over a bound is never a server error. Where it counts for the place of a row alone the
// rows cannot be saved; where it counts for the machine nothing is compared (§3.1.2).
func TestComparisonOverBound(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	author := e.human("h-author")
	want := []string{e.row("all", "set", "", "/machine/env/BW_A", "v"), e.row("all", "set", "", "/machine/env/BW_B", "v")}
	others := placeEnv{buildEnv: e.buildEnv, names: map[string]string{}}
	big := others.text("other", "site", "version: v1alpha1\nmachine:\n  env: {BW_C: c}\n")
	others.joins("other", "worker", false, "site/other")
	overwrite(t, e.buildEnv, "fragment_revision", big, oversized())
	raw, b := e.compare(author)
	var got []string
	for _, x := range b.Blocked {
		if x.Kind == blockedDoesNotFit {
			got = append(got, x.Change)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if b.Compared == nil || !*b.Compared || !slices.Equal(got, want) {
		t.Errorf("over the bound elsewhere: %s", raw)
	}

	var own string // the revision of the machine's fragment
	if err := e.db.QueryRow(`SELECT head_revision_id FROM fragment WHERE name = 'network'`).Scan(&own); err != nil {
		t.Fatal(err)
	}
	overwrite(t, e.buildEnv, "fragment_revision", own, oversized())
	raw, b = e.compare(author)
	if b.Compared == nil || *b.Compared || b.Reason != unreadText || b.Unreadable != unreadableStored {
		t.Errorf("over the bound here: %.600s", raw)
	}
	noneOf(t, raw, overMarker)
	raw, b = e.compare(e.human("h-viewer"))
	if !b.Withheld || len(b.Settings) != 2 {
		t.Errorf("a viewer over the bound: %.600s", raw)
	}
	noneOf(t, raw, overMarker)
}

// Each line of a deep setting carries its indentation, so a short row can write out very long: the
// text with the rows in it is held to a length before it is read again.
func TestComparisonGrown(t *testing.T) {
	var rows []waitingRow // each writes out to about 1 MiB
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		rows = append(rows, waiting(name, "all", "set", "/machine/kubelet/extraConfig/"+name+deep(60), strings.Repeat("- a\n", 8<<10)))
	}
	if _, b := comparedUnit(t, storedShape{}, rows[:1]...); !*b.Compared {
		t.Errorf("under the bound: %s", b.Reason)
	}
	_, b := comparedUnit(t, storedShape{}, rows...)
	if *b.Compared || b.Reason != unreadLarge || b.Unreadable != unreadableChanges || len(b.Settings)+len(b.Blocked) != 0 {
		t.Errorf("over the bound: %v %q %q %d", *b.Compared, b.Reason, b.Unreadable, len(b.Settings))
	}
}

// An empty block beside the settings that other texts give inside it takes none of them away.
func TestComparisonEmptyBlock(t *testing.T) {
	m := storedShape{extra: label("tier", "mine"), fragments: []shapeText{{"cluster", yamlDoc("KubeNodeConfig", "labels: {}\n")}}}
	raw, b := comparedUnit(t, m, waitingRow{id: "r", place: "all", act: "set", key: places.Key{Document: "KubeNodeConfig", Pointer: "/labels"}, text: "{}"})
	// The block is shown as the configuration read shows it for the stored texts, and nothing changes.
	const block = "place {}; from all {} => place {}; from all waiting {}; same all {} | false 1"
	if !*b.Compared || len(b.changed()) != 0 || b.line("KubeNodeConfig", "/labels") != block {
		t.Errorf("%s\n%s", b.line("KubeNodeConfig", "/labels"), raw)
	}
}

// memberNames is the names of the members of a JSON object.
func memberNames(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return strings.Join(slices.Sorted(maps.Keys(m)), " ")
}

// Who is answered with values, by the readers of the configuration route. Another is answered with the
// rows and the settings that they touch, by the names of the members and no more.
func TestComparisonReaders(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	elsewhere := e.createCluster(e.api, e.human("h-importer"), "k-cluster-b-0123456789")
	e.grant("h-viewer", auth.Author, elsewhere)
	e.row("", "set", "", "/machine/env/BW_OWN", "typed")
	const (
		full     = "blocked changes compared machine refused release settings warnings"
		withheld = "changes machine release settings withheld"
	)
	expect := func(when string, want map[string]string) {
		t.Helper()
		for _, name := range slices.Sorted(maps.Keys(want)) {
			token := e.robot
			if name != "service" {
				token = e.human(name)
			}
			raw, _ := e.compare(token)
			var answer struct{ Settings []json.RawMessage }
			if err := json.Unmarshal([]byte(raw), &answer); err != nil {
				t.Fatal(err)
			}
			if got := memberNames(t, []byte(raw)); got != want[name] || (want[name] == withheld) != (len(answer.Settings) == 1) {
				t.Errorf("%s, %s: %q %d", when, name, got, len(answer.Settings))
			} else if want[name] == withheld && memberNames(t, answer.Settings[0]) != "changes document pointer" {
				t.Errorf("%s, %s: %s", when, name, answer.Settings[0])
			}
		}
	}
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER USER`)
	mustExec(t, e.db, `UPDATE import_base_revision SET author = $2 WHERE id = $1`, e.ibr, e.principalOf("h-importer"))
	expect("read from the machine", map[string]string{"h-viewer": withheld, "h-author": full, "h-approver": full, "service": withheld})
	mustExec(t, e.db, `UPDATE staging_claim SET mode = 'encrypted', source = 'document', review = 'continued', continued_by = $2
		WHERE id = (SELECT ingestion FROM operation WHERE result ->> 'importBaseRevision' = $1)`, e.ibr, e.principalOf("h-importer"))
	expect("a file", map[string]string{"h-importer": full, "h-author": withheld, "h-approver": withheld})
	e.hide(e.ibr)
	expect("a hidden file", map[string]string{"h-importer": full, "h-author": withheld, "h-viewer": withheld, "h-approver": withheld, "service": withheld})
}

// What today's composition refuses of the machine's library is told as the configuration read tells it.
func TestComparisonRefused(t *testing.T) {
	e := comparisonEnv{configurationEnv{newConfigurationEnv(t, generatedConfig(t, "1.37.1"), label("tier", "a"), "").buildEnv}}
	e.readableBase(e.ibr)
	mustExec(t, e.db, `UPDATE assignment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE machine = $1`, e.machine,
		e.publishEnv.assignmentRevision([]string{"gone-set"}, "role/network", "site/gone"))
	author := e.human("h-author")
	_, b := e.compare(author)
	want := e.read(author).Refused
	if len(want) == 0 || !reflect.DeepEqual(b.Refused, want) {
		t.Errorf("refused %+v; want %+v", b.Refused, want)
	}
}

// Talos's own validation of the whole refuses nothing here: it is a publication's.
func TestComparisonNoValidation(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	e.row("all", "set", "", "/cluster/network/dnsDomain", "not a domain")
	raw, b := e.compare(e.human("h-author"))
	if !*b.Compared || len(b.Blocked) != 0 || memberNames(t, []byte(raw)) != "blocked changes compared machine refused release settings warnings" {
		t.Errorf("%q %v %v", memberNames(t, []byte(raw)), *b.Compared, b.Blocked)
	}
}

// A row at a wider place is judged over every machine that the write reads: a text attached to another
// machine since can hold a secret at its setting.
func TestComparisonSecretElsewhere(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	author := e.human("h-author")
	change := e.row("all", "set", "", "/machine/env/BW_OTHER", "v")
	if raw, b := e.compare(author); b.Compared == nil || !*b.Compared || len(b.Blocked) != 0 {
		t.Fatalf("the control: %s", raw)
	}
	others := placeEnv{buildEnv: e.buildEnv, names: map[string]string{}}
	others.text("other", "site", "version: v1alpha1\nmachine:\n  env:\n    BW_OTHER: BWSYNTH-elsewhere\n",
		ingest.Path{Pointer: []string{"machine", "env", "BW_OTHER"}})
	others.joins("other", "worker", false, "site/other")
	if raw, b := e.compare(author); len(b.Blocked) != 1 || b.Blocked[0].Kind != blockedDoesNotFit || b.Blocked[0].Change != change {
		t.Errorf("%s", raw)
	}
}

// A finished text read again has to say every value of the result and no more: an empty list, block
// or text that Talos writes beside them is no value.
func TestComparisonReadBack(t *testing.T) {
	const gone = "version: v1alpha1\nmachine:\n  env:\n    A: a\n    B:\n      $patch: delete\n"
	read := func(text string) places.Result {
		t.Helper()
		body, err := ingest.Stored(text, ingest.Declarations{})
		if err != nil {
			t.Fatal(err)
		}
		r, err := places.Decide(places.Machine{}, nil, []places.Text{{Body: body}})
		if err != nil {
			t.Fatal(err)
		}
		return r.Lift()
	}
	for name, c := range map[string]struct {
		would, now string
		want       bool
	}{
		"the same":                      {gone, "version: v1alpha1\nmachine:\n  env:\n    A: a\n", true},
		"an empty list and block added": {gone, "version: v1alpha1\nmachine:\n  env:\n    A: a\n  certSANs: []\n  sysctls: {}\n", true},
		"a value where it is left out":  {gone, "version: v1alpha1\nmachine:\n  env:\n    A: a\n    B: b\n", false},
		"a block where it is left out":  {gone, "version: v1alpha1\nmachine:\n  env:\n    A: a\n    B:\n      C: c\n", false},
		"a value that it does not name": {gone, "version: v1alpha1\nmachine:\n  env:\n    A: a\n    C: c\n", false},
		"a list that it does not name":  {gone, "version: v1alpha1\nmachine:\n  env:\n    A: a\n  certSANs: [c]\n", false},
		"an empty text added":           {gone, "version: v1alpha1\nmachine:\n  env:\n    A: a\n    C: \"\"\n", true},
		"an empty text where left out":  {gone, "version: v1alpha1\nmachine:\n  env:\n    A: a\n    B: \"\"\n", true},
		"an empty text for a value":     {gone, "version: v1alpha1\nmachine:\n  env:\n    A: \"\"\n", false},
		"another value":                 {gone, "version: v1alpha1\nmachine:\n  env:\n    A: c\n", false},
		"a value that is missing":       {gone, "version: v1alpha1\nmachine:\n  env: {}\n", false},
	} {
		if got := gives(read(c.would), read(c.now), func(map[places.Key]bool) map[places.Key]places.Side { return nil }); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Above the bound nothing is compared; only the rows that reach the machine count.
func TestComparisonBound(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	author := e.human("h-author")
	value := strings.Repeat("v", 64<<10)
	for i := range maxComparedText / len(value) {
		e.row("", "set", "", fmt.Sprintf("/machine/env/BW_%d", i), value)
	}
	e.row("controlplane", "set", "", "/machine/env/BW_CP", value)
	_, b := e.compare(author)
	if b.Compared == nil || !*b.Compared || len(b.Settings) == 0 {
		t.Fatalf("at the bound: compared %v, reason %q", b.Compared, b.Reason)
	}
	e.row("", "set", "", "/machine/env/BW_LAST", "v")
	raw, b := e.compare(author)
	if b.Compared == nil || *b.Compared || b.Reason != unreadLarge || b.Unreadable != unreadableChanges || len(b.Settings) != 0 ||
		len(b.Changes) != maxComparedText/len(value)+1 || b.Release == nil || strings.Contains(raw, "vvvv") {
		t.Errorf("over the bound: %.600s", raw)
	}
	if _, b := e.compare(e.human("h-viewer")); !b.Withheld || len(b.Settings) == 0 || b.Reason != "" {
		t.Errorf("a viewer over the bound: %+v", b.Reason)
	}
}

// The same rows give the same comparison, in whatever order they were written.
func TestComparisonOrder(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	author := e.human("h-author")
	rows := [][]string{
		{"", "set", "", "/machine/env/BW_A", "one"},
		{"", "set", "", "/machine/env/BW_B", "two"},
		{"all", "set", "", "/machine/env/BW_A", "three"},
		{"worker", "leave-out", comparedTier, "/labels/gone", ""},
	}
	var got [2]string
	for i := range got {
		e.empty()
		of := map[string]string{} // a row's identifier, by what it changes
		for _, r := range rows {
			of[e.row(r[0], r[1], r[2], r[3], r[4])] = r[0] + " " + r[3]
		}
		raw, b := e.compare(author)
		if b.Compared == nil || !*b.Compared || b.line("", "/machine/env/BW_B") != "none => place two; from machine waiting two | true 1" {
			t.Fatalf("not compared: %s", raw)
		}
		b.Changes = nil
		for j := range b.Settings {
			for n, change := range b.Settings[j].Changes {
				b.Settings[j].Changes[n] = of[change]
			}
			slices.Sort(b.Settings[j].Changes)
		}
		out, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		got[i] = string(out)
		slices.Reverse(rows)
	}
	if got[0] != got[1] {
		t.Errorf("%s\n%s", got[0], got[1])
	}
}

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/machine"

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
		e.row("", "set", "", "/machine/env/BW_ALIAS", "[&x "+sentinel+", *x]"), // stored before an alias was refused
		e.row("", "set", "", "/machine"+strings.Repeat("/a", 64), sentinel),    // and before a pointer had a bound
		e.row("all", "set", "", "/machine/nosuch", sentinel),
		e.row("worker", "set", "", "/machine/time/disabled", sentinel),
		e.row("", "set", "", "/machine/env/BW_OWN/deeper", sentinel),
		e.row("", "set", "", "/machine/token", sentinel), // a secret stands there
		e.row("all", "unset", "", "/machine/token", ""),
	}
	good := e.row("", "set", "", "/machine/env/BW_GOOD", "fine")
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
	if !slices.Equal(got, unfit) || len(b.Changes) != len(unfit)+1 {
		t.Errorf("blocked %v; want %v\n%s", got, unfit, raw)
	}
	if line := b.line("", "/machine/env/BW_GOOD"); line != "none => place fine; from machine waiting fine | true 1" {
		t.Errorf("the row %s: %s", good, line)
	}
	if strings.Contains(raw, sentinel) {
		t.Errorf("a value that was not applied is shown: %s", raw)
	}
}

// What the rules of places refuse of the result cannot be saved, also where the typed value is the
// one that the text holds already (§6.4).
func TestComparisonUndecided(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	author := e.human("h-author")
	for name, text := range map[string]string{"another list": "[c.example]", "the list it has": "[a.example]"} {
		e.empty()
		change := e.row("", "set", "", "/machine/certSANs", text)
		raw, b := e.compare(author)
		if len(b.Blocked) != 1 || b.Blocked[0].Kind != blockedPlace || b.Blocked[0].Change != change || b.Blocked[0].Message == "" {
			t.Errorf("%s: blocked %+v", name, b.Blocked)
		}
		if line := b.line("", "/machine/certSANs"); !strings.Contains(line, " => undecided -") || !strings.Contains(line, "sides machine waiting") ||
			!strings.HasSuffix(line, "| true 1") {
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
	if b.Compared == nil || *b.Compared || b.Reason != noBase || b.Release != nil || len(b.Settings) != 0 {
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

// No publication reads a waiting row.
func TestComparisonNoPublicationReadsARow(t *testing.T) {
	e := comparisonEnv{configurationEnv{newBuildEnv(t)}}
	build := func() [32]byte {
		u, ref := e.build()
		if ref != nil || len(u.machines) != 1 {
			t.Fatalf("%v %d", ref, len(u.machines))
		}
		return u.machines[0].configuration
	}
	before := build()
	e.row("", "set", "", "/machine/env/BW_NEW", "typed")
	e.row("all", "leave-out", "", "/machine/certSANs", "")
	if build() != before {
		t.Error("a release holds a waiting change")
	}
	e.fragment("network", "site", label("tier", "drafted"))
	if build() == before {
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
	if err := b.compare(m, "v1.14", rows, noReferences); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil || !*b.Compared || strings.Contains(string(raw), plain) {
		t.Errorf("%v %s", err, raw)
	}
}

// A finished text read again has to say every value of the result and no more: an empty list or
// block that Talos writes beside them is no value.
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
		"another value":                 {gone, "version: v1alpha1\nmachine:\n  env:\n    A: c\n", false},
		"a value that is missing":       {gone, "version: v1alpha1\nmachine:\n  env: {}\n", false},
	} {
		if got := gives(read(c.would), read(c.now), func(places.Key) (places.Side, bool) { return places.Side{}, false }); got != c.want {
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
		{"", "set", "", "/machine/env/BW_A", "1"},
		{"", "set", "", "/machine/env/BW_B", "2"},
		{"all", "set", "", "/machine/env/BW_A", "3"},
		{"worker", "leave-out", comparedTier, "/labels/tier", ""},
	}
	var got [2]string
	for i := range got {
		e.empty()
		for _, r := range rows {
			e.row(r[0], r[1], r[2], r[3], r[4])
		}
		_, b := e.compare(author)
		b.Changes = nil
		for j := range b.Settings {
			b.Settings[j].Changes = nil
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

package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/machine"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/provider"
)

// refText is a fragment of a shape and what it declares.
type refText struct {
	text     string
	declared ingest.Declarations
}

func declares(name string, kind provider.Kind, embedded ...ingest.Embedded) ingest.Declarations {
	return ingest.Declarations{References: map[string]ingest.Reference{name: {Kind: kind, Version: 1}}, Embedded: embedded}
}

// comparedDetached compares a worker whose fragments are fragments, with rows and with one row that detaches
// those at detached.
func comparedDetached(t *testing.T, own string, fragments []refText, detached []int, rows ...waitingRow) (string, comparisonBody) {
	t.Helper()
	return comparedItem(t, own, fragments, detached, "", false, rows...)
}

// comparedItem is comparedDetached, and where newer is a text, the row attaches it as the new version of the
// one fragment at detached, at the place of the machine's role where moved.
func comparedItem(t *testing.T, own string, fragments []refText, detached []int, newer string, moved bool, rows ...waitingRow) (string, comparisonBody) {
	t.Helper()
	shape := storedShape{extra: own}
	for _, f := range fragments {
		shape.fragments = append(shape.fragments, shapeText{"cluster", f.text})
	}
	m := shape.build(t, shapeBase(t, "v1.15", machine.TypeWorker))
	for i, f := range fragments {
		s := m.sources[m.fragments[i]]
		s.declarations, s.generations = f.declared, map[string]string{}
		for name := range f.declared.References {
			s.generations[name] = "generation-" + name
		}
		m.sources[m.fragments[i]] = s
	}
	items := waitingItems{heads: map[string]itemHead{}, attach: map[string][]placedText{}, gone: map[string]bool{}, composed: m.fragments}
	if len(detached) > 0 {
		_, texts, err := storedTexts(m)
		if err != nil {
			t.Fatal(err)
		}
		r := waitingRow{id: "item", place: "all", act: "detach", fragment: "f"}
		for _, i := range detached {
			r.keys = append(r.keys, namesOf(texts[i+1])...)
			items.gone[m.fragments[i]] = true
		}
		if newer != "" {
			i := detached[0]
			n, err := revisionText("new", storedSource{name: m.sources[m.fragments[i]].name, layer: "cluster", document: newer})
			if err != nil {
				t.Fatal(err)
			}
			n.At = texts[i+1].At
			if moved {
				n.At, n.layer = places.Place{Kind: places.Role, Name: m.role}, "role"
			}
			items.composed = slices.Clone(m.fragments)
			items.composed[i] = "new"
			r.act, r.itemRevision = "attach", "new"
			r.keys = append(r.keys, namesOf(n)...)
			items.attach[r.id] = []placedText{n}
		}
		r.index()
		rows = append(rows, r)
		items.rows = []*waitingRow{&rows[len(rows)-1]}
	}
	b := comparisonBody{Settings: []comparisonSetting{}, Blocked: []comparisonBlocked{}, Compared: new(bool)}
	if err := b.compare(m, "v1.15", rows, items, noReferences); err != nil {
		t.Fatal(err)
	}
	return mustJSON(t, b), b
}

// Where the stored texts cannot be read and what a waiting detach leaves of them can, the machine shows
// what it would get, without what changes (persistence-api.md §3.8, "A machine that cannot be compared").
func TestComparisonStoredUnread(t *testing.T) {
	env := refText{"version: v1alpha1\nmachine:\n  env:\n    BW_S: !bwref b\n", declares("b", provider.KindString)}
	typed := waiting("r", "machine", "set", "/machine/env/BW_X", "v")
	const embedded = "|\n      token: !bwref a\n      x: &v hello\n      y: *v"
	for _, c := range []struct {
		name, own string
		fragments []refText
		detached  int
		reason    string
		secret    string // the setting of a secret that stays, as "document pointer"
	}{
		{"a document that one fragment deletes and the next one gives again", label("tier", "a") + "---\n" + times("[a.example.test]"),
			[]refText{{text: yamlDoc("KubeNodeConfig", "$patch: delete\n")}, {text: label("tier", "a")}}, 0, unreadText, ""},
		{"today's order and the places differ", "",
			[]refText{env, {probe("/a", embedded), declares("a", provider.KindString, ingest.Embedded{Path: "doc[0]/configFiles/0/content", Format: "yaml"})},
				{text: probe("/b", "y")}}, 2, unreadDifferent, " /machine/env/BW_S"},
		{"a secret that is no text", "",
			[]refText{env, {yamlDoc("KubeNodeConfig", "labels: !bwref a\n"), declares("a", provider.KindMapping)}}, 1, unreadSecret, " /machine/env/BW_S"},
		{"a secret that Talos cannot read as its setting", "",
			[]refText{env, {yamlDoc("TimeSyncConfig", "bootTimeout: !bwref a\n"), declares("a", provider.KindString)}}, 1, unreadToday, " /machine/env/BW_S"},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, b := comparedDetached(t, c.own, c.fragments, nil, typed)
			if *b.Compared || b.Reason != c.reason || b.Unreadable != unreadableStored || len(b.Settings) != 0 {
				t.Fatalf("a typed value alone: %s", raw)
			}
			raw, b = comparedDetached(t, c.own, c.fragments, []int{c.detached}, typed)
			if *b.Compared || b.Reason != c.reason || b.Unreadable != unreadableStored || len(b.Blocked) != 0 {
				t.Fatalf("with the detach: %s", raw)
			}
			would := map[string]*comparedValue{}
			for _, s := range b.Settings {
				if s.Stored != nil || s.Changed != nil || s.Would == nil && len(s.Changes) == 0 {
					t.Errorf("%s %s has a stored side or no side: %s", s.Document, s.Pointer, raw)
				}
				would[s.Document+" "+s.Pointer] = s.Would
			}
			if v := would[" /machine/env/BW_X"]; v == nil || v.Value == nil || *v.Value != "v" {
				t.Errorf("the typed value: %s", raw)
			}
			// A setting that no row touches is listed too: what the machine gets is all of it.
			if would["KubeletConfig /image"] == nil {
				t.Errorf("an untouched setting is not listed: %s", raw)
			}
			if c.secret != "" {
				if v := would[c.secret]; v == nil || !v.Secret || v.Value != nil {
					t.Errorf("the secret: %s", raw)
				}
			}
			for _, w := range b.Warnings {
				if w.Kind == warnNoAddress {
					t.Errorf("warns of a lost address where today gives none: %s", raw)
				}
			}
		})
	}
}

// Where what the detach leaves meets today's order at a value and a block, what the changes do there is not
// computed, and with no stored side there is nothing to list: the answer stays the one of the stored texts.
func TestComparisonStoredUnreadTodaysOrder(t *testing.T) {
	const at = "/machine/kubelet/extraConfig/X"
	text := func(x string) refText {
		return refText{text: "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: " + x + "}}\n"}
	}
	raw, b := comparedDetached(t, "", []refText{
		{yamlDoc("KubeNodeConfig", "labels: !bwref a\n"), declares("a", provider.KindMapping)},
		text("{child: a}"), text("{child: b}"),
	}, []int{0}, waiting("r", "machine", "set", at, "new"))
	if *b.Compared || b.Reason != unreadSecret || b.Unreadable != unreadableStored || len(b.Settings) != 0 {
		t.Errorf("%s", raw)
	}
}

// No stored places say what was refused before, so a disagreement that a changed text is a side of blocks,
// also where today's order decides it.
func TestComparisonStoredUnreadRefused(t *testing.T) {
	const at = "/machine/env/BW_X"
	text := func(x string) string { return "version: v1alpha1\nmachine:\n  env: {BW_X: " + x + "}\n" }
	raw, b := comparedItem(t, "", []refText{
		{text: text("a")},
		{yamlDoc("KubeNodeConfig", "labels: !bwref a\n"), declares("a", provider.KindMapping)},
	}, []int{1}, text("b"), false)
	if *b.Compared || b.Unreadable != unreadableStored || len(b.Blocked) != 1 ||
		b.Blocked[0].Change != "item" || b.Blocked[0].Settings[0].Pointer != at {
		t.Errorf("%s", raw)
	}
}

// Where what a change brings cannot be read either, the answer stays the one of the stored texts: here
// the new version at another place, which the read of what the old one leaves does not see.
func TestComparisonStoredUnreadBoth(t *testing.T) {
	raw, b := comparedItem(t, "", []refText{{yamlDoc("KubeNodeConfig", "labels: !bwref a\n"), declares("a", provider.KindMapping)}},
		[]int{0}, "version: v1alpha1\nmachine:\n  sysctls: {$patch: replace, vm.x: \"1\"}\n", true)
	if *b.Compared || b.Reason != unreadSecret || b.Unreadable != unreadableStored || len(b.Settings) != 0 {
		t.Errorf("%s", raw)
	}
}

// A caller who may not read the machine's own text gets no value of it on this path, also after a hide.
func TestComparisonStoredUnreadWithheld(t *testing.T) {
	c := newComparisonEnv(t, comparisonImport(t, "BWSYNTH-own"), comparisonFragment(), "")
	e := &itemEnv{comparisonEnv: c}
	// No write stores such a text, so the stored one is changed under the release.
	mustExec(t, e.db, `ALTER TABLE fragment_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE fragment_revision SET document = $1 WHERE name = 'network'`,
		"version: v1alpha1\nmachine:\n  sysctls: {$patch: replace, vm.x: \"1\"}\n")
	mustExec(t, e.db, `ALTER TABLE fragment_revision ENABLE TRIGGER immutable_rows`)
	e.api = e.buildWith(deps{ing: &fakeIngester{latest: 1}}, options{})
	var network libItem
	if err := e.db.QueryRow(`SELECT id, head_revision_id FROM fragment WHERE name = 'network'`).Scan(&network.head, &network.revision); err != nil {
		t.Fatal(err)
	}
	e.stored(detaches("all", network))
	raw, b := e.compare(e.human("h-author"))
	if b.Compared == nil || *b.Compared || b.Unreadable != unreadableStored || !strings.Contains(raw, "BWSYNTH-own") {
		t.Fatalf("the author reads no value: %s", raw)
	}
	if raw, b := e.compare(e.human("h-viewer")); !b.Withheld || strings.Contains(raw, "BWSYNTH") {
		t.Errorf("a viewer reads %s", raw)
	}
	e.hide(e.ibr)
	if raw, _ := e.compare(e.human("h-author")); strings.Contains(raw, "BWSYNTH") {
		t.Errorf("after a hide: %s", raw)
	}
}

package api

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// next is the next version of e's cluster, read as the save reads it.
func (e comparisonEnv) next() nextVersion {
	e.t.Helper()
	return e.nextWith(func(string, string) ([]places.Key, error) { return nil, nil })
}

// nextWith is next with refs as what holds a reference at a place.
func (e comparisonEnv) nextWith(refs func(place, machine string) ([]places.Key, error)) nextVersion {
	t := e.t
	t.Helper()
	tx, err := e.db.BeginTx(context.Background(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	v, err := nextVersionOf(context.Background(), tx, e.cluster, refs)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// described is the next version in short: each place's own text, items and authors, then what it blocks.
func (e comparisonEnv) described(v nextVersion) string {
	who := map[string]string{e.principalOf("h-author"): "author", e.seed: "seed"}
	short := func(authors []string) (out []string) {
		for _, a := range authors {
			if who[a] != "" { // the fixtures' import bases are by whichever principal is first
				out = append(out, who[a])
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	say := func(name string, p nextPlace) string {
		own := "-"
		switch {
		case p.edited != nil:
			own = "edited"
		case p.own != "":
			own = p.own[:3]
		}
		s := name + " own=" + own
		for _, i := range p.items {
			s += " " + v.names[i.Revision]
			if i.Profile != nil {
				s += "<" + v.names[*i.Profile]
			}
		}
		return s + fmt.Sprintf(" by=%v\n", short(p.authors))
	}
	var out string
	for p, place := range v.places {
		out += say(sharedPlaces[p], place)
	}
	for _, m := range v.machines {
		if m.machine != e.machine {
			continue
		}
		out += say("machine", m.nextPlace)
	}
	for _, b := range v.unfit {
		out += "unfit: " + b.Message + "\n"
	}
	return out
}

func (e comparisonEnv) wantNext(want string) {
	e.t.Helper()
	if got := e.described(e.next()); got != strings.TrimLeft(want, "\n") {
		e.t.Errorf("next version:\n%swant:\n%s", got, want)
	}
}

func (e comparisonEnv) itemRow(place, act, name, revision string) {
	e.t.Helper()
	machine := ""
	if place == "" {
		place, machine = "machine", e.machine
	}
	e.human("h-author")
	mustExec(e.t, e.db, `INSERT INTO waiting_change (id, cluster, act, place, machine, text, author, at, revision, fragment, item_revision)
		SELECT $1, $2, $3, $4, nullif($5, ''), '', $6, now(),
			(SELECT coalesce(max(revision), 0) + 1 FROM waiting_change WHERE cluster = $2),
			id, nullif($8, '') FROM fragment WHERE cluster = $2 AND name = $7`,
		id.New(id.Change), e.cluster, act, place, machine, e.principalOf("h-author"), name, revision)
}

// §3.8: the next version of a cluster whose newest version a publication made is that release's places,
// with the waiting changes in them. A row that does not fit is named.
func TestNextVersionFromAPublication(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	// The fixtures give an import base whichever principal sorts first.
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE import_base_revision SET author = $1`, e.seed)
	mustExec(t, e.db, `ALTER TABLE import_base_revision ENABLE TRIGGER immutable_rows`)
	// The release records the machine as a control plane, which no worker is.
	e.wantNext(`
all own=- base<standard network by=[seed]
controlplane own=- storage by=[seed]
worker own=- by=[]
machine own=ibr by=[seed]
`)

	e.row("", "set", "", "/machine/env/BW_OWN", "typed")
	e.row("worker", "set", "", "/machine/env/BW_ROLE", "typed")
	e.row("all", "unset", "", "/machine/env/BW_NONE", "")
	e.wantNext(`
all own=- base<standard network by=[seed]
controlplane own=- storage by=[seed]
worker own=edited by=[author]
machine own=edited by=[author seed]
unfit: /machine/env/BW_NONE: this change does not fit what the cluster holds now.
`)

	// Who removed something wrote it too; a row at a place without a machine is not lost in silence.
	e.empty()
	e.itemRow("", "detach", "network", "")
	e.wantNext(`
all own=- base<standard by=[seed]
controlplane own=- storage by=[seed]
worker own=- by=[]
machine own=ibr by=[author seed]
`)
	e.empty()
	e.itemRow("worker", "detach", "network", "")
	e.wantNext(`
all own=- base<standard network by=[seed]
controlplane own=- storage by=[seed]
worker own=- by=[]
machine own=ibr by=[seed]
unfit: No machine is at this place, so this change cannot be saved.
`)

	// A row at a machine that the next version does not hold is named too.
	e.empty()
	rec := e.do(e.api, machineCall(e.human("h-importer"), "k-not-held-0123456789ab", e.cluster, "0b5a6c1e-2f3d-4e5f-8a9b-0000000000fe"))
	e.row("", "set", "", "/machine/env/BW_LOST", "typed")
	mustExec(t, e.db, `UPDATE waiting_change SET machine = $1`, decode[machineBody](t, rec, 201).ID)
	e.wantNext(`
all own=- base<standard network by=[seed]
controlplane own=- storage by=[seed]
worker own=- by=[]
machine own=ibr by=[seed]
unfit: The next version does not hold this machine, so this change cannot be saved.
`)
}

// §3.8, "The places of a version": a revision that two profiles bring is held once for each, so a
// detach of one leaves it by the other, and each place holds the routes that stand at it.
func TestItemForEveryBringingProfile(t *testing.T) {
	t.Parallel()
	m := nextMachine{standingMachine: standingMachine{snapshotMachine: snapshotMachine{machine: "mch", role: "worker", assignment: "asr", fragments: []string{"frv"}},
		sources: map[string]storedSource{"frv": {name: "ntp", layer: "cluster"}}, profiles: map[string]string{"frv": "p"},
		view: &snapshotReader{states: map[string]map[string]sourceState{"profile": {"p": {revision: "prv-p"}, "q": {revision: "prv-q"}}}},
		sel:  selections{profiles: map[string][]string{"asr": {"p", "q"}}, pins: map[string][]string{"prv-p": {"frv"}, "prv-q": {"frv"}}}}}
	said := func(items []versionItem) (out []string) {
		for _, i := range items {
			out = append(out, *i.Profile)
		}
		return out
	}
	shared, own := m.routes(waitingItems{})
	if got := said(shared[0]); !slices.Equal(got, []string{"prv-p", "prv-q"}) || len(own) != 0 || len(shared[2]) != 0 {
		t.Errorf("by layer: %v, %v, %v", got, shared, own)
	}
	// A refused attach of another revision of a profile leaves the one that stands.
	row := &waitingRow{id: "chg", act: "attach", itemRevision: "prv-refused"}
	at := broughtAt{"frv", m.standsAt("frv", places.Machine{Name: "mch", Role: "worker"})[0]}
	shared, _ = m.routes(waitingItems{rows: []*waitingRow{row}, refused: []*waitingRow{row}, composed: m.fragments,
		heads: map[string]itemHead{"chg": {kind: "profile", name: "p"}}, brings: map[broughtAt][]string{at: {"p"}}})
	if got := said(shared[0]); !slices.Equal(got, []string{"prv-p"}) {
		t.Errorf("a refused attach: %v", got)
	}
	// A saved version that holds q's at the workers and p's at all machines.
	m.at = map[string][]places.Place{"frv": {{Kind: places.Role, Name: "worker"}, {Kind: places.All}}}
	m.via = map[[2]string][]places.Place{{"frv", "p"}: {{Kind: places.All}}, {"frv", "q"}: {{Kind: places.Role, Name: "worker"}}}
	shared, own = m.routes(waitingItems{})
	if all, workers := said(shared[0]), said(shared[2]); !slices.Equal(all, []string{"prv-p"}) || !slices.Equal(workers, []string{"prv-q"}) || len(own) != 0 {
		t.Errorf("by route: all %v, workers %v, own %v", all, workers, own)
	}
}

// §3.8, "Who wrote a version": who wrote an attached revision wrote what stands there. §3.7: two rows
// that reach one machine with two versions of a name block both.
func TestNextVersionWithItemRows(t *testing.T) {
	t.Parallel()
	e := newItemEnv(t)
	ntp := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	// Another person than the one who attaches it wrote the revision.
	e.human("h-importer")
	wrote := e.principalOf("h-importer")
	mustExec(t, e.db, `ALTER TABLE fragment_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE fragment_revision SET author = $2 WHERE id = $1`, ntp.revision, wrote)
	mustExec(t, e.db, `ALTER TABLE fragment_revision ENABLE TRIGGER immutable_rows`)
	// The release records the machine as a control plane.
	own := e.stored(attach("controlplane", ntp))["id"]
	if v := e.next(); !slices.Contains(v.places[1].authors, wrote) || len(v.unfit) != 0 {
		t.Errorf("attached: control planes by %v, unfit %+v", v.places[1].authors, v.unfit)
	}
	shared := e.stored(attach("worker", e.item(true, "ntp", "cluster", labels("ntp", "l1"))))["id"]
	mustExec(t, e.db, "UPDATE waiting_change SET place = 'all'")
	var named []any
	for _, x := range e.next().unfit {
		named = append(named, x.Change)
	}
	if len(named) != 2 || !slices.Contains(named, own) || !slices.Contains(named, shared) {
		t.Errorf("unfit names %v; want %v and %v", named, own, shared)
	}

	// §3.8, "A machine that cannot be compared": an attached text over a bound is not in the machine,
	// and no change at the machine is judged against what is left.
	e.stored(set(e.next().machines[0].machine, "", "/machine/env/BW_X", "y"))
	mustExec(t, e.db, `ALTER TABLE fragment_revision DISABLE TRIGGER USER`)
	mustExec(t, e.db, `UPDATE fragment_revision SET document = $2 WHERE id = $1`, ntp.revision, deepText())
	mustExec(t, e.db, `ALTER TABLE fragment_revision ENABLE TRIGGER USER`)
	v := e.nextWith(func(_, machine string) ([]places.Key, error) {
		if machine != "" {
			t.Error("a change of a machine that cannot be read is judged")
		}
		return nil, nil
	})
	if v.machines[0].unread != unreadText {
		t.Errorf("an attached text over a bound: %q", v.machines[0].unread)
	}
}

// §3.8: a stored text over a bound is not in the machine, unless a waiting change takes it away.
func TestNextVersionStoredOverBound(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	mustExec(t, e.db, `ALTER TABLE fragment_revision DISABLE TRIGGER USER`)
	mustExec(t, e.db, `UPDATE fragment_revision SET document = $1 WHERE name = 'network'`, deepText())
	mustExec(t, e.db, `ALTER TABLE fragment_revision ENABLE TRIGGER USER`)
	e.row("", "set", "", "/machine/env/BW_X", "y")
	if v := e.next(); v.machines[0].unread != unreadText || len(v.unfit) != 0 {
		t.Errorf("a stored text over a bound: %q, %+v", v.machines[0].unread, v.unfit)
	}
	mustExec(t, e.db, `UPDATE waiting_change SET place = 'all', machine = NULL`)
	if v := e.next(); v.machines[0].unread != unreadText {
		t.Errorf("reached by a wider change only: %q", v.machines[0].unread)
	}
	e.itemRow("all", "detach", "network", "")
	if v := e.next(); v.machines[0].unread != "" {
		t.Errorf("that text detached: %q", v.machines[0].unread)
	}
}

// §3.8: changes that write a place's own text out too long refuse the machines at it. Their rows are
// named only where no machine is at the place.
func TestNextVersionGrownPlace(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	for _, name := range []string{"a", "b", "c", "d", "e"} { // each writes out to about 1 MiB
		e.row("all", "set", "", "/machine/kubelet/extraConfig/"+name+deep(60), strings.Repeat("- a\n", 8<<10))
	}
	if v := e.next(); v.machines[0].unread != unreadLarge || len(v.unfit) != 0 {
		t.Errorf("at a machine's place: %q, %d named", v.machines[0].unread, len(v.unfit))
	}
	mustExec(t, e.db, `UPDATE waiting_change SET place = 'worker'`)
	if v := e.next(); v.machines[0].unread != "" || len(v.unfit) != 5 {
		t.Errorf("at an empty place: %q, %d named", v.machines[0].unread, len(v.unfit))
	}
}

// §3.8, "What a version stores": a text is the same only with the same declarations.
func TestSameText(t *testing.T) {
	t.Parallel()
	text := func(embedded ...ingest.Embedded) ingest.Sanitized {
		s, err := ingest.Stored("machine:\n  env:\n    DOC: 'a: b'\n", ingest.Declarations{Embedded: embedded})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	declared := text(ingest.Embedded{Path: "doc[0]/machine/env/DOC", Format: "yaml"})
	if !sameText(declared, declared) || !sameText(text(), text()) || sameText(declared, text()) || sameText(text(), declared) {
		t.Error("the declarations do not count")
	}
}

// §3.7: a card's row is held against the texts that the waiting changes leave. §3.8: a text that a
// change leaves as it is is the same text, and waiting texts over the comparison's bound are too large.
func TestNextVersionOwnText(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"),
		"version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - interface: eth1\n        dhcp: true\n", "")
	e.cardRow("eth0", `{"addresses":["192.0.2.10/24"],"gateways":[],"dhcp":false}`)
	if v := e.next(); len(v.unfit) != 1 {
		t.Errorf("another card listed: %+v", v.unfit)
	}
	e.itemRow("all", "detach", "network", "")
	if v := e.next(); len(v.unfit) != 0 {
		t.Errorf("that list detached: %+v", v.unfit)
	}

	e.empty()
	e.row("", "set", "", "/machine/env/BW_OWN", "imported")
	e.wantNext(`
all own=- base<standard network by=[seed]
controlplane own=- storage by=[seed]
worker own=- by=[]
machine own=ibr by=[author seed]
`)

	mustExec(t, e.db, `UPDATE waiting_change SET text = repeat('x', $1)`, maxComparedText+1)
	if v := e.next(); !v.tooLarge {
		t.Errorf("not too large: %+v", v.unfit)
	}
}

// §3.8: a waiting import of a machine that the version holds is its own text, and who imported it
// wrote what stands there.
func TestNextVersionWithAnImportOfAHeldMachine(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	again := id.New(id.ImportBase)
	storeImportBase(t, e.db, again, e.machine, "string", nil, e.kvPath+"-again")
	e.human("h-author")
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE import_base_revision SET author = CASE WHEN id = $1 THEN $2 ELSE $3 END`,
		again, e.principalOf("h-author"), e.seed)
	// The role of the first import, without which the role's fragment would be the machine's own.
	mustExec(t, e.db, `UPDATE import_base_revision SET machine_role = 'controlplane' WHERE id = $1`, again)
	mustExec(t, e.db, `ALTER TABLE import_base_revision ENABLE TRIGGER immutable_rows`)
	draft := e.draftOf("k-draft-save-draft-" + e.cluster[3:9])
	mustExec(t, e.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
		VALUES ($1, $2, 'import-base', $3, $4)`, draft, e.cluster, e.machine, again)
	mustExec(t, e.db, `UPDATE cluster SET save_draft = $2 WHERE id = $1`, e.cluster, draft)

	v := e.next()
	m := v.machines[slices.IndexFunc(v.machines, func(m nextMachine) bool { return m.machine == e.machine })]
	if !m.imported || m.own != again || m.importBase != again {
		t.Errorf("imported again: own %s, import base %s", m.own, m.importBase)
	}
	e.wantNext(`
all own=- base<standard network by=[seed]
controlplane own=- storage by=[seed]
worker own=- by=[]
machine own=ibr by=[author seed]
`)

	// An import with another role moves the items of the role's place, and who wrote them with them.
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE import_base_revision SET machine_role = 'worker' WHERE id = $1`, again)
	mustExec(t, e.db, `ALTER TABLE import_base_revision ENABLE TRIGGER immutable_rows`)
	if w := e.next().places[2]; len(w.items) != 1 || !slices.Equal(w.authors, []string{e.seed}) {
		t.Errorf("imported as a worker: items %+v, authors %v", w.items, w.authors)
	}
}

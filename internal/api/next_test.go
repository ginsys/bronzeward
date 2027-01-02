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
		for _, n := range m.notTaken {
			out += fmt.Sprintf("not taken: %s at %s, %d of %d\n", v.names[n.revision], n.place, n.have, n.of)
		}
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

// saveVersion writes a release with the rows of a saved version: own texts by place, items by place in
// order, and each machine's order. It stands in for the save until that writes them. An item is had by
// e's machine where it names no machines; "other" in them is the release's second machine, which has
// the items that name it and no others.
func (e comparisonEnv) saveVersion(own map[string]string, items []placed, order []string) (release string) {
	t := e.t
	t.Helper()
	e.draftEnv.importBase = e.ibr
	e.releaseRows = func(tx *sql.Tx, rel string) {
		place := func(key string) (string, string) {
			if key == "machine" {
				return "machine", e.machine
			}
			return key, ""
		}
		mustExec(t, tx, `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'save')`, rel, e.cluster)
		texts := map[string]string{}
		for key, document := range own {
			texts[key] = id.New(id.OwnText)
			mustExec(t, tx, `INSERT INTO own_text (id, cluster, document, embedded) VALUES ($1, $2, $3, '[]')`, texts[key], e.cluster, document)
			at, machine := place(key)
			mustExec(t, tx, `INSERT INTO version_text (release, cluster, place, machine, own_text, typed)
				VALUES ($1, $2, $3, nullif($4, ''), $5, '[{"document":"","pointer":"/machine/env/BW_ROLE"}]')`,
				rel, e.cluster, at, machine, texts[key])
		}
		var other string
		if err := tx.QueryRow(`SELECT machine FROM release_machine WHERE release = $1 AND machine <> $2`, rel, e.machine).Scan(&other); err != nil {
			t.Fatal(err)
		}
		for n, item := range items {
			at, machine := place(item.place)
			holders := strings.Join(item.machines, ",")
			if holders == "" {
				holders = e.machine
			}
			mustExec(t, tx, `INSERT INTO version_item (release, cluster, place, machine, position, fragment_revision, fragment_owner,
					profile_revision, profile_owner, shown_name, profile_shown_name, machines)
				SELECT $1, $2, $3, nullif($4, ''), $5, f.id, f.owner, p.id, p.owner, f.name, p.name, $8::text[]
				FROM fragment_revision f LEFT JOIN profile_revision p ON p.id = $7 WHERE f.id = $6`,
				rel, e.cluster, at, machine, n, item.revision, item.profile, "{"+strings.Replace(holders, "other", other, 1)+"}")
		}
		mustExec(t, tx, `INSERT INTO version_author (release, cluster, place, principal) VALUES ($1, $2, 'all', $3)`, rel, e.cluster, e.seed)
		result := id.New(id.OwnText)
		mustExec(t, tx, `INSERT INTO own_text (id, cluster, document, embedded) VALUES ($1, $2, 'machine: {}', '[]')`, result, e.cluster)
		mustExec(t, tx, `INSERT INTO release_own_text (release, cluster, own_text) VALUES ($1, $2, $3)`, rel, e.cluster, result)
		ownText := texts["machine"]
		if ownText == "" {
			ownText = e.ibr
		}
		// d.release covers a second machine, which composes its import base alone.
		mustExec(t, tx, `INSERT INTO version_machine (release, cluster, machine, text_order, result_text, not_compared)
			SELECT release, cluster, machine, CASE WHEN machine = $2 THEN $3 ELSE ARRAY[import_base_revision] || ARRAY(
				SELECT fragment_revision FROM version_item i WHERE i.release = $1 AND release_machine.machine = ANY (i.machines)
				ORDER BY position) END, $4, false
			FROM release_machine WHERE release = $1`, rel, e.machine, append([]string{ownText}, order...), result)
	}
	draft := e.draftOf("k-draft-saved-version-" + e.cluster[3:9])
	release = e.release(draft, 1, releaseProvenance).rel
	// d.release gives every release one time; the saved one is the newest.
	mustExec(t, e.db, `ALTER TABLE release DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE release SET published_at = now() + interval '1 hour' WHERE id = $1`, release)
	mustExec(t, e.db, `ALTER TABLE release ENABLE TRIGGER immutable_rows`)
	return release
}

// §3.8: after a saved version the next one is read from that version's rows, and a waiting detach reads
// them as it reads a machine's assignment.
func TestNextVersionFromASavedVersion(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	saved := e.saveVersion(map[string]string{"worker": "machine:\n  env:\n    BW_ROLE: kept\n"},
		[]placed{{place: "worker", revision: e.network}}, []string{e.network})
	v := e.next()
	i := slices.IndexFunc(v.machines, func(m nextMachine) bool { return m.machine == e.machine })
	if v.base != saved || v.machines[i].resultText == "" || v.machines[i].result != "" {
		t.Fatalf("base %s, result %q %q; want the saved version %s", v.base, v.machines[i].result, v.machines[i].resultText, saved)
	}
	if want := []places.Key{{Pointer: "/machine/env/BW_ROLE"}}; !slices.Equal(v.places[2].typed, want) || v.places[0].typed != nil {
		t.Errorf("typed at workers %v, at all %v", v.places[2].typed, v.places[0].typed)
	}
	e.wantNext(`
all own=- by=[seed]
controlplane own=- by=[]
worker own=own network by=[]
machine own=ibr by=[]
`)

	e.row("worker", "unset", "", "/machine/env/BW_ROLE", "")
	e.itemRow("worker", "detach", "network", "")
	e.wantNext(`
all own=- by=[seed]
controlplane own=- by=[]
worker own=- by=[author]
machine own=ibr by=[]
`)
}

// newMachineImported adds a machine with a waiting import, which no version holds.
func (e comparisonEnv) newMachineImported() string {
	t := e.t
	t.Helper()
	rec := e.do(e.api, machineCall(e.human("h-importer"), "k-new-machine-0123456789", e.cluster, "0b5a6c1e-2f3d-4e5f-8a9b-0000000000ff"))
	added := decode[machineBody](t, rec, 201).ID
	fresh := id.New(id.ImportBase)
	storeImportBase(t, e.db, fresh, added, "string", nil, e.kvPath+"-new")
	draft := e.draftOf("k-draft-save-draft-" + e.cluster[3:9])
	mustExec(t, e.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
		VALUES ($1, $2, 'import-base', $3, $4)`, draft, e.cluster, added, fresh)
	mustExec(t, e.db, `UPDATE cluster SET save_draft = $2 WHERE id = $1`, e.cluster, draft)
	return added
}

// §3.8, "What a version stores": each row names who has it, so a machine reads only its own routes. A
// detach of a profile takes what the profile alone brought, and a new machine counts who has what.
func TestNextVersionItemHolders(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	brings := e.ownProfile("brings", e.network)
	e.saveVersion(nil, []placed{
		{place: "all", revision: e.network},
		{place: "all", revision: e.network, profile: brings.revision, machines: []string{"other"}},
	}, []string{e.network})
	said := func(v nextVersion) (out []string) {
		for _, i := range v.places[0].items {
			route := "itself"
			if i.Profile != nil {
				route = "profile"
			}
			for _, m := range i.Machines {
				who := "other"
				if m == e.machine {
					who = "machine"
				}
				out = append(out, route+":"+who)
			}
		}
		slices.Sort(out) // the machines' order is their identifiers'
		return out
	}
	if got := said(e.next()); !slices.Equal(got, []string{"itself:machine", "profile:other"}) {
		t.Errorf("stored: %v", got)
	}

	e.human("h-author")
	mustExec(t, e.db, `INSERT INTO waiting_change (id, cluster, act, place, profile, text, author, at, revision)
		VALUES ($1, $2, 'detach', 'all', $3, '', $4, now(), 1)`, id.New(id.Change), e.cluster, brings.head, e.principalOf("h-author"))
	if got := said(e.next()); !slices.Equal(got, []string{"itself:machine"}) {
		t.Errorf("the profile detached: %v", got)
	}

	// Each route is had by one of the two, so a new machine takes neither.
	e.empty()
	added := e.newMachineImported()
	v := e.next()
	m := v.machines[slices.IndexFunc(v.machines, func(m nextMachine) bool { return m.machine == added })]
	if len(m.fragments) != 0 || len(m.notTaken) != 2 || m.notTaken[0].have != 1 || m.notTaken[1].have != 1 {
		t.Errorf("new machine: fragments %v, not taken %+v", m.fragments, m.notTaken)
	}
}

// §3.8, "The result of a machine": a machine that is imported again with another role does not take an
// item of which it holds another revision itself, and the item is named.
func TestNextVersionKeepsOwnRevision(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	e.role("controlplane")
	var mine string
	if err := e.db.QueryRow(`INSERT INTO fragment_revision (id, cluster, name, layer, document, author, created_at, embedded)
		SELECT $1, cluster, name, layer, document, author, now(), embedded FROM fragment_revision WHERE id = $2 RETURNING id`,
		id.New(id.FragmentRevision), e.network).Scan(&mine); err != nil {
		t.Fatal(err)
	}
	saved := e.saveVersion(nil, []placed{
		{place: "all", revision: e.network, machines: []string{"other"}},
		{place: "machine", revision: mine},
	}, []string{mine})
	mustExec(t, e.db, `ALTER TABLE release_machine DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE release_machine SET machine_role = 'worker' WHERE release = $1 AND machine <> $2`, saved, e.machine)
	mustExec(t, e.db, `ALTER TABLE release_machine ENABLE TRIGGER immutable_rows`)

	worker := id.New(id.ImportBase)
	storeImportBase(t, e.db, worker, e.machine, "string", nil, e.kvPath+"-worker")
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE import_base_revision SET machine_role = 'worker' WHERE id = $1`, worker)
	mustExec(t, e.db, `ALTER TABLE import_base_revision ENABLE TRIGGER immutable_rows`)
	draft := e.draftOf("k-draft-save-draft-" + e.cluster[3:9])
	mustExec(t, e.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
		VALUES ($1, $2, 'import-base', $3, $4)`, draft, e.cluster, e.machine, worker)
	mustExec(t, e.db, `UPDATE cluster SET save_draft = $2 WHERE id = $1`, e.cluster, draft)

	v := e.next()
	m := v.machines[slices.IndexFunc(v.machines, func(m nextMachine) bool { return m.machine == e.machine })]
	if !slices.Equal(m.fragments, []string{mine}) || len(m.items) != 1 || len(m.notTaken) != 1 || !m.notTaken[0].holds {
		t.Errorf("fragments %v, own items %v, not taken %+v", m.fragments, m.items, m.notTaken)
	}
}

// §3.8: a wider item that a machine does not take leaves its profile name to the machine's own.
func TestNextVersionLeftOutProfile(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	mine := id.New(id.FragmentRevision)
	mustExec(t, e.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, created_at, embedded)
		SELECT $1, cluster, name, layer, document, author, now(), embedded FROM fragment_revision WHERE id = $2`, mine, e.network)
	own, wide := id.New(id.ProfileRevision), id.New(id.ProfileRevision)
	if wide < own {
		own, wide = wide, own // the reader takes them by identifier
	}
	for prv, frv := range map[string]string{own: mine, wide: e.network} {
		tx, err := e.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, 'bundle', $3, now())`,
			prv, e.cluster, e.seed)
		mustExec(t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision) VALUES ($1, $2, 0, $3)`,
			prv, e.cluster, frv)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	m := nextMachine{standingMachine: standingMachine{snapshotMachine: snapshotMachine{machine: e.machine}}}
	refused, err := m.compose(context.Background(), tx, []placed{
		{place: "machine", revision: mine, profile: own},
		{place: "all", revision: e.network, profile: wide},
	})
	if err != nil {
		t.Fatal(err)
	}
	var brought []string
	m.sel.walk(m.view, m.assignment, func(frv, profile, _ string) { brought = append(brought, frv+" by "+profile) })
	if len(refused) != 1 || !slices.Equal(brought, []string{mine + " by bundle"}) {
		t.Errorf("left out %d, brought %v", len(refused), brought)
	}
}

// §3.8: a revision that stands at a wider place and at the machine is read at both.
func TestNextVersionTextAtEachPlace(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	e.saveVersion(nil, []placed{{place: "all", revision: e.network}, {place: "machine", revision: e.network}}, []string{e.network})
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	v, err := nextVersionOf(context.Background(), tx, e.cluster, func(string, string) ([]places.Key, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	m := v.machines[slices.IndexFunc(v.machines, func(m nextMachine) bool { return m.machine == e.machine })]
	texts, err := m.ownAndLibrary(nil)
	if err != nil {
		t.Fatal(err)
	}
	var at []places.Kind
	for _, x := range texts[1:] {
		at = append(at, x.At.Kind)
	}
	if !slices.Equal(at, []places.Kind{places.All, places.One}) {
		t.Errorf("the fragment stands at %v", at)
	}
}

// §3.7: a card change is held against the own texts of the wider places too.
func TestNextVersionCardWithWiderText(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	e.saveVersion(map[string]string{"all": "version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - interface: eth1\n        dhcp: true\n"},
		nil, nil)
	e.cardRow("eth0", `{"addresses":["192.0.2.10/24"],"gateways":[],"dhcp":false}`)
	if v := e.next(); len(v.unfit) != 1 {
		t.Errorf("another card listed at all machines: %+v", v.unfit)
	}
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

// §3.8: a waiting import is the machine's own text. A machine that the newest version does not hold
// takes the items that the others of its role have, and the rest are named.
func TestNextVersionWithAWaitingImport(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "imported"), comparisonFragment(), "")
	e.role("controlplane")
	saved := e.saveVersion(map[string]string{"machine": "machine:\n  env:\n    BW_ROLE: kept\n"},
		[]placed{{place: "all", revision: e.network}}, []string{e.network})
	if m := e.next().machines; !slices.ContainsFunc(m, func(m nextMachine) bool { return len(m.typed) == 1 }) {
		t.Errorf("no machine holds its typed setting: %+v", m)
	}

	// The same machine imported again, and a second one that no version holds.
	again := e.ibr
	rec := e.do(e.api, machineCall(e.human("h-importer"), "k-new-machine-0123456789", e.cluster, "0b5a6c1e-2f3d-4e5f-8a9b-0000000000ff"))
	added := decode[machineBody](t, rec, 201).ID
	fresh := id.New(id.ImportBase)
	storeImportBase(t, e.db, fresh, added, "string", nil, e.kvPath+"-new")
	draft := e.draftOf("k-draft-save-draft-" + e.cluster[3:9])
	mustExec(t, e.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
		VALUES ($1, $2, 'import-base', $3, $4), ($1, $2, 'import-base', $5, $6)`, draft, e.cluster, e.machine, again, added, fresh)
	mustExec(t, e.db, `UPDATE cluster SET save_draft = $2 WHERE id = $1`, e.cluster, draft)

	v := e.next()
	of := func(machine string) nextMachine {
		return v.machines[slices.IndexFunc(v.machines, func(m nextMachine) bool { return m.machine == machine })]
	}
	if m := of(e.machine); v.base != saved || !m.imported || !m.held || m.own != again || m.typed != nil {
		t.Errorf("imported again: %+v", m.nextPlace)
	}
	// d.release's second machine has no role and not network: no machine of the new one's role, none,
	// so every machine of "all" decides.
	m := of(added)
	if !m.imported || m.held || m.own != fresh || len(m.fragments) != 0 || len(m.notTaken) != 1 || m.notTaken[0].have != 1 || m.notTaken[0].of != 2 {
		t.Errorf("new machine: own %s, fragments %v, not taken %+v", m.own, m.fragments, m.notTaken)
	}

	// Imported again with another role, the machine takes the items as a new one of that role does.
	worker := id.New(id.ImportBase)
	storeImportBase(t, e.db, worker, e.machine, "string", nil, e.kvPath+"-worker")
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE import_base_revision SET machine_role = 'worker' WHERE id = $1`, worker)
	mustExec(t, e.db, `ALTER TABLE import_base_revision ENABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE draft_entry SET import_base_revision = $3 WHERE draft = $1 AND machine = $2`, draft, e.machine, worker)
	v = e.next()
	if m = of(e.machine); !m.held || m.own != worker || m.role != "worker" || len(m.fragments) != 0 || len(m.notTaken) != 1 || m.notTaken[0].of != 2 {
		t.Errorf("imported again as a worker: own %s, fragments %v, not taken %+v", m.own, m.fragments, m.notTaken)
	}
}

// §3.8, "The result of a machine": what a machine new to the version takes of the wider places.
func TestNewMachineTakesItems(t *testing.T) {
	t.Parallel()
	machine := func(role string) snapshotMachine { return snapshotMachine{machine: role, role: role} }
	ntp := versionItem{Fragment: "ntp", Revision: "ntp1"}
	has := func(items ...versionItem) (at [3][]versionItem) {
		at[0] = items
		return at
	}
	workers := func(shared ...[3][]versionItem) (version []snapshotMachine, _ [][3][]versionItem) {
		version = []snapshotMachine{machine("controlplane")}
		for range shared[1:] {
			version = append(version, machine("worker"))
		}
		return version, shared
	}
	for name, c := range map[string]struct {
		cp, w1, w2 [3][]versionItem
		new        string
		taken      int
		left       string
	}{
		"detached at workers, a new worker":          {has(ntp), has(), has(), "worker", 0, "0 of 2"},
		"detached at workers, a new control plane":   {has(ntp), has(), has(), "controlplane", 1, ""},
		"detached at one worker, a new worker":       {has(ntp), has(ntp), has(), "worker", 0, "1 of 2"},
		"another revision at one worker":             {has(ntp), has(ntp), has(versionItem{Fragment: "ntp", Revision: "ntp2"}), "worker", 0, "1 of 2, 1 of 2"},
		"every worker has it, the control plane not": {has(), has(ntp), has(ntp), "worker", 1, ""},
	} {
		version, shared := workers(c.cp, c.w1, c.w2)
		taken, left := takenBy(machine(c.new), version, shared)
		var said []string
		for _, n := range left {
			said = append(said, fmt.Sprintf("%d of %d", n.have, n.of))
		}
		if len(taken) != c.taken || strings.Join(said, ", ") != c.left {
			t.Errorf("%s: took %v, left %v", name, taken, said)
		}
	}
	// The first worker: no worker decides, so every machine of the place does.
	taken, left := takenBy(machine("worker"), []snapshotMachine{machine("controlplane")}, [][3][]versionItem{has(ntp)})
	if len(taken) != 1 || len(left) != 0 {
		t.Errorf("the first worker took %v, left %v", taken, left)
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

	// A saved version holds who wrote what stands at its places: the moved machine's sources add nobody.
	e.human("h-warden")
	mustExec(t, e.db, `ALTER TABLE fragment_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE fragment_revision SET author = $2 WHERE id = $1`, e.network, e.principalOf("h-warden"))
	mustExec(t, e.db, `ALTER TABLE fragment_revision ENABLE TRIGGER immutable_rows`)
	e.saveVersion(nil, []placed{{place: "machine", revision: e.network}}, []string{e.network})
	// The saved version records the machine as its import base does, a worker: import it as the other.
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, e.db, `UPDATE import_base_revision SET machine_role = 'controlplane' WHERE id = $1`, again)
	mustExec(t, e.db, `ALTER TABLE import_base_revision ENABLE TRIGGER immutable_rows`)
	v = e.next()
	m = v.machines[slices.IndexFunc(v.machines, func(m nextMachine) bool { return m.machine == e.machine })]
	if len(m.items) != 1 || !slices.Equal(m.authors, []string{e.principalOf("h-author")}) {
		t.Errorf("saved, then imported with another role: items %+v, authors %v", m.items, m.authors)
	}
}

package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// nextVersion is what the next saved version of a cluster holds (persistence-api.md §3.8): the newest
// version, with the waiting changes and the waiting imports in it.
type nextVersion struct {
	base     string       // the newest version's release, "" for a cluster with none
	places   [3]nextPlace // all, controlplane, worker
	machines []nextMachine
	names    map[string]string // by fragment or profile revision, the name its item is shown under
	unfit    []comparisonBlocked
	// tooLarge is that the waiting texts are over the comparison's bound (§3.7): nothing above but base
	// is then filled.
	tooLarge bool
}

// nextPlace is one place of the next version.
type nextPlace struct {
	own    string            // the stored text that stands as its own, "" for none and where edited
	edited *ingest.Sanitized // the own text that the waiting changes make
	// typed is the settings that a change wrote in the stored own text and that still stand there.
	typed []places.Key
	// items are the fragment revisions that stand at the place, in order, Profile the profile revision
	// that brings one and null for one that stands by itself: a revision can stand as both.
	items   []versionPlaceItem
	authors []string // who wrote what stands there (§3.8, "Who wrote a version")
}

type nextMachine struct {
	standingMachine // as the newest version composes it, on the import base of a waiting import
	nextPlace
	imported bool
	held     bool // the newest version holds the machine
	// unread is why not all waiting changes are in what the machine holds, in the comparison's words,
	// and "" where they are: its result refuses it.
	unread string
	// Its result there: the release that holds it, or one text of its own.
	result, resultText string
	notCompared        bool
	notTaken           []notTaken
}

func (m *nextMachine) refuse(reason string) {
	if m.unread == "" {
		m.unread = reason
	}
}

// notTaken is an item of a place that a new machine does not get.
type notTaken struct {
	revision, profile, place string
	have, of                 int  // of the machines that decide, how many have it
	holds                    bool // the machine holds another revision of it itself
}

// placed is a fragment revision at a place, as a version records it.
type placed struct {
	place, machine, revision, profile string
	machines                          []string // who has it there by this route
}

var sharedPlaces = [3]string{"all", "controlplane", "worker"}

// nextVersionOf reads the next version of the cluster and writes nothing. It is what a save computes
// its results from: before it takes its locks. Its commit checks the base, the waiting changes and the
// waiting imports again, and computes nothing again.
//
// It starts from the newest version. The comparison and the configuration read still read the heads,
// so until they read versions a library item that has moved is shown by them and is not in this.
//
// It asks no one who reads a machine's own text: what it holds is for the save, never for an answer.
// refs is what holds a reference at a place, as the write of a change reads it (referencesAt).
func nextVersionOf(ctx context.Context, tx *sql.Tx, cluster string,
	refs func(place, machine string) ([]places.Key, error)) (nextVersion, error) {
	out := nextVersion{names: map[string]string{}}
	r := &snapshotReader{ctx: ctx, tx: tx, j: publishJob{cluster: cluster}}
	var saved bool
	// The newest version is the last in the order in which versions are numbered.
	err := tx.QueryRowContext(ctx, `SELECT r.id, EXISTS (SELECT FROM version s WHERE s.release = r.id)
		FROM release r WHERE r.cluster = $1 ORDER BY r.published_at DESC, r.id DESC LIMIT 1`, cluster).
		Scan(&out.base, &saved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	var contract string
	if err := tx.QueryRowContext(ctx, `SELECT contract FROM cluster WHERE id = $1`, cluster).Scan(&contract); err != nil {
		return out, err
	}

	authors := authorSet{}
	machines, err := out.newest(ctx, tx, r, saved, authors)
	if err != nil {
		return out, err
	}

	wide, err := waitingRows(ctx, tx, cluster, "")
	if err != nil {
		return out, err
	}
	// The comparison's bound is held before a text is read: for each machine, and for the places that
	// no machine may be at.
	out.tooLarge = reachingOver(wide, "controlplane") || reachingOver(wide, "worker")
	reaching := make([][]waitingRow, len(machines))
	for i, m := range machines {
		rows, err := waitingRows(ctx, tx, cluster, m.machine)
		if err != nil {
			return out, err
		}
		reaching[i] = slices.DeleteFunc(rows, func(w waitingRow) bool {
			return w.place != "all" && w.place != "machine" && w.place != m.role
		})
		out.tooLarge = out.tooLarge || reachingOver(reaching[i], m.role)
	}
	if out.tooLarge {
		return out, nil
	}
	if err := waitingTexts(ctx, tx, wide); err != nil {
		return out, err
	}

	// The rows of the wider places reach several machines: their texts are read once.
	shared := map[string]string{}
	for _, w := range wide {
		shared[w.id] = w.text
	}
	b := &comparisonBody{} // its Blocked collects the rows that do not fit
	own := make([][3][]versionItem, len(machines))
	reached := map[string]bool{}     // the wide item rows that reach a machine
	attached := map[[2]string]bool{} // each attached revision with the place it is attached at
	for i := range machines {
		m, rows := &machines[i], reaching[i]
		for j, w := range rows {
			if w.place != "machine" {
				rows[j].text = shared[w.id]
			} else if err := waitingTexts(ctx, tx, rows[j:j+1]); err != nil {
				return out, err
			}
		}
		items, err := itemsOf(ctx, tx, cluster, m.standingMachine, rows)
		if err != nil {
			return out, err
		}
		for _, w := range items.rows {
			reached[w.id] = true
			if slices.Contains(items.refused, w) {
				b.doesNotFit(*w, items.name(w.id)+": this change does not fit what the cluster holds now.")
				continue
			}
			place := placeKey(w.place, m.machine)
			authors.add(place, w.author)
			if w.act == "attach" {
				attached[[2]string{w.itemRevision, place}] = true
				for _, t := range items.attach[w.id] {
					attached[[2]string{t.revision, place}] = true
				}
			}
		}
		shared, at := m.routes(items)
		own[i], m.items = shared, mergeOrders([]snapshotMachine{m.snapshotMachine}, [][]versionItem{at})

		// A machine that a change reaches is read: its result is made from all that it composes.
		if len(rows) == 0 {
			continue
		}
		// The machine's own text, with the rows at this machine.
		mine := slices.DeleteFunc(slices.Clone(rows), func(w waitingRow) bool { return w.place != "machine" || w.isItem() })
		// Where the machine cannot be read with its changes, its result says so: no change of it is judged
		// against what is left of its texts.
		if items.overSize {
			m.refuse(unreadText)
			continue
		}
		stored, err := m.ownAndLibrary(items.gone)
		if isOverBounds(err) {
			m.refuse(unreadText)
			continue
		}
		if err != nil {
			return out, err
		}
		// The texts with the items, as the comparison edits them and holds a card against them.
		with, _, _ := items.apply(stored)
		// A detach of one route leaves a text only at the places where another still brings it.
		with = slices.DeleteFunc(with, func(t placedText) bool {
			holds := func(list []versionItem) bool {
				return slices.ContainsFunc(list, func(i versionItem) bool { return i.Revision == t.revision })
			}
			stands := at
			if p := sharedPlaceAt(t.At); p >= 0 {
				stands = shared[p]
			}
			// A second version of a name stands at no place; it stays, and blocks below.
			return !t.Own && !holds(stands) && (holds(at) || slices.ContainsFunc(shared[:], holds))
		})
		b.Blocked = append(b.Blocked, items.twoVersions(with)...)
		if len(mine) == 0 {
			continue
		}
		// A card change is held against all the texts of the machine, those of the wider places too.
		if slices.ContainsFunc(mine, func(w waitingRow) bool { return w.card != "" }) {
			wider, err := out.sharedOwn(r, m.role)
			if isOverBounds(err) {
				m.refuse(unreadText)
				continue
			}
			if err != nil {
				return out, err
			}
			with = append(with, wider...)
		}
		texts, _, applied, ok, err := b.withChanges(places.Machine{Name: m.machine, Role: m.role}, with, contract, mine,
			func(place string) ([]places.Key, error) { return refs(place, m.machine) })
		if errors.Is(err, places.ErrTooLong) {
			m.refuse(unreadLarge)
			continue
		}
		if err != nil {
			return out, err
		}
		if !ok {
			m.refuse(unreadText)
			continue
		}
		if len(applied) > 0 && !sameText(with[0].Body, texts[0].Body) {
			m.own, m.edited = "", &texts[0].Body
		}
		for _, w := range applied {
			authors.add(m.machine, w.author)
		}
	}
	// Who wrote a revision that is attached wrote what stands there.
	var revisions []string
	for at := range attached {
		revisions = append(revisions, at[0])
	}
	by, err := revisionAuthors(r, revisions)
	if err != nil {
		return out, err
	}
	for at := range attached {
		authors.add(at[1], by[at[0]])
	}

	if err := lostRows(ctx, tx, b, cluster, machines); err != nil {
		return out, err
	}

	for p := range out.places {
		if err := out.editPlace(r, b, p, contract, machines, wide, refs, authors); err != nil {
			return out, err
		}
		lists := make([][]versionItem, len(machines))
		snapshots := make([]snapshotMachine, len(machines))
		for i, m := range machines {
			lists[i], snapshots[i] = own[i][p], m.snapshotMachine
		}
		out.places[p].items = mergeOrders(snapshots, lists)
		out.places[p].authors = authors.of(sharedPlaces[p])
	}
	// An item's row at a place without a machine would be lost: the places hold what machines compose.
	for _, w := range wide {
		if w.isItem() && !reached[w.id] {
			b.doesNotFit(w, "No machine is at this place, so this change cannot be saved.")
		}
	}
	for i := range machines {
		machines[i].authors = authors.of(machines[i].machine)
	}
	out.machines, out.unfit = machines, distinctChanges(b.Blocked)
	return out, out.shownNames(r)
}

// sharedOwn is the stored own texts of the wider places that reach a machine of the role.
func (v *nextVersion) sharedOwn(r *snapshotReader, role string) (out []placedText, err error) {
	for p, name := range sharedPlaces {
		revision := v.places[p].own
		if revision == "" || name != "all" && name != role {
			continue
		}
		sources, err := r.readRevisions([]string{revision})
		if err != nil {
			return nil, err
		}
		t, err := revisionText(revision, sources[revision])
		if err != nil {
			return nil, err
		}
		t.Own, t.At = true, placeOfRow(name, "")
		out = append(out, t)
	}
	return out, nil
}

// editPlace is the own text of a wider place with its waiting changes.
func (v *nextVersion) editPlace(r *snapshotReader, b *comparisonBody, p int, contract string, machines []nextMachine,
	wide []waitingRow, refs func(place, machine string) ([]places.Key, error), authors authorSet) error {
	name := sharedPlaces[p]
	rows := slices.DeleteFunc(slices.Clone(wide), func(w waitingRow) bool { return w.place != name || w.isItem() })
	if len(rows) == 0 {
		return nil
	}
	at := placeOfRow(name, "")
	stored := []placedText{{Text: places.Text{At: places.Place{Kind: places.One}, Own: true, Keys: map[string]string{}}}}
	if v.places[p].own != "" {
		sources, err := r.readRevisions([]string{v.places[p].own})
		if err != nil {
			return err
		}
		t, err := revisionText(v.places[p].own, sources[v.places[p].own])
		if err != nil {
			return err
		}
		t.Own, t.At = true, at
		stored = append(stored, t)
	}
	texts, _, applied, ok, err := b.withChanges(places.Machine{}, stored, contract, rows,
		func(place string) ([]places.Key, error) { return refs(place, "") })
	unread := ""
	switch {
	case errors.Is(err, places.ErrTooLong):
		unread = unreadLarge
	case err != nil:
		return err
	case !ok:
		unread = unreadText
	}
	if unread != "" {
		// The machines at the place say this. Where there is none, its rows are named here.
		at := false
		for i := range machines {
			if name == "all" || machines[i].role == name {
				machines[i].refuse(unread)
				at = true
			}
		}
		if !at {
			for _, w := range rows {
				b.doesNotFit(w, "The text with this change cannot be read.")
			}
		}
		return nil
	}
	if len(applied) == 0 {
		return nil
	}
	for _, w := range applied {
		authors.add(name, w.author)
	}
	i := slices.IndexFunc(texts, func(t placedText) bool { return t.Own && t.At == at })
	if i >= 0 && len(stored) > 1 && sameText(stored[1].Body, texts[i].Body) {
		return nil
	}
	v.places[p].own = ""
	if i >= 0 && len(texts[i].Body.Documents()) > 0 {
		v.places[p].edited = &texts[i].Body
	}
	return nil
}

// sameText says whether edited says what was does, which keeps the stored text (§3.8, "What a version
// stores"): the same documents and declarations. It is held against was as an edit writes it: an edit
// drops comments.
func sameText(was, edited ingest.Sanitized) bool {
	plain, _, err := places.Edit(was, nil)
	if err != nil || !bytes.Equal(plain.Documents(), edited.Documents()) {
		return false
	}
	a, b := plain.Declarations(), edited.Declarations()
	return maps.Equal(a.References, b.References) && slices.Equal(a.Embedded, b.Embedded)
}

// reachingOver says whether the waiting texts that reach a machine of the role are over the
// comparison's bound (§3.7).
func reachingOver(rows []waitingRow, role string) bool {
	total := 0
	for _, w := range rows {
		if w.place == "all" || w.place == "machine" || w.place == role {
			total += w.size
		}
	}
	return total > maxComparedText
}

// lostRows blocks each waiting change at a machine that the next version does not hold.
func lostRows(ctx context.Context, tx *sql.Tx, b *comparisonBody, cluster string, machines []nextMachine) error {
	covered := []string{}
	for _, m := range machines {
		covered = append(covered, m.machine)
	}
	var others []string
	r := &snapshotReader{ctx: ctx, tx: tx}
	err := r.query(`SELECT DISTINCT machine FROM waiting_change WHERE cluster = $1 AND place = 'machine'
		AND NOT machine = ANY ($2) ORDER BY machine`, func(row *sql.Rows) error {
		var machine string
		err := row.Scan(&machine)
		others = append(others, machine)
		return err
	}, cluster, covered)
	if err != nil {
		return err
	}
	for _, machine := range others {
		rows, err := waitingRows(ctx, tx, cluster, machine)
		if err != nil {
			return err
		}
		for _, w := range rows {
			if w.place == "machine" {
				b.doesNotFit(w, "The next version does not hold this machine, so this change cannot be saved.")
			}
		}
	}
	return nil
}

// releaseMachines is what a release records of each machine it covers.
func releaseMachines(r *snapshotReader, release string) ([]snapshotMachine, error) {
	var machines []snapshotMachine
	err := r.query(`SELECT r.machine, r.import_base_revision, coalesce(r.assignment_revision, ''),
			coalesce(m.name, ''), coalesce(r.machine_role, i.machine_role, '')
		FROM release_machine r JOIN machine m ON m.id = r.machine
			JOIN import_base_revision i ON i.id = r.import_base_revision
		WHERE r.release = $1 ORDER BY r.machine`,
		func(row *sql.Rows) error {
			var m snapshotMachine
			err := row.Scan(&m.machine, &m.importBase, &m.assignment, &m.name, &m.role)
			machines = append(machines, m)
			return err
		}, release)
	return machines, err
}

// newest is the machines of the next version before the waiting changes: each machine of the newest
// version as that composes it, and each with a waiting import. It takes the newest version's own texts
// of the wider places, and the authors so far.
func (v *nextVersion) newest(ctx context.Context, tx *sql.Tx, r *snapshotReader, saved bool, authors authorSet) ([]nextMachine, error) {
	current, err := r.clusterMachines()
	if err != nil {
		return nil, err
	}
	release, err := releaseMachines(r, v.base)
	if err != nil {
		return nil, err
	}
	imports := map[string]snapshotMachine{} // the import base and role of a waiting import
	err = r.query(`SELECT d.machine, d.import_base_revision, coalesce(i.machine_role, ''), i.author
		FROM cluster c JOIN draft_entry d ON d.draft = c.save_draft AND d.kind = 'import-base'
		JOIN import_base_revision i ON i.id = d.import_base_revision WHERE c.id = $1`, func(row *sql.Rows) error {
		var m snapshotMachine
		var author string
		err := row.Scan(&m.machine, &m.importBase, &m.role, &author)
		imports[m.machine] = m
		authors.add(m.machine, author)
		return err
	}, r.j.cluster)
	if err != nil {
		return nil, err
	}

	var out []nextMachine
	for _, m := range current {
		i := slices.IndexFunc(release, func(o snapshotMachine) bool { return o.machine == m.machine })
		_, waits := imports[m.machine]
		if i < 0 && !waits {
			continue
		}
		var n nextMachine
		if i >= 0 {
			m.importBase, m.assignment, m.role = release[i].importBase, release[i].assignment, release[i].role
			n.held, n.result, n.own = true, v.base, release[i].importBase
		}
		n.snapshotMachine = m
		out = append(out, n)
	}

	items := map[string][]placed{} // of a saved version, by machine
	if saved {
		if err := v.savedRecords(r, out, items, authors); err != nil {
			return nil, err
		}
	} else if v.base != "" {
		view, sel, err := releaseSelections(ctx, tx, v.base, release)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if m := &out[i]; m.held {
				m.view, m.sel = view, sel
				m.fragments = slices.DeleteFunc(sel.compose(view, m.assignment), func(frv string) bool { return frv == "" })
				m.profiles = map[string]string{}
				sel.walk(view, m.assignment, func(frv, profile, _ string) {
					if _, ok := m.profiles[frv]; !ok && profile != "" {
						m.profiles[frv] = profile
					}
				})
			}
		}
	}

	// What each machine of the version has at the wider places, which a machine new to it takes from.
	var version []snapshotMachine
	var shared [][3][]versionItem
	routes := make([][4][]versionItem, len(out)) // of each held machine, also its own
	for i := range out {
		m := &out[i]
		if !m.held {
			continue
		}
		if saved {
			// A save holds no two versions of a name in a machine, so none is left out here.
			if _, err := m.compose(ctx, tx, items[m.machine]); err != nil {
				return nil, err
			}
		}
		if err := m.read(ctx, tx, r.j.cluster); err != nil {
			return nil, err
		}
		at, own := m.routes(waitingItems{})
		version, shared = append(version, m.snapshotMachine), append(shared, at)
		routes[i] = [4][]versionItem{at[0], at[1], at[2], own}
	}
	if !saved {
		if err := publicationAuthors(r, out, routes, authors); err != nil {
			return nil, err
		}
	}

	var moved []nextMachine // imported with another role
	var movedRoutes [][4][]versionItem
	for i := range out {
		m := &out[i]
		imported, waits := imports[m.machine]
		if !waits {
			continue
		}
		before := m.role
		m.imported, m.importBase, m.role, m.own = true, imported.importBase, imported.role, imported.importBase
		m.typed = nil // a new import is what the machine says
		// A machine new to the version, and one of a saved version that is imported with another role,
		// takes the items of the wider places as the others of its role have them.
		if !m.held || saved && m.role != before {
			taken, left := takenBy(m.snapshotMachine, version, shared)
			m.notTaken = left
			for _, it := range items[m.machine] {
				if it.place == "machine" {
					taken = append(taken, it)
				}
			}
			refused, err := m.compose(ctx, tx, taken)
			if err != nil {
				return nil, err
			}
			for _, it := range refused {
				m.notTaken = append(m.notTaken, notTaken{revision: it.revision, profile: it.profile, place: it.place, holds: true})
			}
		}
		if err := m.read(ctx, tx, r.j.cluster); err != nil {
			return nil, err
		}
		if !saved && m.role != before {
			shared, own := m.routes(waitingItems{})
			moved = append(moved, *m)
			movedRoutes = append(movedRoutes, [4][]versionItem{shared[0], shared[1], shared[2], own})
		}
	}
	// The items of the role's place stand at the new role's one now, and their authors with them.
	if err := publicationAuthors(r, moved, movedRoutes, authors); err != nil {
		return nil, err
	}
	return out, nil
}

// takenBy decides what a machine that the newest version does not hold gets of the wider places
// (§3.8, "The result of a machine"): an item of a place that reaches it, where every machine of its own
// role in the version has that item, at that revision. Where the version holds no machine of its role,
// or it has none, every machine of the place must have it. The others are named, never left out in
// silence. shared is what each machine of version has at each wider place.
func takenBy(m snapshotMachine, version []snapshotMachine, shared [][3][]versionItem) (taken []placed, left []notTaken) {
	for p, place := range sharedPlaces {
		if place != "all" && place != m.role {
			continue
		}
		reaches := func(o snapshotMachine) bool { return place == "all" || o.role == place }
		role := func(o snapshotMachine) bool { return o.role == m.role }
		deciding := role
		if m.role == "" || !slices.ContainsFunc(version, role) {
			deciding = reaches
		}
		lists := make([][]versionItem, len(version))
		for i := range version {
			lists[i] = shared[i][p]
		}
		var seen []versionItem
		for _, item := range mergeOrders(version, slices.Clone(lists)) { // it empties the lists it is given
			if slices.ContainsFunc(seen, item.same) {
				continue
			}
			seen = append(seen, item.versionItem)
			profile := ""
			if item.Profile != nil {
				profile = *item.Profile
			}
			have, of := 0, 0
			for i, o := range version {
				if deciding(o) {
					of++
					if slices.ContainsFunc(lists[i], item.same) {
						have++
					}
				}
			}
			if of > 0 && have == of {
				taken = append(taken, placed{place: place, revision: item.Revision, profile: profile})
			} else {
				left = append(left, notTaken{revision: item.Revision, profile: profile, place: place, have: have, of: of})
			}
		}
	}
	return taken, left
}

// savedRecords reads what a saved version stores of its places and of the machines out that it holds.
func (v *nextVersion) savedRecords(r *snapshotReader, out []nextMachine, items map[string][]placed, authors authorSet) error {
	var all []placed
	err := r.query(`SELECT place, coalesce(machine, ''), fragment_revision, coalesce(profile_revision, ''), machines
		FROM version_item WHERE release = $1 ORDER BY place, machine, position`, func(row *sql.Rows) error {
		var i placed
		err := row.Scan(&i.place, &i.machine, &i.revision, &i.profile, &i.machines)
		all = append(all, i)
		return err
	}, v.base)
	if err != nil {
		return err
	}
	texts, typed := map[string]string{}, map[string][]places.Key{} // by place, a machine by its identifier
	err = r.query(`SELECT place, coalesce(machine, ''), own_text, typed FROM version_text WHERE release = $1`,
		func(row *sql.Rows) error {
			var place, machine, own string
			var doc []byte
			if err := row.Scan(&place, &machine, &own, &doc); err != nil {
				return err
			}
			keys, err := typedKeys(doc)
			texts[placeKey(place, machine)], typed[placeKey(place, machine)] = own, keys
			return err
		}, v.base)
	if err != nil {
		return err
	}
	for p, place := range sharedPlaces {
		v.places[p].own, v.places[p].typed = texts[place], typed[place]
	}
	err = r.query(`SELECT place, coalesce(machine, ''), principal FROM version_author WHERE release = $1`, func(row *sql.Rows) error {
		var place, machine, principal string
		err := row.Scan(&place, &machine, &principal)
		authors.add(placeKey(place, machine), principal)
		return err
	}, v.base)
	if err != nil {
		return err
	}
	return r.query(`SELECT machine, text_order, coalesce(result_release, ''), coalesce(result_text, ''), not_compared
		FROM version_machine WHERE release = $1`, func(row *sql.Rows) error {
		var machine, result, text string
		var order []string
		var notCompared bool
		if err := row.Scan(&machine, &order, &result, &text, &notCompared); err != nil {
			return err
		}
		i := slices.IndexFunc(out, func(m nextMachine) bool { return m.machine == machine })
		if i < 0 {
			return nil
		}
		m := &out[i]
		m.result, m.resultText, m.notCompared = result, text, notCompared
		if own := texts[machine]; own != "" {
			m.own, m.typed = own, typed[machine]
		}
		// The first of the order is the own text; the rest stand where the places hold them for this machine.
		for _, revision := range order[1:] {
			for _, it := range all {
				if it.revision == revision && slices.Contains(it.machines, machine) {
					items[machine] = append(items[machine], it)
				}
			}
		}
		return nil
	}, v.base)
}

// typedKeys reads version_text.typed: the places of settings, never a value.
func typedKeys(doc []byte) ([]places.Key, error) {
	var stored []struct {
		Document string `json:"document"`
		Pointer  string `json:"pointer"`
	}
	if err := json.Unmarshal(doc, &stored); err != nil {
		return nil, fmt.Errorf("typed settings: %w", err)
	}
	var out []places.Key
	for _, k := range stored {
		out = append(out, places.Key{Document: k.Document, Pointer: k.Pointer})
	}
	return out, nil
}

// compose gives a machine that has no assignment to compose from the selections that say the same as
// items, its items in the order of its texts: so a waiting attach and detach read it as any machine.
// It answers those of the wider places that it left out, so that the machine keeps what it holds itself.
func (m *nextMachine) compose(ctx context.Context, tx *sql.Tx, items []placed) ([]placed, error) {
	var fragments, profiles []string
	for _, it := range items {
		fragments = append(fragments, it.revision)
		if it.profile != "" {
			profiles = append(profiles, it.profile)
		}
	}
	key := "version:" + m.machine
	view := &snapshotReader{ctx: ctx, tx: tx, states: map[string]map[string]sourceState{"fragment": {}, "profile": {}}}
	sel := selections{profiles: map[string][]string{}, fragments: map[string]map[string][]string{key: {}},
		pins: map[string][]string{}, named: map[string]string{}, revisions: map[string][2]string{},
		shared: map[string]bool{}, heads: map[string]sharedHead{}}
	err := view.query(`SELECT v.id, v.name, v.cluster IS NULL, p.fragment_revision FROM profile_revision v
		JOIN profile_revision_fragment p ON p.revision = v.id WHERE v.id = ANY ($1) ORDER BY v.id, p.position`,
		func(row *sql.Rows) error {
			var prv, name, frv string
			var shared bool
			err := row.Scan(&prv, &name, &shared, &frv)
			sel.named[prv], sel.shared[prv] = name, shared
			sel.pins[prv] = append(sel.pins[prv], frv)
			fragments = append(fragments, frv)
			return err
		}, profiles)
	if err != nil {
		return nil, err
	}
	err = view.query(`SELECT id, name, layer, cluster IS NULL FROM fragment_revision WHERE id = ANY ($1)`, func(row *sql.Rows) error {
		var frv, name, layer string
		var shared bool
		err := row.Scan(&frv, &name, &layer, &shared)
		sel.revisions[frv], sel.shared[frv] = [2]string{name, layer}, shared
		return err
	}, fragments)
	if err != nil {
		return nil, err
	}
	m.assignment, m.view, m.profiles, m.at = key, view, map[string]string{}, map[string][]places.Place{}
	m.fragments, m.via = nil, map[[2]string][]places.Place{}
	// second says whether it would give the machine another version of a fragment or of a profile
	// beside one that it holds itself.
	second := func(it placed) bool {
		return it.place != "machine" && slices.ContainsFunc(items, func(own placed) bool {
			return own.place == "machine" && (own.revision != it.revision && sel.revisions[own.revision][0] == sel.revisions[it.revision][0] ||
				own.profile != "" && it.profile != "" && own.profile != it.profile && sel.named[own.profile] == sel.named[it.profile])
		})
	}
	var refused []placed
	for _, it := range items {
		if second(it) {
			refused = append(refused, it)
			continue
		}
		frv, name, layer := it.revision, sel.revisions[it.revision][0], sel.revisions[it.revision][1]
		at := placeOfRow(it.place, m.machine)
		if !slices.Contains(m.at[frv], at) {
			m.at[frv] = append(m.at[frv], at)
		}
		if !slices.Contains(m.fragments, frv) {
			m.fragments = append(m.fragments, frv)
		}
		route := [2]string{frv, sel.named[it.profile]} // "" where no profile brings it
		m.via[route] = append(m.via[route], at)
		if it.profile != "" {
			// Only a kept item says which revision stands for the name.
			view.states["profile"][sel.named[it.profile]] = sourceState{revision: it.profile}
			if profile := sel.named[it.profile]; !slices.Contains(sel.profiles[key], profile) {
				sel.profiles[key] = append(sel.profiles[key], profile)
			}
			m.profiles[frv] = sel.named[it.profile]
		} else if !slices.Contains(sel.fragments[key][layer], name) {
			view.states["fragment"][name] = sourceState{revision: frv}
			sel.fragments[key][layer] = append(sel.fragments[key][layer], name)
		}
	}
	m.sel = sel
	return refused, nil
}

// read reads the texts that the machine composes.
func (m *nextMachine) read(ctx context.Context, tx *sql.Tx, cluster string) error {
	r := &snapshotReader{ctx: ctx, tx: tx, j: publishJob{cluster: cluster}}
	sources, err := r.readRevisions(slices.Concat([]string{m.importBase}, m.fragments))
	if err != nil {
		return err
	}
	m.sources = sources
	_, _, err = r.pinCAKey(sources) // a cluster with no first key keeps the key without a version
	return err
}

// ownAndLibrary is the machine's own text and, after it, the library texts. One that cannot be read
// for a bound is passed over only where gone holds it: the waiting changes take it away.
func (m *nextMachine) ownAndLibrary(gone map[string]bool) ([]placedText, error) {
	r := &snapshotReader{ctx: m.view.ctx, tx: m.view.tx}
	sources, err := r.readRevisions([]string{m.own})
	if err != nil {
		return nil, err
	}
	first, err := revisionText(m.own, sources[m.own])
	if err != nil {
		return nil, fmt.Errorf("machine %s: %w", m.machine, err)
	}
	on := places.Machine{Name: m.machine, Role: m.role}
	first.Own, first.At = true, places.Place{Kind: places.One, Name: m.machine}
	out := []placedText{first}
	for _, frv := range m.fragments {
		t, err := revisionText(frv, m.sources[frv])
		if isOverBounds(err) && gone[frv] {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, at := range m.standsAt(frv, on) {
			t.At = at
			out = append(out, t)
		}
	}
	return out, nil
}

// routes is the items of the machine with the waiting changes in them, by the place each stands at:
// one of the wider ones, or the machine's own. Each is there once for every profile that brings it,
// and once where it stands by itself: a detach of one leaves it by the others.
func (m *nextMachine) routes(items waitingItems) (shared [3][]versionItem, own []versionItem) {
	on := places.Machine{Name: m.machine, Role: m.role}
	stored := []placedText{{}}
	for _, frv := range m.fragments {
		for _, at := range m.standsAt(frv, on) {
			stored = append(stored, placedText{revision: frv, name: m.sources[frv].name, profile: m.profiles[frv], Text: places.Text{At: at}})
		}
	}
	texts, _, _ := items.apply(stored)
	direct, brings := items.direct, items.brings
	if len(items.rows) == 0 {
		direct, brings = map[broughtAt]bool{}, map[broughtAt][]string{}
		m.sel.walk(m.view, m.assignment, func(frv, profile, _ string) {
			for _, at := range m.routeAt(frv, profile, on) {
				if text := (broughtAt{frv, at}); profile == "" {
					direct[text] = true
				} else if !slices.Contains(brings[text], profile) {
					brings[text] = append(brings[text], profile)
				}
			}
		})
	}
	// The profile revision that a profile's name stands for: a waiting attach of it, else the stored one.
	revision := func(profile string) string {
		for _, row := range items.rows {
			h := items.heads[row.id]
			if row.act == "attach" && h.kind == "profile" && h.name == profile && !slices.Contains(items.refused, row) {
				return row.itemRevision
			}
		}
		return m.view.states["profile"][profile].revision
	}
	for _, t := range texts[1:] {
		var list []versionItem
		if direct[broughtAt{t.revision, t.At}] {
			list = append(list, versionItem{Fragment: t.name, Revision: t.revision})
		}
		for _, profile := range brings[broughtAt{t.revision, t.At}] {
			prv := revision(profile)
			list = append(list, versionItem{Fragment: t.name, Revision: t.revision, Profile: &prv})
		}
		p := sharedPlaceAt(t.At)
		for _, item := range list {
			if p < 0 {
				own = appendNew(own, item)
			} else {
				shared[p] = appendNew(shared[p], item)
			}
		}
	}
	return shared, own
}

// sharedPlaceAt is the index of at among the wider places, -1 for the machine's own.
func sharedPlaceAt(at places.Place) int {
	switch at.Kind {
	case places.All:
		return 0
	case places.Role:
		// A machine whose role is not recorded keeps the fragment as its own.
		return slices.Index(sharedPlaces[:], at.Name)
	}
	return -1
}

func appendNew(list []versionItem, item versionItem) []versionItem {
	if slices.ContainsFunc(list, item.same) {
		return list
	}
	return append(list, item)
}

// publicationAuthors is who wrote what the places of a release that a publication made hold: the
// authors of its sources, of the profiles that bring them and of the assignments that attached them.
// routes is each machine's items, by wider place and, last, its own.
func publicationAuthors(r *snapshotReader, machines []nextMachine, routes [][4][]versionItem, authors authorSet) error {
	var revisions []string
	for i, m := range machines {
		if !m.held {
			continue
		}
		revisions = append(revisions, m.importBase, m.assignment)
		for _, items := range routes[i] {
			for _, item := range items {
				revisions = append(revisions, item.Revision)
				if item.Profile != nil {
					revisions = append(revisions, *item.Profile)
				}
			}
		}
	}
	by, err := revisionAuthors(r, revisions)
	if err != nil {
		return err
	}
	for i, m := range machines {
		if !m.held {
			continue
		}
		authors.add(m.machine, by[m.importBase], by[m.assignment])
		for p, items := range routes[i] {
			place := m.machine
			if p < len(sharedPlaces) {
				place = sharedPlaces[p]
			}
			for _, item := range items {
				authors.add(place, by[item.Revision], by[m.assignment])
				if item.Profile != nil {
					authors.add(place, by[*item.Profile])
				}
			}
		}
	}
	return nil
}

// revisionAuthors is who wrote each of the stored revisions.
func revisionAuthors(r *snapshotReader, revisions []string) (map[string]string, error) {
	by := map[string]string{}
	err := r.query(`SELECT id, author FROM import_base_revision WHERE id = ANY ($1)
		UNION ALL SELECT id, author FROM assignment_revision WHERE id = ANY ($1)
		UNION ALL SELECT id, author FROM fragment_revision WHERE id = ANY ($1)
		UNION ALL SELECT id, author FROM profile_revision WHERE id = ANY ($1)`, func(row *sql.Rows) error {
		var revision, author string
		err := row.Scan(&revision, &author)
		by[revision] = author
		return err
	}, revisions)
	return by, err
}

// shownNames reads the name each item of the version is shown under.
func (v *nextVersion) shownNames(r *snapshotReader) error {
	var revisions []string
	add := func(items []versionPlaceItem) {
		for _, i := range items {
			revisions = append(revisions, i.Revision)
			if i.Profile != nil {
				revisions = append(revisions, *i.Profile)
			}
		}
	}
	for _, p := range v.places {
		add(p.items)
	}
	for _, m := range v.machines {
		add(m.items)
		for _, n := range m.notTaken {
			revisions = append(revisions, n.revision, n.profile)
		}
	}
	return r.query(`SELECT f.id, coalesce(h.shown_name, h.name) FROM fragment_revision f
			JOIN fragment h ON h.owner = f.owner AND h.name = f.name WHERE f.id = ANY ($1)
		UNION ALL SELECT p.id, coalesce(h.shown_name, h.name) FROM profile_revision p
			JOIN profile h ON h.owner = p.owner AND h.name = p.name WHERE p.id = ANY ($1)`, func(row *sql.Rows) error {
		var revision, name string
		err := row.Scan(&revision, &name)
		v.names[revision] = name
		return err
	}, revisions)
}

// authorSet is the authors by place: a wider place's word, or a machine's identifier.
type authorSet map[string]map[string]bool

func (a authorSet) add(place string, principals ...string) {
	for _, p := range principals {
		if p == "" {
			continue
		}
		if a[place] == nil {
			a[place] = map[string]bool{}
		}
		a[place][p] = true
	}
}

func (a authorSet) of(place string) []string { return slices.Sorted(maps.Keys(a[place])) }

// placeKey names a place in one word: a machine's by its identifier.
func placeKey(place, machine string) string {
	if place == "machine" {
		return machine
	}
	return place
}

// distinctChanges is blocked with each change once: a row of a wider place is judged at every machine.
func distinctChanges(blocked []comparisonBlocked) []comparisonBlocked {
	seen := map[string]bool{}
	return slices.DeleteFunc(blocked, func(b comparisonBlocked) bool {
		again := seen[b.Change]
		seen[b.Change] = true
		return again
	})
}

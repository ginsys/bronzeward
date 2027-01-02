package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/places"
)

// Attach and detach of a fragment or a profile as a change that waits (persistence-api.md §3.7).

// checkItem is check for a body that names an item of the library or an act that takes one.
func (in *changeInput) checkItem() error {
	item, prefix := in.Fragment, id.Fragment
	if item == nil {
		item, prefix = in.Profile, id.Profile
	}
	revision := id.FragmentRevision
	if in.Fragment == nil {
		revision = id.ProfileRevision
	}
	switch {
	case in.Act != "attach" && in.Act != "detach":
		return errors.New("fragment, profile and revision are given with attach and detach only")
	case (in.Fragment == nil) == (in.Profile == nil):
		return errors.New("exactly one of fragment and profile is given")
	case id.MustHave(*item, prefix) != nil:
		return errors.New("fragment or profile is its identifier")
	case (in.Act == "attach") != (in.Revision != nil):
		return errors.New("revision is given with attach, and only with it")
	case in.Revision != nil && id.MustHave(*in.Revision, revision) != nil:
		return errors.New("revision is a revision of the fragment or profile")
	case in.Document != nil || in.Pointer != nil || in.Value.Size() > 0 || in.Card != nil || in.Addresses != nil ||
		in.Gateways != nil || in.DHCP != nil || in.Was != nil:
		return errors.New("attach and detach take no setting and no card")
	}
	return nil
}

// itemHead is a fragment or profile head, the cluster's own or the library's.
type itemHead struct {
	kind, id, name string // kind is "fragment" or "profile"
	shared         bool
	current        *string // the revision the head holds, nil once removed
}

// readItemHead reads a head that the cluster can name: its own or the library's.
func readItemHead(ctx context.Context, tx *sql.Tx, cluster, kind, head string) (itemHead, error) {
	h := itemHead{kind: kind, id: head}
	err := tx.QueryRowContext(ctx, `SELECT name, cluster IS NULL, head_revision_id FROM `+kind+`
		WHERE id = $1 AND (cluster IS NULL OR cluster = $2)`, head, cluster).Scan(&h.name, &h.shared, &h.current)
	if errors.Is(err, sql.ErrNoRows) {
		err = refuse(http.StatusNotFound, "not-found", "no such "+kind+" in this cluster or in the library")
	}
	return h, err
}

// number is the number of a revision of the head, not found for a revision of another name or owner.
func (h itemHead) number(ctx context.Context, tx *sql.Tx, cluster, revision string) (n int, err error) {
	owner := cluster
	if h.shared {
		owner = "library"
	}
	err = tx.QueryRowContext(ctx, `SELECT number FROM `+h.kind+`_revision WHERE id = $1 AND owner = $2 AND name = $3`,
		revision, owner, h.name).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		err = refuse(http.StatusNotFound, "not-found", "no such revision of this "+h.kind)
	}
	return n, err
}

// takes says whether revision of the head may be attached: of a shared name what a cluster may adopt,
// of the cluster's own only the revision that the head holds, and of its own profile only one whose
// pins of the cluster's own fragments are what their heads hold.
func (h itemHead) takes(ctx context.Context, tx *sql.Tx, revision string) error {
	if h.shared {
		return adoptable(ctx, tx, h.kind, h.id, h.name, h.current, revision)
	}
	stale := func(detail string) error {
		return refuse(http.StatusUnprocessableEntity, "validation-failed", detail).
			with("rule", "revision-not-current").with("path", "revision")
	}
	if h.current == nil || *h.current != revision {
		return stale("only the revision that this " + h.kind + " of the cluster holds now can be attached")
	}
	if h.kind != "profile" {
		return nil
	}
	// The pinned heads are not locked: the comparison reads a row again.
	var moved string
	switch err := tx.QueryRowContext(ctx, `SELECT f.name FROM profile_revision_fragment p
		JOIN fragment_revision f ON f.id = p.fragment_revision
		WHERE p.revision = $1 AND `+movedPin+` ORDER BY p.position LIMIT 1`, revision).Scan(&moved); {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	}
	return stale("this profile pins the fragment " + moved + " at another revision than the cluster's own " + moved +
		" holds now; save the profile with the newer version first")
}

// movedPin is the condition on the fragment revision f of a pin: it is the cluster's own, and its
// head does not hold it. A pin of a library fragment is not judged.
const movedPin = `f.cluster IS NOT NULL AND NOT EXISTS (SELECT FROM fragment k
	WHERE k.owner = f.owner AND k.name = f.name AND k.head_revision_id = f.id)`

// adoptable says whether a cluster may take revision of a shared name, whose head is at current
// (§3.1.1), for an adoption and for an attach.
func adoptable(ctx context.Context, tx *sql.Tx, kind, head, name string, current *string, revision string) error {
	invalid := func(detail string) *refusal {
		return refuse(http.StatusUnprocessableEntity, "validation-failed", detail).with("path", "revision")
	}
	if current == nil {
		return invalid("the library holds no revision of this name to adopt").
			with("rule", "library-removed").with("kind", kind).with("name", name)
	}
	// A revision no publication wrote can carry another layer than the head's (two drafts that
	// introduced the name), which the name does not keep.
	query := `SELECT true, false FROM profile_revision WHERE id = $1 AND cluster IS NULL AND name = $2 AND $3 <> ''`
	if kind == "fragment" {
		query = `SELECT r.layer = h.layer, EXISTS (SELECT FROM fragment_reference f WHERE f.revision = r.id)
			FROM fragment_revision r JOIN fragment h ON h.id = $3 WHERE r.id = $1 AND r.cluster IS NULL AND r.name = $2`
	}
	var layered, referencing bool
	switch err := tx.QueryRowContext(ctx, query, revision, name, head).Scan(&layered, &referencing); {
	case errors.Is(err, sql.ErrNoRows):
		return invalid("revision must be a revision of this shared name").with("revision", revision)
	case err != nil:
		return err
	case !layered:
		return invalid("the revision is in another layer than its name").with("revision", revision)
	case referencing:
		return invalid("a shared revision with a secret reference cannot be adopted").with("rule", "library-reference")
	}
	if kind == "profile" {
		// A revision no publication wrote was never held to its pins. Publication records each pin
		// under its fragment's shared head, a removed one included, so each name needs one. A head
		// is never deleted (§3.1), so this need not be checked again.
		var headless string
		switch err := tx.QueryRowContext(ctx, `SELECT f.name FROM profile_revision_fragment p
			JOIN fragment_revision f ON f.id = p.fragment_revision
			WHERE p.revision = $1 AND NOT EXISTS (SELECT FROM fragment h WHERE h.owner = 'library' AND h.name = f.name)
			ORDER BY p.position LIMIT 1`, revision).Scan(&headless); {
		case err == nil:
			return invalid("the profile pins a fragment the library has never published").
				with("revision", revision).with("fragment", headless)
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
	}
	return nil
}

// shareMachine reports whether a machine is in both places, each as a row holds it. roles is the
// recorded role of each machine.
func shareMachine(place, machine, other, otherMachine string, roles map[string]string) bool {
	switch {
	case place == "all" || other == "all":
		return true
	case place == "machine" && other == "machine":
		return machine == otherMachine
	case place == "machine":
		return roles[machine] == other
	case other == "machine":
		return roles[otherMachine] == place
	}
	return place == other
}

// clusterRoles reads the cluster's states and its machines with their recorded roles.
func clusterRoles(ctx context.Context, tx *sql.Tx, cluster string) (*snapshotReader, []snapshotMachine, map[string]string, error) {
	r := &snapshotReader{ctx: ctx, tx: tx, j: publishJob{cluster: cluster}}
	if err := r.readStates(); err != nil {
		return nil, nil, nil, err
	}
	machines, err := r.clusterMachines()
	if err != nil {
		return nil, nil, nil, err
	}
	roles := map[string]string{}
	for i, m := range machines {
		roles[m.machine] = m.role
		machines[i].assignment = r.states["assignment"][m.machine].revision
	}
	return r, machines, roles, nil
}

// writeItem is writeChange for attach and detach. It reads no text of a machine, so it asks no more
// than the route does: `author` on the cluster.
func writeItem(ctx context.Context, tx *sql.Tx, q *request, in *changeInput, cluster, place, machine string, revision int64) (result, error) {
	kind, item := "fragment", in.Fragment
	if item == nil {
		kind, item = "profile", in.Profile
	}
	// The head is held until the write ends, so that a save, a taking out or a publication of the name
	// waits, or is waited for and then read.
	if _, err := tx.ExecContext(ctx, `SELECT FROM `+kind+` WHERE id = $1 AND (cluster IS NULL OR cluster = $2) FOR SHARE`,
		*item, cluster); err != nil {
		return result{}, err
	}
	h, err := readItemHead(ctx, tx, cluster, kind, *item)
	if err != nil {
		return result{}, err
	}
	b := changeBody{Place: place, Machine: machine, Act: in.Act, Fragment: in.Fragment, Profile: in.Profile, ItemRevision: in.Revision,
		ItemName: &h.name, Author: q.principal.ID, Revision: revision}
	if in.Revision != nil {
		n, err := h.number(ctx, tx, cluster, *in.Revision)
		if err != nil {
			return result{}, err
		}
		b.ItemRevisionNumber = &n
		if err := h.takes(ctx, tx, *in.Revision); err != nil {
			return result{}, err
		}
	}
	var same *changeBody
	var row changeBody
	err = tx.QueryRowContext(ctx, `SELECT id, author, at, revision FROM waiting_change
		WHERE cluster = $1 AND place = $2 AND coalesce(machine, '') = $3 AND `+kind+` = $4`, cluster, place, machine, h.id).
		Scan(&row.ID, &row.Author, &row.At, &row.Revision)
	switch {
	case err == nil:
		row.At, same = row.At.UTC(), &row
	case !errors.Is(err, sql.ErrNoRows):
		return result{}, err
	}
	if err := unmoved(same, in.BaseRevision); err != nil {
		return result{}, err
	}
	r, machines, roles, err := clusterRoles(ctx, tx, cluster)
	if err != nil {
		return result{}, err
	}
	other, err := rowOfName(ctx, tx, cluster, place, machine, h, roles)
	if err != nil {
		return result{}, err
	}
	if other != "" {
		return result{}, refuse(http.StatusConflict, "conflict",
			"a change that waits holds a "+h.kind+" of this name for a machine of this place; undo it first").
			with("rule", "overlaps").with("change", other)
	}
	// Two profiles that bring two versions are both taken: the comparison blocks them.
	if in.Revision != nil && kind == "fragment" {
		machines = slices.DeleteFunc(machines, func(m snapshotMachine) bool {
			return !shareMachine(place, machine, "machine", m.machine, roles)
		})
		if err := comesWithProfile(ctx, tx, r, machines, roles, h.name, *in.Revision); err != nil {
			return result{}, err
		}
	}
	return storeChange(ctx, tx, cluster, same, b, "")
}

// rowOfName is a row, other than the one of h at the place, of an item of h's kind and name at a place
// that shares a machine with this one, "" for none. The cluster's own name and the library's count as one.
func rowOfName(ctx context.Context, tx *sql.Tx, cluster, place, machine string, h itemHead, roles map[string]string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT w.id, w.place, coalesce(w.machine, ''), h.id FROM waiting_change w
		JOIN `+h.kind+` h ON h.id = w.`+h.kind+`
		WHERE w.cluster = $1 AND h.name = $2 AND (h.cluster IS NULL OR h.cluster = $1)
		ORDER BY w.place, w.machine, h.id`, cluster, h.name)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var change, at, on, head string
		if err := rows.Scan(&change, &at, &on, &head); err != nil {
			return "", err
		}
		if (at != place || on != machine || head != h.id) && shareMachine(place, machine, at, on, roles) {
			return change, nil
		}
	}
	return "", rows.Err()
}

// comesWithProfile refuses a version of a fragment where a profile brings another one of its name to
// one of the machines: a stored one that no waiting row replaces or detaches, or one that waits to be
// attached. A row that the write would no longer take counts as the comparison counts it: it brings
// and replaces nothing, and a detach of its name beside it is not applied.
func comesWithProfile(ctx context.Context, tx *sql.Tx, r *snapshotReader, machines []snapshotMachine, roles map[string]string,
	name, revision string) error {
	type waiting struct {
		place, machine, act, revision, head string
		item                                itemHead
		fits                                bool
	}
	var rows []waiting
	// Ordered by name, so that the refusal names the same profile whichever row was written first.
	if err := r.query(`SELECT w.place, coalesce(w.machine, ''), w.act, coalesce(w.item_revision, ''), h.id
		FROM waiting_change w JOIN profile h ON h.id = w.profile
		WHERE w.cluster = $1 AND (h.cluster IS NULL OR h.cluster = $1) ORDER BY h.name, w.place, w.machine`, func(row *sql.Rows) error {
		var w waiting
		err := row.Scan(&w.place, &w.machine, &w.act, &w.revision, &w.head)
		rows = append(rows, w)
		return err
	}, r.j.cluster); err != nil {
		return err
	}
	for i, w := range rows {
		h, err := readItemHead(ctx, tx, r.j.cluster, "profile", w.head)
		if err != nil {
			return err
		}
		rows[i].item = h
		if w.act != "attach" {
			continue
		}
		var no *refusal
		err = h.takes(ctx, tx, w.revision)
		if err != nil && !errors.As(err, &no) {
			return err
		}
		rows[i].fits = err == nil
	}
	sel, _, err := r.loadSelections(machines)
	if err != nil {
		return err
	}
	type route struct{ profile, revision string }
	var routes []route
	for _, m := range machines {
		reach := slices.DeleteFunc(slices.Clone(rows), func(w waiting) bool {
			return !shareMachine(w.place, w.machine, "machine", m.machine, roles)
		})
		not := map[string]bool{} // the stored profiles that the machine would not keep
		attached := map[string]bool{}
		for _, w := range reach {
			if w.act != "attach" {
				continue
			}
			attached[w.item.name] = true
			if w.fits {
				not[w.item.name], routes = true, append(routes, route{w.item.name, w.revision})
			}
		}
		for _, w := range reach {
			if w.act == "detach" && !attached[w.item.name] && sel.shared[r.states["profile"][w.item.name].revision] == w.item.shared {
				not[w.item.name] = true
			}
		}
		for _, profile := range sel.profiles[m.assignment] {
			if !not[profile] {
				routes = append(routes, route{profile, r.states["profile"][profile].revision})
			}
		}
	}
	revisions := make([]string, len(routes))
	for i, x := range routes {
		revisions[i] = x.revision
	}
	heads := map[string]string{} // by each of those revisions that brings another version, its profile's head
	if err := r.query(`SELECT p.revision, h.id FROM profile_revision_fragment p
		JOIN fragment_revision f ON f.id = p.fragment_revision
		JOIN profile_revision v ON v.id = p.revision JOIN profile h ON h.owner = v.owner AND h.name = v.name
		WHERE p.revision = ANY ($1) AND f.name = $2 AND f.id <> $3`, func(row *sql.Rows) error {
		var prv, head string
		err := row.Scan(&prv, &head)
		heads[prv] = head
		return err
	}, revisions, name, revision); err != nil {
		return err
	}
	for _, x := range routes {
		if head, ok := heads[x.revision]; ok {
			return refuse(http.StatusConflict, "conflict", "the profile "+x.profile+" brings another version of "+name+
				" to a machine of this place; attach a newer "+x.profile+" or detach it").
				with("rule", "comes-with-profile").with("profile", map[string]string{"id": head, "name": x.profile})
		}
	}
	return nil
}

// attachedAt is the revisions that waiting rows attach to a machine of the place and that hold a
// reference.
func attachedAt(ctx context.Context, tx *sql.Tx, cluster, place, machine string, roles map[string]string) ([]string, error) {
	// Only a revision with a row in fragment_reference holds a reference: no other text is read. A row
	// brings one only while the write would take it (takes): a fragment's of the cluster's own head, while
	// that holds it, never a shared one; every pin of a profile's, whoever owns it.
	rows, err := tx.QueryContext(ctx, `SELECT w.place, coalesce(w.machine, ''), w.item_revision FROM waiting_change w
		JOIN fragment h ON h.id = w.fragment AND h.head_revision_id = w.item_revision
		WHERE w.cluster = $1 AND w.act = 'attach' AND h.cluster = $1
			AND EXISTS (SELECT 1 FROM fragment_reference x WHERE x.revision = w.item_revision)
		UNION ALL
		SELECT w.place, coalesce(w.machine, ''), q.fragment_revision FROM waiting_change w
		JOIN profile h ON h.id = w.profile JOIN profile_revision_fragment q ON q.revision = w.item_revision
		WHERE w.cluster = $1 AND w.act = 'attach'
			AND (h.cluster IS NULL AND h.head_revision_id IS NOT NULL OR h.cluster = $1 AND h.head_revision_id = w.item_revision)
			AND NOT EXISTS (SELECT FROM profile_revision_fragment p JOIN fragment_revision f ON f.id = p.fragment_revision
				WHERE p.revision = w.item_revision AND `+movedPin+`)
			AND EXISTS (SELECT 1 FROM fragment_reference x WHERE x.revision = q.fragment_revision)
		ORDER BY 3`, cluster)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var at, on, frv string
		if err := rows.Scan(&at, &on, &frv); err != nil {
			return nil, err
		}
		if shareMachine(place, machine, at, on, roles) {
			out = append(out, frv)
		}
	}
	return out, rows.Err()
}

// broughtAt is a fragment revision at a place, as one of a machine's texts has it.
type broughtAt struct {
	revision string
	at       places.Place
}

// waitingItems is what the attaches and detaches that reach one machine do to its stored texts.
type waitingItems struct {
	rows     []*waitingRow // the item rows, in the order of the list
	heads    map[string]itemHead
	attach   map[string][]placedText // by change, the texts that its row attaches, in composition order
	composed []string                // the stored revisions, in the order that the sources which stay compose
	brings   map[broughtAt][]string  // by text, the profiles that bring it with the rows, in composition order
	direct   map[broughtAt]bool      // the texts that stand by themselves with the rows
	gone     map[string]bool         // the stored revisions that no source keeps
	refused  []*waitingRow           // rows that the write would no longer take
	overSize bool                    // an attached text is over a bound, and cannot be read
}

// itemsOf reads what the item rows name, and puts into each row the settings that it touches: those
// of the texts it attaches and takes away, never one of the machine's own text. A stored version
// stays while a source holds it: a name of the assignment, or a profile. A row about a fragment takes
// the first away and a row about a profile that profile, never what another row attaches, so the rows
// do the same in every order.
func itemsOf(ctx context.Context, tx *sql.Tx, cluster string, m standingMachine, rows []waitingRow) (waitingItems, error) {
	w := waitingItems{heads: map[string]itemHead{}, attach: map[string][]placedText{}, composed: m.fragments,
		brings: map[broughtAt][]string{}, direct: map[broughtAt]bool{}, gone: map[string]bool{}}
	for i := range rows {
		if rows[i].isItem() {
			w.rows = append(w.rows, &rows[i])
		}
	}
	if len(w.rows) == 0 {
		return w, nil
	}
	r := &snapshotReader{ctx: ctx, tx: tx, j: publishJob{cluster: cluster}}
	pins := map[string][]string{} // by the revision that a row attaches, the fragment revisions that it brings
	var profiles []string
	names := map[[2]string]bool{} // kind and name of those that a row attaches
	for _, row := range w.rows {
		kind, item := "fragment", row.fragment
		if item == "" {
			kind, item = "profile", row.profile
		}
		var no *refusal
		h, err := readItemHead(ctx, tx, cluster, kind, item)
		if errors.As(err, &no) {
			w.refused = append(w.refused, row)
			continue
		}
		if err != nil {
			return w, fmt.Errorf("change %s: %w", row.id, err)
		}
		w.heads[row.id] = h
		if row.act == "attach" {
			names[[2]string{kind, h.name}] = true // also of a row that does not fit: the write counts it
			err := h.takes(ctx, tx, row.itemRevision)
			if errors.As(err, &no) {
				w.refused = append(w.refused, row)
				continue
			}
			if err != nil {
				return w, err
			}
			if kind == "profile" {
				profiles = append(profiles, row.itemRevision)
			} else {
				pins[row.itemRevision] = []string{row.itemRevision}
			}
		}
	}
	// A detach can reach the machine beside an attach of its name, once a role is recorded after both
	// were written. The write would not take the two, and the attach takes every other version away.
	for _, row := range w.rows {
		if h, ok := w.heads[row.id]; ok && row.act == "detach" && names[[2]string{h.kind, h.name}] {
			w.refused = append(w.refused, row)
		}
	}
	// A profile's pins stand by layer and then by position.
	layers := map[string]int{}
	if err := r.query(`SELECT p.revision, p.fragment_revision, f.layer FROM profile_revision_fragment p
		JOIN fragment_revision f ON f.id = p.fragment_revision WHERE p.revision = ANY ($1) ORDER BY p.revision, p.position`,
		func(row *sql.Rows) error {
			var prv, frv, layer string
			err := row.Scan(&prv, &frv, &layer)
			pins[prv], layers[frv] = append(pins[prv], frv), slices.Index(fragmentLayers, layer)
			return err
		}, profiles); err != nil {
		return w, err
	}
	for _, prv := range profiles {
		slices.SortStableFunc(pins[prv], func(a, b string) int { return cmp.Compare(layers[a], layers[b]) })
	}
	sources, err := r.readRevisions(slices.Concat(slices.Collect(maps.Values(pins))...))
	if err != nil {
		return w, err
	}
	if _, _, err = r.pinCAKey(sources); err != nil {
		return w, err
	}
	on := places.Machine{Name: m.machine, Role: m.role}
	taking := slices.DeleteFunc(slices.Clone(w.rows), func(row *waitingRow) bool {
		_, read := w.heads[row.id]
		return !read || slices.Contains(w.refused, row)
	})
	// cuts is whether row takes away the route by which the machine composes frv, as walk gives it.
	cuts := func(row *waitingRow, frv, profile, selected string) bool {
		h := w.heads[row.id]
		if h.kind == "fragment" {
			// Of an attached name every other version goes, of a detached item its own.
			return selected == h.name && (row.act == "attach" && frv != row.itemRevision || row.act == "detach" && m.sel.shared[frv] == h.shared)
		}
		if profile != h.name {
			return false
		}
		prv := m.view.states["profile"][profile].revision
		if row.act == "detach" {
			return m.sel.shared[prv] == h.shared
		}
		// Another revision takes the profile's place. A pin that both hold and that stands at the row's
		// place already stays as it is.
		return prv != row.itemRevision && (!slices.Contains(pins[row.itemRevision], frv) ||
			!slices.Contains(m.standsAt(frv, on), placeOfRow(row.place, m.machine)))
	}
	if m.importBase != "" {
		view, sel := m.after(taking, w.heads, pins, sources)
		w.composed = slices.DeleteFunc(sel.compose(view, m.assignment), func(frv string) bool { return frv == "" })
		if m.at != nil {
			w.composed = inOrderOf(w.composed, m.fragments)
		}
		// A stored text stays at its place where a route that no row cuts holds its revision.
		stays, held := map[string]bool{}, map[[2]string]bool{} // held is those routes, by revision and profile
		m.sel.walk(m.view, m.assignment, func(frv, profile, selected string) {
			if !slices.ContainsFunc(taking, func(row *waitingRow) bool { return cuts(row, frv, profile, selected) }) {
				stays[frv], held[[2]string{frv, profile}] = true, true
			}
		})
		// Each text names, of the profiles that bring it at its place, the first in the composition with
		// the rows: a profile brings what stays at the stored place, and what a row of it attaches at the
		// row's.
		sel.walk(view, m.assignment, func(frv, profile, _ string) {
			var at []places.Place
			if held[[2]string{frv, profile}] {
				at = slices.Clone(m.routeAt(frv, profile, on))
			}
			for _, row := range taking {
				h := w.heads[row.id]
				if row.act == "attach" && (profile == "" && h.kind == "fragment" && row.itemRevision == frv ||
					profile != "" && h.kind == "profile" && h.name == profile && slices.Contains(pins[row.itemRevision], frv)) {
					at = append(at, placeOfRow(row.place, m.machine))
				}
			}
			for _, p := range at {
				if profile == "" {
					w.direct[broughtAt{frv, p}] = true
				} else {
					if !slices.Contains(w.brings[broughtAt{frv, p}], profile) {
						w.brings[broughtAt{frv, p}] = append(w.brings[broughtAt{frv, p}], profile)
					}
				}
			}
		})
		for _, frv := range m.fragments {
			if !stays[frv] {
				w.gone[frv] = true
			}
		}
	}
	// The stored revisions that stay and no longer stand where they stood among those that stay, and
	// those that stay and are no longer brought by the profile that brought them: the row that took the
	// earlier route of one changes what it gives, or what names it.
	stays := func(in []string) []string {
		return slices.DeleteFunc(slices.Clone(in), func(frv string) bool {
			return w.gone[frv] || !slices.Contains(m.fragments, frv) || !slices.Contains(w.composed, frv)
		})
	}
	before, after := stays(m.fragments), stays(w.composed)
	stands := map[string]int{}
	for i, frv := range after {
		stands[frv] = i
	}
	moved := map[string]bool{}
	for i, a := range before {
		for _, b := range before[i+1:] {
			if stands[a] > stands[b] {
				moved[a], moved[b] = true, true
			}
		}
	}
	renamed := map[string]bool{}
	for _, frv := range m.fragments {
		if !w.gone[frv] && slices.ContainsFunc(m.standsAt(frv, on), func(p places.Place) bool {
			return w.bringer(broughtAt{frv, p}) != m.profiles[frv]
		}) {
			renamed[frv] = true
		}
	}
	for _, row := range taking {
		if len(w.gone)+len(moved)+len(renamed) > 0 {
			m.sel.walk(m.view, m.assignment, func(frv, profile, selected string) {
				if err == nil && (w.gone[frv] || moved[frv] || renamed[frv]) && cuts(row, frv, profile, selected) {
					err = row.touch(frv, m.sources[frv])
				}
			})
			if err != nil {
				return w, err
			}
		}
		if row.act != "attach" {
			continue
		}
		for _, frv := range pins[row.itemRevision] {
			t, err := revisionText(frv, sources[frv])
			if isOverBounds(err) {
				w.overSize = true
				continue
			}
			if err != nil {
				return w, err
			}
			t.At = placeOfRow(row.place, m.machine)
			if h := w.heads[row.id]; h.kind == "profile" {
				t.profile = h.name
			}
			w.attach[row.id] = append(w.attach[row.id], t)
		}
	}
	// What the rows take away is known now. A text that already stands at the row's place, that no row
	// takes and whose place in the order stays, is not attached: it changes no setting.
	for _, row := range w.rows {
		for _, t := range w.attach[row.id] {
			if w.gone[t.revision] || moved[t.revision] || !slices.Contains(m.fragments, t.revision) ||
				!slices.Contains(m.standsAt(t.revision, on), t.At) {
				row.keys = append(row.keys, namesOf(t)...)
			}
		}
		row.index()
	}
	return w, nil
}

// bringer is the profile that names a text: the first that brings it, "" where none does.
func (w waitingItems) bringer(text broughtAt) string {
	if len(w.brings[text]) == 0 {
		return ""
	}
	return w.brings[text][0]
}

// inOrderOf is composed with the revisions that old has too in old's order, in the positions they hold.
func inOrderOf(composed, old []string) []string {
	kept := slices.DeleteFunc(slices.Clone(old), func(frv string) bool { return !slices.Contains(composed, frv) })
	out := slices.Clone(composed)
	for i, frv := range out {
		if slices.Contains(old, frv) {
			out[i], kept = kept[0], kept[1:]
		}
	}
	return out
}

// after is the machine's selections as rows leave them: a detach takes its name out, and an attach puts
// its revision under its name, last where the name is not selected yet. The compiler composes them as it
// composes stored ones, so the order with the changes is its order.
func (m standingMachine) after(rows []*waitingRow, heads map[string]itemHead, pins map[string][]string,
	sources map[string]storedSource) (*snapshotReader, selections) {
	view := *m.view
	view.states = maps.Clone(view.states)
	view.states["profile"], view.states["fragment"] = maps.Clone(view.states["profile"]), maps.Clone(view.states["fragment"])
	sel := m.sel
	sel.pins, sel.revisions = maps.Clone(sel.pins), maps.Clone(sel.revisions)
	profiles := slices.Clone(sel.profiles[m.assignment])
	fragments := map[string][]string{}
	for layer, names := range sel.fragments[m.assignment] {
		fragments[layer] = slices.Clone(names)
	}
	for _, row := range rows {
		h := heads[row.id]
		named := func(name string) bool { return name == h.name }
		if row.act == "detach" {
			switch {
			case m.sel.shared[m.view.states[h.kind][h.name].revision] != h.shared: // the other scope's, which stays
			case h.kind == "profile":
				profiles = slices.DeleteFunc(profiles, named)
			default:
				for layer := range fragments {
					fragments[layer] = slices.DeleteFunc(fragments[layer], named)
				}
			}
			continue
		}
		view.states[h.kind][h.name] = sourceState{revision: row.itemRevision}
		for _, frv := range pins[row.itemRevision] {
			sel.revisions[frv] = [2]string{sources[frv].name, sources[frv].layer}
		}
		if h.kind == "profile" {
			sel.pins[row.itemRevision] = pins[row.itemRevision]
			if !slices.ContainsFunc(profiles, named) {
				profiles = append(profiles, h.name)
			}
		} else if !slices.ContainsFunc(slices.Concat(slices.Collect(maps.Values(fragments))...), named) {
			layer := sources[row.itemRevision].layer
			fragments[layer] = append(fragments[layer], h.name)
		}
	}
	sel.profiles = map[string][]string{m.assignment: profiles}
	sel.fragments = map[string]map[string][]string{m.assignment: fragments}
	return &view, sel
}

// touch adds the settings of a stored revision to the row's.
func (r *waitingRow) touch(revision string, s storedSource) error {
	t, err := revisionText(revision, s)
	if isOverBounds(err) {
		return nil // it names nothing, as a text that cannot be read
	}
	if err != nil {
		return err
	}
	r.keys = append(r.keys, namesOf(t)...)
	return nil
}

// namesOf is the settings that a fragment's text gives, none where a secret names one of them or the
// text cannot be read as settings.
func namesOf(t placedText) []places.Key {
	if a := (placedAnswer{texts: []placedText{t}}); !a.mark(0) {
		return nil
	}
	keys, err := places.Given(t.Text)
	if err != nil {
		return nil
	}
	return keys
}

// placeOfRow is the place at which a row stands, seen from the machine.
func placeOfRow(place, machine string) places.Place {
	switch place {
	case "all":
		return places.Place{Kind: places.All}
	case "machine":
		return places.Place{Kind: places.One, Name: machine}
	}
	return places.Place{Kind: places.Role, Name: place}
}

// apply is the machine's texts with the items: the stored ones that a source keeps, and what the rows
// attach at the rows' places, not at their layers'. They stand in the order that the compiler gives the
// selections with the changes (w.composed). kept is the positions of the attached texts that stand for a
// stored text of their name and place which goes, where today's order goes on deciding. added is the
// positions of the other attached texts: today's order never decides for those, so they stand after the
// rest. Each attach row learns its own.
func (w waitingItems) apply(stored []placedText) (texts []placedText, kept, added map[int]bool) {
	kept, added = map[int]bool{}, map[int]bool{}
	if len(w.rows) == 0 {
		return slices.Clone(stored), kept, added
	}
	stays := map[string][]placedText{} // a saved version can hold a revision at two places
	var gone, rest []placedText        // rest is the attached texts that stand for no stored one
	for _, t := range stored[1:] {
		if w.gone[t.revision] {
			gone = append(gone, t)
		} else {
			stays[t.revision] = append(stays[t.revision], t)
		}
	}
	index := func(in []placedText, t placedText) int {
		return slices.IndexFunc(in, func(o placedText) bool { return !o.Own && o.revision == t.revision && o.At == t.At })
	}
	texts = []placedText{stored[0]}
	attach := func(revision string) { // "" for each that does not stand yet
		for _, row := range w.rows {
			for _, t := range w.attach[row.id] {
				if revision != "" && t.revision != revision || index(texts, t) >= 0 || index(rest, t) >= 0 {
					continue
				}
				n := slices.IndexFunc(gone, func(g placedText) bool { return g.name == t.name && g.At == t.At })
				if n < 0 {
					rest = append(rest, t)
					continue
				}
				gone = slices.Delete(gone, n, n+1)
				kept[len(texts)] = true
				texts = append(texts, t)
			}
		}
	}
	for _, revision := range w.composed {
		texts = append(texts, stays[revision]...)
		attach(revision)
	}
	attach("") // the selections hold one version of a name: a second one, which is blocked, comes last
	for _, t := range rest {
		added[len(texts)] = true
		texts = append(texts, t)
	}
	for i, t := range texts[1:] {
		texts[i+1].profile = w.bringer(broughtAt{t.revision, t.At})
	}
	for _, row := range w.rows {
		row.in = nil
		for _, t := range w.attach[row.id] {
			at := index(texts, t)
			// Of two revisions of one profile the composition holds the later: a row of the other names its own.
			texts[at].profile = cmp.Or(texts[at].profile, t.profile)
			// A text that stood there already is not the row's: the row is no side of what it gives.
			if kept[at] || added[at] {
				row.in = append(row.in, at)
			}
		}
	}
	return texts, kept, added
}

// name is what a message calls the item of a row, "an item" where the row's head was not read.
func (w waitingItems) name(change string) string {
	if h, ok := w.heads[change]; ok {
		return h.kind + " " + h.name
	}
	return "an item"
}

// keysOf is keys as an answer lists them, in order.
func keysOf(keys []places.Key) []configurationKey {
	out := []configurationKey{}
	for _, k := range slices.SortedFunc(slices.Values(keys), places.Key.Compare) {
		out = append(out, configurationKey(k))
	}
	return out
}

// twoVersions blocks each attach that leaves the machine with two versions of one profile, or of one
// fragment, once for each name: a profile brings one, or a row at another place that reaches it
// attaches one.
func (w waitingItems) twoVersions(texts []placedText) (out []comparisonBlocked) {
	profiles := map[string][]string{} // by name, the revisions that rows attach
	for _, row := range w.rows {
		if h := w.heads[row.id]; h.kind == "profile" && len(w.attach[row.id]) > 0 {
			profiles[h.name] = append(profiles[h.name], row.itemRevision)
		}
	}
	for _, row := range w.rows {
		h := w.heads[row.id]
		if len(w.attach[row.id]) > 0 && h.kind == "profile" &&
			slices.ContainsFunc(profiles[h.name], func(prv string) bool { return prv != row.itemRevision }) {
			out = append(out, comparisonBlocked{Kind: blockedPlace, Message: "profile " + h.name + ": the machine would have two versions of it.",
				Settings: keysOf(row.keys), Change: row.id})
		}
		said := map[string]bool{}
		for _, t := range w.attach[row.id] {
			i := slices.IndexFunc(texts, func(o placedText) bool { return !o.Own && o.name == t.name && o.revision != t.revision })
			if i < 0 || said[t.name] {
				continue
			}
			said[t.name] = true
			message := "fragment " + t.name + ": the machine would have two versions of it"
			// The profile of another version, else of this one, at whatever place it stands.
			named := func(o placedText) bool { return !o.Own && o.name == t.name && o.profile != "" }
			j := slices.IndexFunc(texts, func(o placedText) bool { return named(o) && o.revision != t.revision })
			if j < 0 {
				j = slices.IndexFunc(texts, named)
			}
			if j >= 0 {
				message += ", one of them from the profile " + texts[j].profile
			}
			settings := row.keys
			if h.kind == "profile" { // the others of the profile have no part in this
				settings = namesOf(t)
			}
			out = append(out, comparisonBlocked{Kind: blockedPlace, Message: message + ".", Settings: keysOf(settings), Change: row.id})
		}
	}
	return out
}

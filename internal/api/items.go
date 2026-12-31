package api

import (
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

// Attach and detach of a fragment as a change that waits (persistence-api.md §3.7).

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
		in.Gateways != nil || in.DHCP != nil:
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
// of the cluster's own only the revision that the head holds.
func (h itemHead) takes(ctx context.Context, tx *sql.Tx, revision string) error {
	if h.shared {
		return adoptable(ctx, tx, h.kind, h.id, h.name, h.current, revision)
	}
	if h.current == nil || *h.current != revision {
		return refuse(http.StatusUnprocessableEntity, "validation-failed",
			"only the revision that this "+h.kind+" of the cluster holds now can be attached").
			with("rule", "revision-not-current").with("path", "revision")
	}
	return nil
}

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
	b := changeBody{Place: place, Machine: machine, Act: in.Act, Fragment: &h.id, ItemRevision: in.Revision, ItemName: &h.name,
		Author: q.principal.ID, Revision: revision}
	if in.Revision != nil {
		n, err := h.number(ctx, tx, cluster, *in.Revision)
		if err != nil {
			return result{}, err
		}
		b.ItemRevisionNumber = &n
	}
	if kind == "profile" { // after not-found, as §3.7 orders them
		return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed",
			"a profile is not attached or detached here yet").with("rule", "not-built")
	}
	if in.Revision != nil {
		if err := h.takes(ctx, tx, *in.Revision); err != nil {
			return result{}, err
		}
	}
	var same *changeBody
	var row changeBody
	err = tx.QueryRowContext(ctx, `SELECT id, author, at, revision FROM waiting_change
		WHERE cluster = $1 AND place = $2 AND coalesce(machine, '') = $3 AND fragment = $4`, cluster, place, machine, h.id).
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
	if in.Revision != nil {
		machines = slices.DeleteFunc(machines, func(m snapshotMachine) bool {
			return !shareMachine(place, machine, "machine", m.machine, roles)
		})
		if err := comesWithProfile(ctx, tx, r, machines, h.name, *in.Revision); err != nil {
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
		WHERE w.cluster = $1 AND h.name = $2 AND (h.cluster IS NULL OR h.cluster = $1) ORDER BY w.revision`, cluster, h.name)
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
// one of the machines.
func comesWithProfile(ctx context.Context, tx *sql.Tx, r *snapshotReader, machines []snapshotMachine, name, revision string) error {
	sel, _, err := r.loadSelections(machines)
	if err != nil {
		return err
	}
	for _, m := range machines {
		for _, profile := range sel.profiles[m.assignment] {
			prv := r.states["profile"][profile].revision
			for _, frv := range sel.pins[prv] {
				if frv == revision || sel.revisions[frv][0] != name {
					continue
				}
				var head string
				if err := tx.QueryRowContext(ctx, `SELECT p.id FROM profile p JOIN profile_revision v ON v.owner = p.owner AND v.name = p.name
					WHERE v.id = $1`, prv).Scan(&head); err != nil {
					return fmt.Errorf("profile of %s: %w", prv, err)
				}
				return refuse(http.StatusConflict, "conflict", "the profile "+profile+" brings another version of "+name+
					" to a machine of this place; attach a newer "+profile+" or detach it").
					with("rule", "comes-with-profile").with("profile", map[string]string{"id": head, "name": profile})
			}
		}
	}
	return nil
}

// attachedAt is the revisions that waiting rows attach to a machine of the place.
func attachedAt(ctx context.Context, tx *sql.Tx, cluster, place, machine string, roles map[string]string) ([]string, error) {
	// Only a revision with a row in fragment_reference holds a reference: no other text is read. The
	// write takes such a revision (takes) only of the cluster's own head, while that holds it: never a
	// shared one.
	rows, err := tx.QueryContext(ctx, `SELECT w.place, coalesce(w.machine, ''), w.item_revision FROM waiting_change w
		JOIN fragment h ON h.id = w.fragment AND h.head_revision_id = w.item_revision
		WHERE w.cluster = $1 AND w.act = 'attach' AND h.cluster = $1
			AND EXISTS (SELECT 1 FROM fragment_reference f WHERE f.revision = w.item_revision) ORDER BY w.item_revision`, cluster)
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

// waitingItems is what the attaches and detaches that reach one machine do to its stored texts.
type waitingItems struct {
	rows     []*waitingRow // the item rows, in the order of the list
	heads    map[string]itemHead
	attach   map[string]placedText // by change, the text that its row attaches
	gone     map[string]bool       // the stored revisions that a row takes away
	refused  []*waitingRow         // rows that the write would no longer take
	overSize bool                  // an attached text is over a bound, and cannot be read
}

// itemsOf reads what the item rows name, and puts into each row the settings that it touches: those
// of the texts it attaches and takes away, never one of the machine's own text. A version that a
// profile brings is never taken away by a row about a fragment, and a row takes away stored versions
// only, never what another row attaches, so the rows do the same in every order.
func itemsOf(ctx context.Context, tx *sql.Tx, cluster string, m standingMachine, rows []waitingRow) (waitingItems, error) {
	w := waitingItems{heads: map[string]itemHead{}, attach: map[string]placedText{}, gone: map[string]bool{}}
	for i := range rows {
		if rows[i].isItem() {
			w.rows = append(w.rows, &rows[i])
		}
	}
	if len(w.rows) == 0 {
		return w, nil
	}
	// The stored fragment revisions that a name selects, with their owners.
	direct := slices.Sorted(maps.Keys(m.direct))
	shared := map[string]bool{}
	r := &snapshotReader{ctx: ctx, tx: tx, j: publishJob{cluster: cluster}}
	if err := r.query(`SELECT id FROM fragment_revision WHERE id = ANY ($1) AND cluster IS NULL`, func(row *sql.Rows) error {
		var frv string
		err := row.Scan(&frv)
		shared[frv] = true
		return err
	}, direct); err != nil {
		return w, err
	}
	var attached []string
	names := map[string]bool{} // those that a row attaches
	for _, row := range w.rows {
		if row.fragment == "" { // no write stores a row about a profile yet
			w.refused = append(w.refused, row)
			continue
		}
		var no *refusal
		h, err := readItemHead(ctx, tx, cluster, "fragment", row.fragment)
		if errors.As(err, &no) {
			w.refused = append(w.refused, row)
			continue
		}
		if err != nil {
			return w, fmt.Errorf("change %s: %w", row.id, err)
		}
		w.heads[row.id] = h
		if row.act == "attach" {
			names[h.name] = true // also of a row that does not fit: the write counts it
			err := h.takes(ctx, tx, row.itemRevision)
			if errors.As(err, &no) {
				w.refused = append(w.refused, row)
				continue
			}
			if err != nil {
				return w, err
			}
			attached = append(attached, row.itemRevision)
		}
	}
	// A detach can reach the machine beside an attach of its name, once a role is recorded after both
	// were written. The write would not take the two, and the attach takes every other version away.
	for _, row := range w.rows {
		if h, ok := w.heads[row.id]; ok && row.act == "detach" && names[h.name] {
			w.refused = append(w.refused, row)
		}
	}
	sources, err := r.readRevisions(slices.Clone(attached))
	if err != nil {
		return w, err
	}
	if _, _, err = r.pinCAKey(sources); err != nil {
		return w, err
	}
	for _, row := range w.rows {
		h, read := w.heads[row.id]
		if !read || slices.Contains(w.refused, row) {
			continue
		}
		// The versions that go: of an attached name, every other one; of a detached item, its own.
		for _, frv := range direct {
			if m.sources[frv].name != h.name || row.act == "attach" && frv == row.itemRevision ||
				row.act == "detach" && shared[frv] != h.shared {
				continue
			}
			if m.profiles[frv] != "" { // a profile's copy stays
				continue
			}
			w.gone[frv] = true
			if err := row.touch(frv, m.sources[frv]); err != nil {
				return w, err
			}
		}
		if row.act != "attach" {
			continue
		}
		t, err := revisionText(row.itemRevision, sources[row.itemRevision])
		if isOverBounds(err) {
			w.overSize = true
			continue
		}
		if err != nil {
			return w, err
		}
		t.At = placeOfRow(row.place, m.machine)
		w.attach[row.id] = t
	}
	// What the rows take away is known now. A text that already stands at the row's place, and that no row
	// takes, is not attached: it changes no setting.
	on := places.Machine{Name: m.machine, Role: m.role}
	for _, row := range w.rows {
		t, ok := w.attach[row.id]
		if ok && (w.gone[t.revision] || !slices.Contains(m.fragments, t.revision) || placeOf(t.layer, on) != t.At) {
			row.keys = append(row.keys, namesOf(t)...)
		}
		row.index()
	}
	return w, nil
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

// apply is the stored texts with the items: what a row takes away is gone, and what it attaches
// stands at the row's place, not at its layer's. kept is the positions at which an attached text
// stands for the text of its name that was there, and added is the positions of the other attached
// texts, after all that is stored. Each attach row learns its own.
func (w waitingItems) apply(stored []placedText) (texts []placedText, kept, added map[int]bool) {
	kept, added = map[int]bool{}, map[int]bool{}
	type version struct {
		revision string
		at       places.Place
	}
	stands := map[version]bool{} // the versions of fragments that stand in a text, by their place
	for _, t := range stored {
		if !t.Own {
			stands[version{t.revision, t.At}] = true
		}
	}
	for i, t := range stored {
		if i == 0 || !w.gone[t.revision] {
			texts = append(texts, t)
			continue
		}
		// A new version, or another item of the name, at the place where the old one stands takes its
		// position in today's order.
		for _, row := range w.rows {
			n, ok := w.attach[row.id]
			if ok && n.name == t.name && n.At == t.At && !stands[version{n.revision, n.At}] {
				kept[len(texts)], stands[version{n.revision, n.At}] = true, true
				texts = append(texts, n)
				break
			}
		}
	}
	for _, row := range w.rows {
		t, ok := w.attach[row.id]
		if !ok {
			continue
		}
		at := slices.IndexFunc(texts, func(o placedText) bool { return !o.Own && o.revision == t.revision && o.At == t.At })
		if at < 0 {
			at = len(texts)
			texts = append(texts, t)
			added[at] = true
		}
		row.in = at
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

// twoVersions blocks each attach that leaves the machine with two versions of one fragment: a profile
// brings one, or a row at another place that reaches it attaches one.
func (w waitingItems) twoVersions(texts []placedText) (out []comparisonBlocked) {
	for _, row := range w.rows {
		t, ok := w.attach[row.id]
		if !ok {
			continue
		}
		i := slices.IndexFunc(texts, func(o placedText) bool { return !o.Own && o.name == t.name && o.revision != t.revision })
		if i < 0 {
			continue
		}
		message := "fragment " + t.name + ": the machine would have two versions of it"
		if p := texts[i].profile; p != "" {
			message += ", one of them from the profile " + p
		}
		out = append(out, comparisonBlocked{Kind: blockedPlace, Message: message + ".", Settings: keysOf(row.keys), Change: row.id})
	}
	return out
}

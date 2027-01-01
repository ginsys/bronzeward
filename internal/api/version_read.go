package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/places"
)

// The words of a machine's own text in a version, those of the configuration read (§3.1.2) with every
// answer that gives no text as one: notRead. A warden's hide is ownHidden.
const ownNotRead = "not-read"

// versionItem is one fragment revision that a version gives a machine, through its assignment.
type versionItem struct {
	Fragment       string `json:"fragment"`
	Revision       string `json:"revision"`
	RevisionNumber int    `json:"revisionNumber"`
	// Profile is the profile that brings it, also where the assignment names the fragment too, and
	// the first in the order of the assignment where two bring it; null where only a name selects it.
	Profile *string `json:"profile"`
}

type versionPlaceItem struct {
	versionItem
	Machines []string `json:"machines"`
}

type versionPlace struct {
	Place string             `json:"place"`
	Items []versionPlaceItem `json:"items"`
}

type versionMachine struct {
	Machine string  `json:"machine"`
	Name    *string `json:"name"`
	Role    *string `json:"role"`
	// ImportBase is the revision the own text comes from, named only where the caller reads it.
	ImportBase *string       `json:"importBase"`
	OwnText    string        `json:"ownText"`
	Document   *string       `json:"document"` // null unless ownText is read
	Attached   []versionItem `json:"attached"` // what stands at this machine alone
}

type versionDetailBody struct {
	versionBody
	Places   []versionPlace   `json:"places"`
	Machines []versionMachine `json:"machines"`
}

// getVersion is GET /clusters/{id}/versions/{release}: the places and machines of one version
// (persistence-api.md §3.8). It reads one snapshot, and opens no secret.
func getVersion(a *API, w http.ResponseWriter, q *request) {
	w.Header().Set("Cache-Control", "no-store")
	cluster, release := q.r.PathValue("id"), q.r.PathValue("release")
	readInOn(readSnapshot, a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		if q.r.URL.RawQuery != "" {
			return "", nil, refuse(http.StatusBadRequest, "invalid-request", "an item read takes no query")
		}
		body, err := versionDetailOf(ctx, tx, q, cluster, release)
		return "", body, err
	})
}

func versionDetailOf(ctx context.Context, tx *sql.Tx, q *request, cluster, release string) (versionDetailBody, error) {
	body := versionDetailBody{versionBody: versionBody{MadeBy: madeByPublication}, Machines: []versionMachine{}}
	if err := clusterExists(ctx, tx, cluster); err != nil {
		return body, err
	}
	notFound := refuse(http.StatusNotFound, "not-found", "no such version of this cluster")
	if id.MustHave(release, id.Release) != nil {
		return body, notFound
	}
	err := tx.QueryRowContext(ctx, withVersions+`SELECT r.id, v.number, r.published_by, r.published_role, r.published_at
		FROM release r JOIN versions v ON v.id = r.id WHERE r.id = $1 AND r.cluster = $2`, release, cluster).
		Scan(&body.Release, &body.Number, &body.PublishedBy.Principal, &body.PublishedBy.Role, &body.PublishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return body, notFound
	}
	if err != nil {
		return body, err
	}
	body.PublishedAt = body.PublishedAt.UTC()

	var machines []snapshotMachine
	reader := &snapshotReader{ctx: ctx, tx: tx}
	err = reader.query(`SELECT r.machine, r.import_base_revision, coalesce(r.assignment_revision, ''),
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
	if err != nil {
		return body, err
	}

	composed, err := versionComposition(ctx, tx, release, machines)
	if err != nil {
		return body, err
	}
	texts, err := versionOwnTexts(ctx, tx, q, machines)
	if err != nil {
		return body, err
	}

	shared := []versionPlace{{Place: "all"}, {Place: "controlplane"}, {Place: "worker"}}
	own := make([][][]versionItem, len(shared)) // by place, then by machine
	for p := range own {
		own[p] = make([][]versionItem, len(machines))
	}
	for i, m := range machines {
		out := versionMachine{Machine: m.machine, Name: optional(m.name), Role: optional(m.role),
			OwnText: texts.word(m.importBase), Attached: []versionItem{}}
		if document, ok := texts.documents[m.importBase]; ok {
			out.ImportBase, out.Document = &m.importBase, &document
		}
		for _, c := range composed[i] {
			at := placeOf(c.layer, places.Machine{Name: m.machine, Role: m.role})
			p := -1
			switch {
			case at.Kind == places.All:
				p = 0
			case at.Kind == places.Role:
				// A machine whose role is not recorded keeps the fragment as its own.
				p = slices.IndexFunc(shared, func(p versionPlace) bool { return p.Place == at.Name })
			}
			if p < 0 {
				out.Attached = append(out.Attached, c.versionItem)
				continue
			}
			own[p][i] = append(own[p][i], c.versionItem)
		}
		body.Machines = append(body.Machines, out)
	}
	for p := range shared {
		shared[p].Items = mergeOrders(machines, own[p])
	}
	body.Places = shared
	return body, nil
}

// same is true for one revision brought the same way.
func (a versionItem) same(b versionItem) bool {
	return a.Revision == b.Revision && (a.Profile == nil) == (b.Profile == nil) &&
		(a.Profile == nil || *a.Profile == *b.Profile)
}

// mergeOrders is one list of a place's items from own, each machine's items in composition order:
// read for one machine, the list keeps that order. An item stands twice only where the orders of the
// machines contradict each other.
func mergeOrders(machines []snapshotMachine, own [][]versionItem) []versionPlaceItem {
	out := []versionPlaceItem{}
	// before is the first machine that has another item before c, -1 where none has.
	before := func(c versionItem) int {
		return slices.IndexFunc(own, func(s []versionItem) bool {
			return len(s) > 0 && !c.same(s[0]) && slices.ContainsFunc(s, c.same)
		})
	}
	for {
		// The next item is one that stands first for every machine that still has it.
		first, next := -1, -1
		for i, s := range own {
			if len(s) == 0 {
				continue
			}
			if first < 0 {
				first = i
			}
			if before(s[0]) < 0 {
				next = i
				break
			}
		}
		if first < 0 {
			return out
		}
		if next < 0 {
			// Every first item has another before it somewhere. Going from one to that other ends in
			// a circle, the contradiction: the item met twice goes.
			met := map[int]bool{}
			for next = first; !met[next]; next = before(own[next][0]) {
				met[next] = true
			}
		}
		item := versionPlaceItem{versionItem: own[next][0], Machines: []string{}}
		for i, s := range own {
			if len(s) > 0 && item.same(s[0]) {
				item.Machines = append(item.Machines, machines[i].machine)
				own[i] = s[1:]
			}
		}
		out = append(out, item)
	}
}

type composedItem struct {
	versionItem
	layer string
}

// versionComposition is, for each of machines, the fragment revisions that release composes for it,
// in composition order, each with its layer and the profile that brings it.
func versionComposition(ctx context.Context, tx *sql.Tx, release string, machines []snapshotMachine) ([][]composedItem, error) {
	reader, sel, err := releaseSelections(ctx, tx, release, machines)
	if err != nil {
		return nil, err
	}
	orders := make([][]string, len(machines))
	var revisions []string
	for i, m := range machines {
		orders[i], _ = sel.composeRuns(reader, m.assignment)
		revisions = append(revisions, orders[i]...)
	}
	items := map[string]composedItem{}
	err = reader.query(`SELECT id, name, layer, number FROM fragment_revision WHERE id = ANY ($1)`,
		func(row *sql.Rows) error {
			var c composedItem
			err := row.Scan(&c.Revision, &c.Fragment, &c.layer, &c.RevisionNumber)
			items[c.Revision] = c
			return err
		}, revisions)
	if err != nil {
		return nil, err
	}
	out := make([][]composedItem, len(machines))
	for i, m := range machines {
		// A release stores a revision for every name its assignments select. One that is not there
		// would leave a hole in the answer, so it is an error.
		lost := ""
		for _, name := range sel.profiles[m.assignment] {
			if reader.states["profile"][name].revision == "" {
				lost = "profile " + name
			}
		}
		brought := map[string]string{}
		sel.walk(reader, m.assignment, func(frv, profile, selected string) {
			if _, ok := items[frv]; !ok {
				lost = "fragment " + selected
				if profile != "" {
					lost = "a pin of profile " + profile
				}
			}
			if profile != "" && brought[frv] == "" {
				brought[frv] = profile
			}
		})
		if lost != "" {
			return nil, fmt.Errorf("release %s, machine %s: no stored revision for %s", release, m.machine, lost)
		}
		for _, frv := range orders[i] {
			c := items[frv]
			if p, ok := brought[frv]; ok {
				c.Profile = &p
			}
			out[i] = append(out[i], c)
		}
	}
	return out, nil
}

// ownTexts is what a caller reads of the own texts of a version's machines: by import base revision,
// the documents that the caller may read, and the hidden ones that the caller may not.
type ownTexts struct {
	documents map[string]string
	hidden    map[string]bool
}

func (t ownTexts) word(importBase string) string {
	if _, ok := t.documents[importBase]; ok {
		return ownRead
	}
	if t.hidden[importBase] {
		return ownHidden
	}
	return ownNotRead
}

// versionOwnTexts decides by readsOwnText for each machine, and selects the texts it allows in one
// read: a text that is not allowed is never selected.
func versionOwnTexts(ctx context.Context, tx *sql.Tx, q *request, machines []snapshotMachine) (ownTexts, error) {
	out := ownTexts{documents: map[string]string{}, hidden: map[string]bool{}}
	var bases, allowed []string
	for _, m := range machines {
		bases = append(bases, m.importBase)
		reads, err := readsOwnText(ctx, tx, q, m.importBase)
		if err != nil {
			return out, err
		}
		if reads {
			allowed = append(allowed, m.importBase)
		}
	}
	r := &snapshotReader{ctx: ctx, tx: tx}
	permitted := permittedReader(q, q.cluster)
	err := r.query(`SELECT id, document FROM import_base_revision
		WHERE id = ANY ($1) AND ($2::boolean OR NOT import_base_hidden(id))`,
		func(row *sql.Rows) error {
			var rev, document string
			err := row.Scan(&rev, &document)
			out.documents[rev] = document
			return err
		}, allowed, permitted)
	if err != nil || permitted {
		return out, err
	}
	err = r.query(`SELECT id FROM import_base_revision WHERE id = ANY ($1) AND import_base_hidden(id)`,
		func(row *sql.Rows) error {
			var rev string
			err := row.Scan(&rev)
			out.hidden[rev] = true
			return err
		}, bases)
	return out, err
}

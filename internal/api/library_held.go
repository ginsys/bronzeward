package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ginsys/bronzeward/internal/id"
)

// A library fragment's holders (persistence-api.md §3.1.3): the profiles whose current revision
// holds a revision of its name, read with the head, and saved with the fragment in one act.

// maxHolders bounds the profiles of one fragment save, which keeps their heads locked together.
const maxHolders = 64

// holderInput is one profile of a fragment save's profiles member.
type holderInput struct {
	Name         string `json:"name"`
	BaseRevision string `json:"baseRevision"`
}

func checkHolders(holders []holderInput) error {
	if len(holders) > maxHolders {
		return fmt.Errorf("profiles must list at most %d profiles", maxHolders)
	}
	seen := map[string]bool{}
	for i, h := range holders {
		switch {
		case !validName(h.Name):
			return fmt.Errorf("profiles[%d].name must be 1 to 63 lowercase letters, digits and inner hyphens", i)
		case id.MustHave(h.BaseRevision, id.ProfileRevision) != nil:
			return fmt.Errorf("profiles[%d].baseRevision must be a %s identifier", i, id.ProfileRevision)
		case seen[h.Name]:
			return fmt.Errorf("profiles[%d] repeats a name", i)
		}
		seen[h.Name] = true
	}
	return nil
}

// holder is a profile a fragment save writes: the pins of its base revision, and where among them
// the saved revision goes.
type holder struct {
	name, base string
	pins       []string
	at         int
}

// staleHolder is stale-base of one of the profiles, which the refusal names as such.
func staleHolder(name, head string) *refusal {
	return staleSave(name, head).with("profile", name)
}

// prepareHolders holds each profile of a fragment save to the rules before the act's transaction,
// in name order, with saved in the place of the pin of its name. The fragment's own base and contract
// are refused first. A base that passes names pins that never change.
func prepareHolders(ctx context.Context, a *API, q *request, saved pinText) error {
	in := q.input.(*libraryInput)
	if err := a.inTx(ctx, func(tx *sql.Tx) error {
		k, err := libraryKey(ctx, tx, q, "fragment")
		if err != nil {
			return err
		}
		head, err := lockLibraryHead(ctx, tx, "fragment", k.name)
		if err != nil {
			return err
		}
		if string(in.BaseRevision) != head.revision {
			return staleSave(k.name, head.id)
		}
		_, ref, err := revisionContract(ctx, tx, in.Contract, k)
		if err == nil && ref != nil {
			return ref
		}
		return err
	}); err != nil {
		return err
	}

	named := slices.SortedFunc(slices.Values(in.Profiles), func(x, y holderInput) int { return cmp.Compare(x.Name, y.Name) })
	holders := make([]holder, len(named))
	room := maxProfileText // the texts of all the profiles together, so the check is no larger than one profile's
	for i, p := range named {
		h := holder{name: p.Name, base: p.BaseRevision}
		var stored []pinText
		var size int
		if err := a.inTx(ctx, func(tx *sql.Tx) error {
			var head string
			var current sql.NullString
			err := tx.QueryRowContext(ctx, `SELECT id, head_revision_id FROM profile WHERE owner = 'library' AND name = $1`,
				p.Name).Scan(&head, &current)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if current.String != p.BaseRevision {
				return staleHolder(p.Name, head)
			}
			h.pins = nil
			if err := eachRow(ctx, tx, `SELECT fragment_revision FROM profile_revision_fragment WHERE revision = $1 ORDER BY position`,
				p.BaseRevision, func(r *sql.Rows) error {
					var frv string
					if err := r.Scan(&frv); err != nil {
						return err
					}
					h.pins = append(h.pins, frv)
					return nil
				}); err != nil {
				return err
			}
			stored, size, err = readPins(ctx, tx, p.Name, h.pins, &saved, room)
			return err
		}); err != nil {
			return err
		}
		if err := holdPins(p.Name, stored); err != nil {
			return err
		}
		room -= size
		h.at = slices.IndexFunc(stored, func(t pinText) bool { return t.name == saved.name })
		holders[i] = h
	}
	in.holders = holders
	return nil
}

// lockHolders locks the heads of the profiles in one pass in id order and refuses, in name order,
// one that no longer holds its base.
func lockHolders(ctx context.Context, tx *sql.Tx, holders []holder) (map[string]libraryHead, error) {
	names := make([]string, len(holders))
	for i, h := range holders {
		names[i] = h.name
	}
	heads := map[string]libraryHead{}
	if err := eachRow(ctx, tx, `SELECT name, id, head_revision_id, head_revision FROM profile
		WHERE owner = 'library' AND name = ANY (string_to_array($1, ',')) ORDER BY id FOR UPDATE`,
		strings.Join(names, ","), func(r *sql.Rows) error {
			var name string
			var revision sql.NullString
			var h libraryHead
			if err := r.Scan(&name, &h.id, &revision, &h.counter); err != nil {
				return err
			}
			h.revision = revision.String
			heads[name] = h
			return nil
		}); err != nil {
		return nil, err
	}
	for _, h := range holders {
		if heads[h.name].revision != h.base {
			return nil, staleHolder(h.name, heads[h.name].id)
		}
	}
	return heads, nil
}

// savedProfileBody is a profile that a fragment save wrote.
type savedProfileBody struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
	Number   int    `json:"number"`
}

// heldByBody is a profile that holds a revision of a library fragment's name; Cluster is null for a
// library profile.
type heldByBody struct {
	Profile          string  `json:"profile"`
	Cluster          *string `json:"cluster"`
	Name             string  `json:"name"`
	Revision         string  `json:"revision"`
	FragmentRevision string  `json:"fragmentRevision"`
	Number           int     `json:"number"`
}

// withHeldBy fills b's holders, of those may reads: each library profile, and a cluster's own of a
// cluster it reads. A cluster's fragment has none to fill.
func withHeldBy(ctx context.Context, tx *sql.Tx, may readable, b *fragmentBody) error {
	if b.Cluster != nil {
		return nil
	}
	out := []heldByBody{}
	rows, err := tx.QueryContext(ctx, `SELECT p.id, p.cluster, p.name, p.head_revision_id, r.id, r.number FROM fragment_revision r
		JOIN profile_revision_fragment pin ON pin.fragment_revision = r.id
		JOIN profile p ON p.head_revision_id = pin.revision
		WHERE r.owner = 'library' AND r.name = $1 AND (p.cluster IS NULL OR `+may.term("p.cluster", 2)+`)
		ORDER BY p.name, p.id`, append([]any{b.Name}, may.args()...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var h heldByBody
		if err := rows.Scan(&h.Profile, &h.Cluster, &h.Name, &h.Revision, &h.FragmentRevision, &h.Number); err != nil {
			return err
		}
		out = append(out, h)
	}
	b.HeldBy = &out
	return rows.Err()
}

// fragmentItem answers one fragment head, a shared one with its holders, both of one state.
func fragmentItem(a *API, w http.ResponseWriter, q *request) {
	itemOn(readSnapshot, id.Fragment, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		b, err := scanFragment(tx.QueryRowContext(ctx, selectFragment+` WHERE id = $1`, v))
		if err == nil {
			err = withHeldBy(ctx, tx, readableBy(q), b)
		}
		if err != nil {
			return "", nil, err
		}
		return etag(b.HeadRevision, b.token), b, nil
	})(a, w, q)
}

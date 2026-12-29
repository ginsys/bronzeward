package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// The source reads (PA §9.2, §9.3): heads, a head's revisions and one revision, for fragments,
// profiles and assignments. A shared (library) fragment or profile and its revisions belong to no
// cluster, which they answer as null (§3.1.1). Every one is readable by any role; a fragment revision's document is
// sanitized (compilation §2), so none carries a secret value.

// fragmentBody is a fragment head; Revision is null once removed (§3.1).
type fragmentBody struct {
	ID       string  `json:"id"`
	Cluster  *string `json:"cluster"`
	Scope    string  `json:"scope"`
	Name     string  `json:"name"`
	Layer    string  `json:"layer"`
	Revision *string `json:"revision"`
	// RevisionNumber is Revision's number (§3.1), null with it.
	RevisionNumber *int `json:"revisionNumber"`
	// Contract is Revision's contract (§3.1.1): the Talos version a shared fragment is made for, null
	// for a cluster's own, and null with Revision.
	Contract     *string   `json:"contract"`
	HeadRevision int       `json:"headRevision"`
	CreatedAt    time.Time `json:"createdAt"`
	// HeldBy is set for a shared fragment on its item and a save's answer, not in a list, and
	// Profiles on the answer of a save that named profiles (§3.1.3).
	HeldBy   *[]heldByBody      `json:"heldBy,omitempty"`
	Profiles []savedProfileBody `json:"profiles,omitempty"`
	token    string
}

type profileBody struct {
	ID       string  `json:"id"`
	Cluster  *string `json:"cluster"`
	Scope    string  `json:"scope"`
	Name     string  `json:"name"`
	Revision *string `json:"revision"`
	// RevisionNumber is Revision's number (§3.1), null with it.
	RevisionNumber *int      `json:"revisionNumber"`
	HeadRevision   int       `json:"headRevision"`
	CreatedAt      time.Time `json:"createdAt"`
	token          string
}

type assignmentBody struct {
	ID       string  `json:"id"`
	Cluster  string  `json:"cluster"`
	Machine  string  `json:"machine"`
	Revision *string `json:"revision"`
	// RevisionNumber is Revision's number (§3.1), null with it.
	RevisionNumber *int      `json:"revisionNumber"`
	HeadRevision   int       `json:"headRevision"`
	CreatedAt      time.Time `json:"createdAt"`
	token          string
}

type fragmentRevisionBody struct {
	ID           string               `json:"id"`
	Number       int                  `json:"number"`
	Cluster      *string              `json:"cluster"`
	Name         string               `json:"name"`
	Layer        string               `json:"layer"`
	Contract     *string              `json:"contract"` // as on the head: null for a cluster's own revision
	Document     string               `json:"document"`
	Declarations fragmentDeclarations `json:"declarations"`
	Author       string               `json:"author"`
	CreatedAt    time.Time            `json:"createdAt"`
}

// fragmentDeclarations are a revision's declarations as compilation §5.2 states them: each
// reference row's name with its kind, version and encoding, never its generation path, and the
// embedded documents the revision identifies.
type fragmentDeclarations struct {
	References map[string]ingest.Reference `json:"references"`
	Embedded   []ingest.Embedded           `json:"embedded"`
}

type profileRevisionBody struct {
	ID        string    `json:"id"`
	Number    int       `json:"number"`
	Cluster   *string   `json:"cluster"`
	Name      string    `json:"name"`
	Fragments []string  `json:"fragments"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"createdAt"`
}

type assignmentRevisionBody struct {
	ID        string              `json:"id"`
	Number    int                 `json:"number"`
	Cluster   string              `json:"cluster"`
	Machine   string              `json:"machine"`
	Profiles  []string            `json:"profiles"`
	Fragments map[string][]string `json:"fragments"`
	Author    string              `json:"author"`
	CreatedAt time.Time           `json:"createdAt"`
}

type scanner interface{ Scan(...any) error }

const (
	selectFragment = `SELECT id, cluster, scope, name, layer, head_revision_id,
		(SELECT r.number FROM fragment_revision r WHERE r.id = fragment.head_revision_id),
		(SELECT r.contract FROM fragment_revision r WHERE r.id = fragment.head_revision_id), head_revision, created_at, etag_token FROM fragment`
	selectProfile = `SELECT id, cluster, scope, name, head_revision_id,
		(SELECT r.number FROM profile_revision r WHERE r.id = profile.head_revision_id), head_revision, created_at, etag_token FROM profile`
	selectAssign = `SELECT id, cluster, machine, head_revision_id,
		(SELECT r.number FROM assignment_revision r WHERE r.id = assignment.head_revision_id), head_revision, created_at, etag_token FROM assignment`

	selectFragmentRevision   = `SELECT r.id, r.number, r.cluster, r.name, r.layer, r.contract, r.document, r.embedded, r.author, r.created_at FROM fragment_revision r`
	selectProfileRevision    = `SELECT r.id, r.number, r.cluster, r.name, r.author, r.created_at FROM profile_revision r`
	selectAssignmentRevision = `SELECT r.id, r.number, r.cluster, r.machine, r.author, r.created_at FROM assignment_revision r`
)

func scanFragment(r scanner) (*fragmentBody, error) {
	b := &fragmentBody{}
	err := r.Scan(&b.ID, &b.Cluster, &b.Scope, &b.Name, &b.Layer, &b.Revision, &b.RevisionNumber, &b.Contract, &b.HeadRevision, &b.CreatedAt, &b.token)
	b.CreatedAt = b.CreatedAt.UTC()
	return b, err
}

func scanProfile(r scanner) (*profileBody, error) {
	b := &profileBody{}
	err := r.Scan(&b.ID, &b.Cluster, &b.Scope, &b.Name, &b.Revision, &b.RevisionNumber, &b.HeadRevision, &b.CreatedAt, &b.token)
	b.CreatedAt = b.CreatedAt.UTC()
	return b, err
}

func scanAssignment(r scanner) (*assignmentBody, error) {
	b := &assignmentBody{}
	err := r.Scan(&b.ID, &b.Cluster, &b.Machine, &b.Revision, &b.RevisionNumber, &b.HeadRevision, &b.CreatedAt, &b.token)
	b.CreatedAt = b.CreatedAt.UTC()
	return b, err
}

func scanFragmentRevision(r scanner) (*fragmentRevisionBody, error) {
	b := &fragmentRevisionBody{Declarations: fragmentDeclarations{References: map[string]ingest.Reference{}}}
	var embedded []byte
	if err := r.Scan(&b.ID, &b.Number, &b.Cluster, &b.Name, &b.Layer, &b.Contract, &b.Document, &embedded, &b.Author, &b.CreatedAt); err != nil {
		return b, err
	}
	b.CreatedAt = b.CreatedAt.UTC()
	return b, json.Unmarshal(embedded, &b.Declarations.Embedded)
}

// withReferences reads the reference rows of bs into their declarations.
func withReferences(ctx context.Context, tx *sql.Tx, bs []*fragmentRevisionBody) error {
	byID := map[string]*fragmentRevisionBody{}
	var ids []string
	for _, b := range bs {
		byID[b.ID], ids = b, append(ids, b.ID)
	}
	return eachRow(ctx, tx, `SELECT revision, name, kind, version, COALESCE(encoding, '') FROM fragment_reference
		WHERE revision = ANY (string_to_array($1, ','))`, strings.Join(ids, ","), func(r *sql.Rows) error {
		var rev, name string
		var ref ingest.Reference
		if err := r.Scan(&rev, &name, &ref.Kind, &ref.Version, &ref.Encoding); err != nil {
			return err
		}
		byID[rev].Declarations.References[name] = ref
		return nil
	})
}

func scanProfileRevision(r scanner) (*profileRevisionBody, error) {
	b := &profileRevisionBody{Fragments: []string{}}
	err := r.Scan(&b.ID, &b.Number, &b.Cluster, &b.Name, &b.Author, &b.CreatedAt)
	b.CreatedAt = b.CreatedAt.UTC()
	return b, err
}

func scanAssignmentRevision(r scanner) (*assignmentRevisionBody, error) {
	b := &assignmentRevisionBody{Profiles: []string{}, Fragments: map[string][]string{}}
	err := r.Scan(&b.ID, &b.Number, &b.Cluster, &b.Machine, &b.Author, &b.CreatedAt)
	b.CreatedAt = b.CreatedAt.UTC()
	return b, err
}

// withPins reads the pinned fragment revisions of bs, in order, into them.
func withPins(ctx context.Context, tx *sql.Tx, bs []*profileRevisionBody) error {
	byID := map[string]*profileRevisionBody{}
	var ids []string
	for _, b := range bs {
		byID[b.ID], ids = b, append(ids, b.ID)
	}
	return eachRow(ctx, tx, `SELECT revision, fragment_revision FROM profile_revision_fragment
		WHERE revision = ANY (string_to_array($1, ',')) ORDER BY revision, position`, strings.Join(ids, ","), func(r *sql.Rows) error {
		var rev, frv string
		if err := r.Scan(&rev, &frv); err != nil {
			return err
		}
		byID[rev].Fragments = append(byID[rev].Fragments, frv)
		return nil
	})
}

// withSelections reads the profiles and per-layer fragments of bs, in order, into them.
func withSelections(ctx context.Context, tx *sql.Tx, bs []*assignmentRevisionBody) error {
	byID := map[string]*assignmentRevisionBody{}
	var ids []string
	for _, b := range bs {
		byID[b.ID], ids = b, append(ids, b.ID)
	}
	err := eachRow(ctx, tx, `SELECT revision, profile FROM assignment_revision_profile
		WHERE revision = ANY (string_to_array($1, ',')) ORDER BY revision, position`, strings.Join(ids, ","), func(r *sql.Rows) error {
		var rev, p string
		if err := r.Scan(&rev, &p); err != nil {
			return err
		}
		byID[rev].Profiles = append(byID[rev].Profiles, p)
		return nil
	})
	if err != nil {
		return err
	}
	return eachRow(ctx, tx, `SELECT revision, layer, fragment FROM assignment_revision_fragment
		WHERE revision = ANY (string_to_array($1, ',')) ORDER BY revision, layer, position`, strings.Join(ids, ","), func(r *sql.Rows) error {
		var rev, layer, f string
		if err := r.Scan(&rev, &layer, &f); err != nil {
			return err
		}
		byID[rev].Fragments[layer] = append(byID[rev].Fragments[layer], f)
		return nil
	})
}

func eachRow(ctx context.Context, tx *sql.Tx, query string, arg any, fn func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query, arg)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// headItem answers one head with its head revision and token as the ETag (§4.1).
func headItem[T any](p id.Prefix, query string, scan func(scanner) (T, error), tag func(T) string) readFunc {
	return item(p, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		b, err := scan(tx.QueryRowContext(ctx, query+` WHERE id = $1`, v))
		if err != nil {
			return "", nil, err
		}
		return tag(b), b, nil
	})
}

// revisionsOf answers the revisions of the head the route's {id} names, published or not, in the
// order of their numbers, oldest first (§3.1); a head the database does not hold is 404. query
// takes the last identifier listed ($1, a cursor that stays an identifier; its number in the head's
// own series is the place to continue from, and a revision of another series is none, so the list
// starts from its first), the row limit ($2) and the head ($3).
func revisionsOf[T any](head, p id.Prefix, table, query string, scan func(scanner) (T, error), fill func(context.Context, *sql.Tx, []T) error) readFunc {
	return func(a *API, w http.ResponseWriter, q *request) {
		v := q.r.PathValue("id")
		readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
			notFound := refuse(http.StatusNotFound, "not-found", "no such resource")
			if id.MustHave(v, head) != nil {
				return "", nil, notFound
			}
			var ok bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1)`, v).Scan(&ok); err != nil {
				return "", nil, err
			} else if !ok {
				return "", nil, notFound
			}
			out, err := listRows(ctx, tx, q, p, query, func(r *sql.Rows) (T, string, error) {
				b, err := scan(r)
				return b, idOf(b), err
			}, v)
			if err == nil && fill != nil && len(out.Items) > 0 {
				err = fill(ctx, tx, out.Items)
			}
			return "", out, err
		})
	}
}

// idOf is a source body's identifier.
func idOf(b any) string {
	switch b := b.(type) {
	case *fragmentBody:
		return b.ID
	case *profileBody:
		return b.ID
	case *assignmentBody:
		return b.ID
	case *fragmentRevisionBody:
		return b.ID
	case *profileRevisionBody:
		return b.ID
	case *assignmentRevisionBody:
		return b.ID
	}
	return ""
}

// headList answers the heads the reader may read: a cluster's, and a shared head, which belongs to
// no cluster and is read with a role on any cluster (§10.6), where shared.
func headList[T any](p id.Prefix, query string, shared bool, scan func(scanner) (T, error)) readFunc {
	visible := readable{}.term("cluster", 3)
	if shared {
		visible = `(cluster IS NULL OR ` + visible + `)`
	}
	return listed(p, query+` WHERE id > $1 AND `+visible+` ORDER BY id LIMIT $2`, func(r *sql.Rows) (T, string, error) {
		b, err := scan(r)
		return b, idOf(b), err
	})
}

// revisionItem answers one revision; fill reads its rows.
func revisionItem[T any](p id.Prefix, query string, scan func(scanner) (T, error), fill func(context.Context, *sql.Tx, []T) error) readFunc {
	return item(p, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		b, err := scan(tx.QueryRowContext(ctx, query+` WHERE r.id = $1`, v))
		if err == nil && fill != nil {
			err = fill(ctx, tx, []T{b})
		}
		return "", b, err
	})
}

// sourceReads are the routes' read functions by pattern.
var sourceReads = map[string]readFunc{
	"/fragments":      headList(id.Fragment, selectFragment, true, scanFragment),
	"/fragments/{id}": fragmentItem,
	"/fragments/{id}/revisions": revisionsOf(id.Fragment, id.FragmentRevision, "fragment", selectFragmentRevision+
		` JOIN fragment h ON h.owner = r.owner AND h.name = r.name WHERE h.id = $3
		AND r.number > COALESCE((SELECT c.number FROM fragment_revision c WHERE c.id = $1 AND c.owner = h.owner AND c.name = h.name), 0)
		ORDER BY r.number LIMIT $2`,
		scanFragmentRevision, withReferences),
	"/fragment-revisions/{id}": revisionItem(id.FragmentRevision, selectFragmentRevision, scanFragmentRevision, withReferences),

	"/profiles": headList(id.Profile, selectProfile, true, scanProfile),
	"/profiles/{id}": headItem(id.Profile, selectProfile, scanProfile,
		func(b *profileBody) string { return etag(b.HeadRevision, b.token) }),
	"/profiles/{id}/revisions": revisionsOf(id.Profile, id.ProfileRevision, "profile", selectProfileRevision+
		` JOIN profile h ON h.owner = r.owner AND h.name = r.name WHERE h.id = $3
		AND r.number > COALESCE((SELECT c.number FROM profile_revision c WHERE c.id = $1 AND c.owner = h.owner AND c.name = h.name), 0)
		ORDER BY r.number LIMIT $2`,
		scanProfileRevision, withPins),
	"/profile-revisions/{id}": revisionItem(id.ProfileRevision, selectProfileRevision, scanProfileRevision, withPins),

	"/assignments": headList(id.Assignment, selectAssign, false, scanAssignment),
	"/assignments/{id}": headItem(id.Assignment, selectAssign, scanAssignment,
		func(b *assignmentBody) string { return etag(b.HeadRevision, b.token) }),
	"/assignments/{id}/revisions": revisionsOf(id.Assignment, id.AssignmentRevision, "assignment", selectAssignmentRevision+
		` JOIN assignment h ON h.machine = r.machine WHERE h.id = $3
		AND r.number > COALESCE((SELECT c.number FROM assignment_revision c WHERE c.id = $1 AND c.machine = h.machine), 0)
		ORDER BY r.number LIMIT $2`,
		scanAssignmentRevision, withSelections),
	"/assignment-revisions/{id}": revisionItem(id.AssignmentRevision, selectAssignmentRevision, scanAssignmentRevision, withSelections),
}

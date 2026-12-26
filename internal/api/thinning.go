package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// PUT /drafts/{id}/import-bases/{machine} (persistence-api.md §3.2.2): the draft's import base for a
// machine becomes a thinner one, derived from the root, the import base of the machine's Applied
// release. Nothing here reads a secret, a provider or a node: the derivation is of the stored document
// alone, and a path is neither stored nor logged (a refusal names it in its answer only).

func importBaseThinning() effectRoute {
	return effectRoute{action: "draft.import-base.thin", input: func() input { return &thinInput{} }, effect: thinImportBase}
}

type thinInput struct {
	Remove []string `json:"remove"`
}

func (in *thinInput) check(*API) error {
	if in.Remove == nil || len(in.Remove) > ingest.MaxThinPaths {
		return fmt.Errorf("remove must list 0 to %d paths", ingest.MaxThinPaths)
	}
	return nil
}

// thinEntry is the entry the answer names (§3.2.2).
type thinEntry struct {
	Kind     string `json:"kind"`
	Machine  string `json:"machine"`
	Revision string `json:"revision"`
}

type thinAnswer struct {
	Draft string    `json:"draft"`
	Entry thinEntry `json:"entry"`
}

func thinImportBase(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*thinInput)
	d, err := lockDraft(ctx, tx, q)
	if err != nil {
		return result{}, err
	}
	k, err := keyOf(ctx, tx, q, d, "assignment") // the machine must be in the draft's cluster
	if err != nil {
		return result{}, err
	}
	var root sql.NullString
	switch err := tx.QueryRowContext(ctx, `SELECT m.import_base_revision FROM machine_state s
		JOIN release_machine m ON m.release = s.applied_release AND m.machine = s.machine
		WHERE s.machine = $1`, k.machine).Scan(&root); {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, refuse(http.StatusConflict, "conflict", "the machine has no Applied release to thin an import base of").
			with("rule", "no-applied").with("machine", k.machine)
	case err != nil:
		return result{}, err
	}
	// The caller reads the root's document first, whatever the paths are (§3.2.2): a refusal is the
	// document read's own and tells nothing about a path.
	body, err := readImportBaseDocument(ctx, tx, q, root.String)
	if err != nil {
		return result{}, err
	}
	if len(in.Remove) == 0 { // an undo needs the split it undoes (§3.2.2 "Undoing")
		var split bool
		if err := tx.QueryRowContext(ctx, `SELECT sb.id IS NOT NULL FROM machine_state st JOIN machine m ON m.id = st.machine`+importBaseJoins+`
			WHERE st.machine = $2`, d.id, k.machine).Scan(&split); err != nil {
			return result{}, err
		}
		if !split {
			return result{}, refuse(http.StatusConflict, "conflict", "No published split of this machine waits for an apply, so there is nothing to undo. "+
				"If the split is applied, leave its fragments as they are and discard this draft.").with("rule", "no-split").with("machine", k.machine)
		}
	}
	decl, role, err := importBaseDeclarations(ctx, tx, root.String)
	if err != nil {
		return result{}, err
	}
	var thinned ingest.Sanitized
	if len(in.Remove) == 0 { // the root's own document: publication compiles on the root itself (§3.2.2 "Undoing")
		thinned, err = ingest.Stored(body.Document, decl)
	} else {
		thinned, err = ingest.Thin([]byte(body.Document), decl, in.Remove)
	}
	if ref := (*ingest.Refusal)(nil); errors.As(err, &ref) {
		r := refuse(http.StatusUnprocessableEntity, "validation-failed", "a path cannot be removed from this import base").with("rule", "import-base")
		if len(ref.Paths) > 0 {
			r = r.with("path", ref.Paths[0])
		}
		return result{}, r
	} else if err != nil {
		return result{}, err
	}
	ibr, err := writeThinned(ctx, tx, q, d, k.machine, root.String, role, thinned)
	if err != nil {
		return result{}, err
	}
	return d.respond(ctx, tx, thinAnswer{Draft: d.id, Entry: thinEntry{Kind: "import-base", Machine: k.machine, Revision: ibr}}, k.machine, ibr)
}

// writeThinned stores thinned as the draft's import base of machine, derived from root, and returns its
// revision. The revision holds the document, the declarations of what remains, the parent's machine role and
// the caller as author; no baseline, digest or removed-hostname record (§3.2.2).
func writeThinned(ctx context.Context, tx *sql.Tx, q *request, d lockedDraft, machine, root string, role sql.NullString,
	thinned ingest.Sanitized) (string, error) {
	emb, err := json.Marshal(append([]ingest.Embedded{}, thinned.Declarations().Embedded...))
	if err != nil {
		return "", err
	}
	ibr := id.New(id.ImportBase)
	docs := thinned.Documents()
	if _, err := tx.ExecContext(ctx, `INSERT INTO import_base_revision (id, machine, parent, document, embedded, machine_role, document_kinds, created_at, author)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now(), $8)`, ibr, machine, root, string(docs), emb, role, recordedKinds(docs), q.principal.ID); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO import_base_reference (revision, name, kind, version, encoding, generation)
		SELECT $1, name, kind, version, encoding, generation FROM import_base_reference WHERE revision = $2`, ibr, root); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
		VALUES ($1, $2, 'import-base', $3, $4)
		ON CONFLICT (draft, machine) DO UPDATE SET import_base_revision = EXCLUDED.import_base_revision`,
		d.id, d.cluster, machine, ibr)
	return ibr, err
}

// rootOrAbsent is the root a stale-input conflict names: the revision, or "absent" for a machine with
// no Applied release.
func rootOrAbsent(root string) string {
	if root == "" {
		return "absent"
	}
	return root
}

// importBaseDeclarations is the declarations a stored revision holds, from its embedded column and its
// reference rows, and its machine role.
func importBaseDeclarations(ctx context.Context, tx *sql.Tx, rev string) (ingest.Declarations, sql.NullString, error) {
	decl := ingest.Declarations{References: map[string]ingest.Reference{}}
	var emb []byte
	var role sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT embedded, machine_role FROM import_base_revision WHERE id = $1`, rev).Scan(&emb, &role); err != nil {
		return decl, role, err
	}
	if err := json.Unmarshal(emb, &decl.Embedded); err != nil {
		return decl, role, err
	}
	err := eachRow(ctx, tx, `SELECT name, kind, coalesce(version, 0), coalesce(encoding, '') FROM import_base_reference WHERE revision = $1`, rev,
		func(row *sql.Rows) error {
			var name, kind string
			var r ingest.Reference
			if err := row.Scan(&name, &kind, &r.Version, &r.Encoding); err != nil {
				return err
			}
			r.Kind = provider.Kind(kind)
			decl.References[name] = r
			return nil
		})
	return decl, role, err
}

package api

import (
	"context"
	"database/sql"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
)

// unnamedImagesBody is GET /clusters/{id}/unnamed-images's answer (persistence-api.md §3.2): the
// cluster's machines that leave a Kubernetes image to the default of their Talos, and those whose
// configuration cannot be read. Machines and component names only, never an image or a text.
type unnamedImagesBody struct {
	Unnamed    []unnamedMachine  `json:"unnamed"`
	Unreadable []namedMachineRef `json:"unreadable"`
}

type unnamedMachine struct {
	namedMachineRef
	Images []string `json:"images"`
}

type namedMachineRef struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

// getUnnamedImages reads what each machine holds: after an apply its Applied release, after an adoption
// (which sends nothing) the import base of the release it adopted, and before either its newest
// import. A name that is saved or imported and not applied has not reached the machine. A
// machine with no release and no import has no configuration and is not listed.
var getUnnamedImages = item(id.Cluster, func(ctx context.Context, tx *sql.Tx, cluster string) (string, any, error) {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT true FROM cluster WHERE id = $1`, cluster).Scan(&exists); err != nil {
		return "", nil, err // sql.ErrNoRows is 404
	}
	body := unnamedImagesBody{Unnamed: []unnamedMachine{}, Unreadable: []namedMachineRef{}}
	err := eachRow(ctx, tx, `SELECT m.id, m.name, s.applied_release IS NOT NULL, CASE
			WHEN s.applied_source = 'operation' THEN rm.redacted
			WHEN s.applied_release IS NOT NULL THEN adopted.document
			ELSE (SELECT ib.document FROM import_base_revision ib WHERE ib.machine = m.id AND ib.parent IS NULL
				ORDER BY ib.created_at DESC, ib.id DESC LIMIT 1) END
		FROM machine m JOIN machine_state s ON s.machine = m.id
		LEFT JOIN release_machine rm ON rm.release = s.applied_release AND rm.machine = m.id
		LEFT JOIN import_base_revision adopted ON adopted.id = rm.import_base_revision
		WHERE m.cluster = $1 ORDER BY m.id`, cluster,
		func(row *sql.Rows) error {
			var m namedMachineRef
			var applied bool
			var text sql.NullString
			if err := row.Scan(&m.ID, &m.Name, &applied, &text); err != nil {
				return err
			}
			if !applied && !text.Valid {
				return nil
			}
			n, err := compile.ImageNaming(text.String)
			switch {
			case err != nil || text.String == "":
				body.Unreadable = append(body.Unreadable, m)
			case len(n.Unnamed) > 0:
				body.Unnamed = append(body.Unnamed, unnamedMachine{m, n.Unnamed})
			}
			return nil
		})
	return "", body, err
})

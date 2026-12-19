package api

import (
	"context"
	"database/sql"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/role"

	"github.com/ginsys/bronzeward/internal/talos/signer"
)

// handoutAction is the act a handed-out talosconfig records.
const handoutAction = "cluster.talosconfig-handout"

// talosconfigHandout is POST /clusters/{id}/talosconfigs (persistence-api.md §3.4): an admin
// talosconfig of the cluster, signed from the CA key its latest first-key act names, shown once to
// the person who asked. prepare signs; the transaction re-reads the caller and records the handout,
// and only its commit answers the file.
func talosconfigHandout() effectRoute {
	return effectRoute{action: handoutAction, input: func() input { return &handoutInput{} },
		prepare: func(ctx context.Context, a *API, q *request) error {
			return prepareHandout(ctx, a, q, talosconfigCA)
		}, effect: recordHandout}
}

// talosconfigBody is a handout's 201 body, the only place its private key is ever shown. The file is
// behind a pointer: no verb renders it, encoding/json writes it.
type talosconfigBody struct {
	Act         string    `json:"act"`
	Cluster     string    `json:"cluster"`
	Context     string    `json:"context"`
	Endpoints   []string  `json:"endpoints"`
	Epoch       string    `json:"epoch"`
	NotAfter    time.Time `json:"notAfter"`
	Serial      string    `json:"serial"`
	Talosconfig *string   `json:"talosconfig"`
}

// talosconfigCA reads the cluster's Talos CA and the control planes' endpoints.
func talosconfigCA(ctx context.Context, a *API, _ *request, cluster, name, _ string) (handoutCA, string, error) {
	ca := handoutCA{name: "Talos"}
	key, cause, err := a.actKey(ctx, cluster)
	if err != nil {
		return ca, cause, err
	}
	if ca.end, err = signer.AuthorityNotAfter(key); err != nil {
		return ca, "", err
	}
	endpoints, err := controlPlaneEndpoints(ctx, a.db, cluster)
	if err != nil {
		return ca, "", err
	}
	ca.sign = func(now time.Time, life, max time.Duration) (*signedHandout, error) {
		cert, err := signer.Sign(key, role.Admin, now, life, max)
		if err != nil {
			return nil, err
		}
		b, err := cert.Handout(name, endpoints)
		if err != nil {
			return nil, err
		}
		file := string(b) // behind a pointer so a verb prints no text from it, as signer.Cert's key is
		v := cert.CA()
		return &signedHandout{serial: cert.Serial(), notAfter: cert.NotAfter(), table: "talosconfig_handout",
			insert: func(ctx context.Context, tx *sql.Tx, act, cluster string, seconds int64) error {
				_, err := tx.ExecContext(ctx, `INSERT INTO talosconfig_handout (act, cluster, key_path, key_version, key_created_time, serial, not_after, lifetime_seconds)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
					act, cluster, v.Path, v.Version, v.CreatedTime.UTC(), cert.Serial(), cert.NotAfter(), seconds)
				return err
			},
			body: func(act, cluster, epoch string) any {
				return &talosconfigBody{Act: act, Cluster: cluster, Context: name, Endpoints: endpoints, Epoch: epoch,
					NotAfter: cert.NotAfter().UTC(), Serial: cert.Serial(), Talosconfig: &file}
			}}, nil
	}
	return ca, "", nil
}

// controlPlaneEndpoints are the Talos endpoints of the cluster's machines whose served role, that of
// the newest import base revision, is controlplane, by machine name. None known gives none: no
// address is guessed.
func controlPlaneEndpoints(ctx context.Context, db *sql.DB, cluster string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.talos_endpoint FROM machine m WHERE m.cluster = $1 AND
		(SELECT ib.machine_role FROM import_base_revision ib WHERE ib.machine = m.id
			ORDER BY ib.created_at DESC, ib.id DESC LIMIT 1) = 'controlplane'
		ORDER BY m.name, m.id`, cluster)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	endpoints := []string{}
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			return nil, err
		}
		endpoints = append(endpoints, e)
	}
	return endpoints, rows.Err()
}

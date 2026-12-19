package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/siderolabs/talos/pkg/machinery/role"

	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/talos/signer"
)

// handoutAction is the act a handed-out talosconfig records.
const handoutAction = "cluster.talosconfig-handout"

// talosconfigHandout is POST /clusters/{id}/talosconfigs (persistence-api.md §3.4): an admin
// talosconfig of the cluster, signed from the CA key its latest first-key act names, shown once to
// the person who asked. prepare signs; the transaction re-reads the caller and records the handout,
// and only its commit answers the file.
func talosconfigHandout() effectRoute {
	return effectRoute{action: handoutAction, input: func() input { return &talosconfigInput{} },
		prepare: prepareTalosconfig, effect: recordTalosconfig}
}

type talosconfigInput struct {
	LifetimeSeconds askedSeconds `json:"lifetimeSeconds"`
}

// askedSeconds is lifetimeSeconds as sent: nil when the body has no such member. A null is not an
// absent one, so it does not select the default.
type askedSeconds struct{ n *int64 }

func (a *askedSeconds) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return errors.New("lifetimeSeconds must be a number")
	}
	return json.Unmarshal(b, &a.n)
}

// check holds the bound no deployment can raise; the deployment's own maximum is prepare's, so that
// a repeat of an accepted request is answered as one after the maximum was lowered.
func (in *talosconfigInput) check(*API) error {
	const most = int64(config.MaxHandoutLifetime / time.Second)
	if s := in.LifetimeSeconds.n; s != nil && (*s < 1 || *s > most) {
		return fmt.Errorf("lifetimeSeconds must be from 1 to %d", most)
	}
	return nil
}

// signedHandout is what prepare signed and the transaction records and answers.
type signedHandout struct {
	cert      signer.Cert
	file      *string // behind a pointer so a verb prints no text from it, as signer.Cert's key is
	context   string
	endpoints []string
	lifetime  time.Duration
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

// handoutRepeat is what a repeat of a handout answers: the file was shown once, to the request that
// committed it.
const handoutRepeat = "handed out; shown once"

const supplyFirstKey = "supply a first key (POST /clusters/{id}/first-keys)"

func prepareTalosconfig(ctx context.Context, a *API, q *request) error {
	in := q.input.(*talosconfigInput)
	cluster := q.r.PathValue("id")
	notFound := refuse(http.StatusNotFound, "not-found", "no such cluster")
	if id.MustHave(cluster, id.Cluster) != nil {
		return notFound
	}
	var name string
	switch err := a.db.QueryRowContext(ctx, `SELECT name FROM cluster WHERE id = $1`, cluster).Scan(&name); {
	case errors.Is(err, sql.ErrNoRows):
		return notFound.with("cluster", cluster)
	case err != nil:
		return fmt.Errorf("%w: %w", errUnavailable, err)
	}
	longest := a.d.handoutMax
	var asked time.Duration
	if s := in.LifetimeSeconds.n; s != nil {
		if asked = time.Duration(*s) * time.Second; asked > longest {
			return lifetimeRefusal("handout-lifetime-above-maximum", "lifetimeSeconds is above handouts.maxLifetime", longest)
		}
	}
	unavailable := func(cause, detail string) error {
		return refuse(http.StatusServiceUnavailable, "talos-access-unavailable", detail).with("cluster", cluster).with("cause", cause)
	}
	key, cause, err := a.actKey(ctx, cluster)
	switch {
	case err == nil:
	case cause == "":
		return fmt.Errorf("%w: %w", errUnavailable, err)
	case cause == "absent":
		return unavailable(cause, noFirstKeyDetail)
	case cause == "version-gone" || cause == "version-changed":
		return unavailable(cause, "the cluster's Talos CA key is no longer the one its first-key act names; "+supplyFirstKey)
	default:
		return unavailable(cause, "the cluster's Talos CA key could not be read from the secret store")
	}
	unusable := func(err error) error {
		if errors.Is(err, signer.ErrSign) {
			return unavailable("malformed", "the cluster's stored Talos CA key cannot sign; "+supplyFirstKey)
		}
		return err
	}
	end, err := signer.AuthorityNotAfter(key)
	if err != nil {
		return unusable(err)
	}
	endpoints, err := controlPlaneEndpoints(ctx, a.db, cluster)
	if err != nil {
		return fmt.Errorf("%w: %w", errUnavailable, err)
	}
	// Read the clock after every wait, so that none of it eats the lifetime. A node refuses a
	// certificate once its CA has lapsed, so none is signed past that instant.
	now := time.Now()
	remaining := end.Sub(now).Truncate(time.Second)
	if remaining < time.Second {
		return unavailable("authority-expired", "the cluster's Talos CA certificate has expired; rotate the Talos CA and "+supplyFirstKey)
	}
	life := asked
	if in.LifetimeSeconds.n == nil {
		life = min(config.DefaultHandoutLifetime, longest, remaining)
	} else if asked > remaining {
		return lifetimeRefusal("handout-lifetime-outlasts-authority", "lifetimeSeconds would outlast the cluster's Talos CA certificate", remaining)
	}
	cert, err := signer.Sign(key, role.Admin, now, life, longest+signer.RoundingSlack)
	if err != nil {
		return unusable(err)
	}
	b, err := cert.Handout(name, endpoints)
	if err != nil {
		return err
	}
	file := string(b)
	q.handout = &signedHandout{cert: cert, file: &file, context: name, endpoints: endpoints, lifetime: life}
	return nil
}

// lifetimeRefusal is the 422 of a lifetime that is refused and never shortened; most is the longest
// that would be met now.
func lifetimeRefusal(rule, detail string, most time.Duration) error {
	return refuse(http.StatusUnprocessableEntity, "validation-failed", detail).
		with("rule", rule).with("maximumSeconds", int64(most/time.Second))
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

// recordTalosconfig writes the handout's row for its act. The caller's role and identity are read
// again under the principal's lock first: the file was signed before the transaction.
func recordTalosconfig(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	cluster := q.r.PathValue("id")
	h := q.handout
	if h == nil {
		return result{}, errors.New("a handout reached its transaction with nothing signed")
	}
	if err := holdActor(ctx, tx, q); err != nil {
		return result{}, err
	}
	key := h.cert.CA()
	if _, err := tx.ExecContext(ctx, `INSERT INTO talosconfig_handout (act, cluster, key_path, key_version, key_created_time, serial, not_after, lifetime_seconds)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		q.actID, cluster, key.Path, key.Version, key.CreatedTime.UTC(), h.cert.Serial(), h.cert.NotAfter(), int64(h.lifetime/time.Second)); err != nil {
		// A deletion committed after prepare signed (persistence-api.md §3.6): the cluster is gone.
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23503" && pe.ConstraintName == "talosconfig_handout_cluster_fkey" {
			return result{}, refuse(http.StatusNotFound, "not-found", "no such cluster")
		}
		return result{}, err
	}
	body := &talosconfigBody{Act: q.actID, Cluster: cluster, Context: h.context, Endpoints: h.endpoints, Epoch: q.epoch,
		NotAfter: h.cert.NotAfter().UTC(), Serial: h.cert.Serial(), Talosconfig: h.file}
	// Run behind the transaction's last lock: a certificate that lapsed while any of them was waited
	// for is not handed out.
	lapsed := func(context.Context, *sql.Tx) error {
		if !time.Now().Before(h.cert.NotAfter()) {
			return fmt.Errorf("%w: the certificate lapsed before the commit", errUnavailable)
		}
		return nil
	}
	return result{status: http.StatusCreated, body: body, subjects: []string{cluster}, atActOrder: lapsed,
		stored: &storedResult{status: http.StatusConflict, body: problemDoc(q.id, refuse(http.StatusConflict, "conflict", handoutRepeat))}}, nil
}

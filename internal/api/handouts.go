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

	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/talos/signer"
)

// What the two handed-out certificates share (persistence-api.md §3.4): the body, the lifetime rules,
// the causes of a CA that cannot sign, the record's transaction and the answer a repeat gets.

type handoutInput struct {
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
func (in *handoutInput) check(*API) error {
	const most = int64(config.MaxHandoutLifetime / time.Second)
	if s := in.LifetimeSeconds.n; s != nil && (*s < 1 || *s > most) {
		return fmt.Errorf("lifetimeSeconds must be from 1 to %d", most)
	}
	return nil
}

// handoutCA is the CA one handout signs from, as its route read it: what a refusal calls it, when its
// certificate lapses, and the signing of the file from it.
type handoutCA struct {
	name string // "Talos" or "Kubernetes"
	end  time.Time
	sign func(now time.Time, life, max time.Duration) (*signedHandout, error)
}

// readHandoutCA reads a route's CA for one cluster. A failure carries its cause for
// talos-access-unavailable; a database failure and a cancelled ctx carry none.
type readHandoutCA func(ctx context.Context, a *API, q *request, cluster, name, endpoint string) (handoutCA, string, error)

// signedHandout is what prepare signed and the transaction records and answers.
type signedHandout struct {
	serial   string
	notAfter time.Time
	lifetime time.Duration
	table    string // the record's table
	insert   func(ctx context.Context, tx *sql.Tx, act, cluster string, seconds int64) error
	body     func(act, cluster, epoch string) any // the one answer that holds the key
}

// handoutRepeat is what a repeat of a handout answers: the file was shown once, to the request that
// committed it.
const handoutRepeat = "handed out; shown once"

const supplyFirstKey = "supply a first key (POST /clusters/{id}/first-keys)"

// prepareHandout signs a handout's certificate, before the transaction that records it.
func prepareHandout(ctx context.Context, a *API, q *request, read readHandoutCA) error {
	in := q.input.(*handoutInput)
	cluster := q.r.PathValue("id")
	notFound := refuse(http.StatusNotFound, "not-found", "no such cluster")
	if id.MustHave(cluster, id.Cluster) != nil {
		return notFound
	}
	var name, endpoint string
	switch err := a.db.QueryRowContext(ctx, `SELECT name, endpoint FROM cluster WHERE id = $1`, cluster).Scan(&name, &endpoint); {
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
	ca, cause, err := read(ctx, a, q, cluster, name, endpoint)
	unusable := func(err error) error {
		if errors.Is(err, signer.ErrSign) {
			return unavailable("malformed", "the cluster's stored "+ca.name+" CA key cannot sign; "+supplyFirstKey)
		}
		return err
	}
	switch {
	case err == nil:
	case errors.Is(err, signer.ErrSign):
		return unusable(err)
	case cause == "":
		return fmt.Errorf("%w: %w", errUnavailable, err)
	case cause == "absent":
		return unavailable(cause, noFirstKeyDetail)
	case cause == "no-kubernetes-ca":
		return unavailable(cause, "the cluster's latest first key holds no Kubernetes CA key; "+supplyFirstKey+
			" that holds one: a secrets bundle, a control plane machine configuration or a talosconfig")
	case cause == "version-gone" || cause == "version-changed":
		return unavailable(cause, "the cluster's "+ca.name+" CA key is no longer the one its first-key act names; "+supplyFirstKey)
	default:
		return unavailable(cause, "the cluster's "+ca.name+" CA key could not be read from the secret store")
	}
	// Read the clock after every wait, so that none of it eats the lifetime. A node and the API server
	// refuse a certificate once its CA has lapsed, so none is signed past that instant.
	now := time.Now()
	remaining := ca.end.Sub(now).Truncate(time.Second)
	if remaining < time.Second {
		return unavailable("authority-expired", "the cluster's "+ca.name+" CA certificate has expired; rotate the "+ca.name+" CA and "+supplyFirstKey)
	}
	life := asked
	if in.LifetimeSeconds.n == nil {
		life = min(config.DefaultHandoutLifetime, longest, remaining)
	} else if asked > remaining {
		return lifetimeRefusal("handout-lifetime-outlasts-authority", "lifetimeSeconds would outlast the cluster's "+ca.name+" CA certificate", remaining)
	}
	h, err := ca.sign(now, life, longest+signer.RoundingSlack)
	if err != nil {
		return unusable(err)
	}
	h.lifetime = life
	q.handout = h
	return nil
}

// lifetimeRefusal is the 422 of a lifetime that is refused and never shortened; most is the longest
// that would be met now.
func lifetimeRefusal(rule, detail string, most time.Duration) error {
	return refuse(http.StatusUnprocessableEntity, "validation-failed", detail).
		with("rule", rule).with("maximumSeconds", int64(most/time.Second))
}

// recordHandout writes the handout's row for its act. The caller's role and identity are read again
// under the principal's lock first: the file was signed before the transaction.
func recordHandout(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	cluster := q.r.PathValue("id")
	h := q.handout
	if h == nil {
		return result{}, errors.New("a handout reached its transaction with nothing signed")
	}
	if err := holdActor(ctx, tx, q); err != nil {
		return result{}, err
	}
	if err := h.insert(ctx, tx, q.actID, cluster, int64(h.lifetime/time.Second)); err != nil {
		// A deletion committed after prepare signed (persistence-api.md §3.6): the cluster is gone.
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23503" && pe.ConstraintName == h.table+"_cluster_fkey" {
			return result{}, refuse(http.StatusNotFound, "not-found", "no such cluster")
		}
		return result{}, err
	}
	// Run behind the transaction's last lock: a certificate that lapsed while any of them was waited
	// for is not handed out.
	lapsed := func(context.Context, *sql.Tx) error {
		if !time.Now().Before(h.notAfter) {
			return fmt.Errorf("%w: the certificate lapsed before the commit", errUnavailable)
		}
		return nil
	}
	return result{status: http.StatusCreated, body: h.body(q.actID, cluster, q.epoch), subjects: []string{cluster}, atActOrder: lapsed,
		stored: &storedResult{status: http.StatusConflict, body: problemDoc(q.id, refuse(http.StatusConflict, "conflict", handoutRepeat))}}, nil
}

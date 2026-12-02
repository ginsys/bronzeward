package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/staging"
)

// POST /ingestions starts an import (persistence-api.md §8, §9.2). It is T11 (§5): the key lock,
// the installation state FOR SHARE, the draft FOR UPDATE, a due claim of the draft revision's
// running operation written abandoned, then the staging claim held and its ingest operation
// running, together, only if this process's epoch is the current one (§5.1).
// Its fingerprint is keyed (§7.1): the document is HMACed, never stored. The runner takes the
// job after the COMMIT.
func ingestionStart() effectRoute {
	return effectRoute{action: "ingestion.start", input: func() input { return &ingestionInput{} }, effect: startIngestion,
		keyed: "document"}
}

// maxMarks bounds a request's marks; every mark is a path into the document.
const maxMarks = 1024

type ingestionInput struct {
	Kind         string              `json:"kind"`
	Machine      string              `json:"machine"`
	Draft        string              `json:"draft"`
	Source       string              `json:"source"`
	Staging      string              `json:"staging"`
	Review       bool                `json:"review"`
	Marks        []string            `json:"marks"`
	Document     ingest.Unresolved   `json:"document"`
	Declarations ingest.Declarations `json:"declarations"`
	marks        []ingest.Path
}

func (in *ingestionInput) check(*API) error {
	switch {
	case in.Kind != "import" && in.Kind != "drift-adoption":
		return errors.New("kind must be import or drift-adoption")
	case in.Kind == "drift-adoption" && in.Source != "machine":
		return errors.New("a drift adoption's source must be machine")
	case in.Source != "machine" && in.Source != "document":
		return errors.New("source must be machine or document")
	case in.Staging != "transient" && in.Staging != "encrypted":
		return errors.New("staging must be transient or encrypted")
	case id.MustHave(in.Machine, id.Machine) != nil:
		return errors.New("machine must be an mch identifier")
	case id.MustHave(in.Draft, id.Draft) != nil:
		return errors.New("draft must be a drf identifier")
	case in.Source == "document" && in.Document.Size() == 0:
		return errors.New("document is required with source document")
	case in.Source == "machine" && in.Document.Size() != 0:
		return errors.New("document is not accepted with source machine")
	case len(in.Declarations.References) > 0:
		return errors.New("declarations.references is not served yet")
	case len(in.Marks) > maxMarks:
		return fmt.Errorf("at most %d marks", maxMarks)
	}
	in.marks = make([]ingest.Path, len(in.Marks))
	for i, s := range in.Marks {
		p, err := ingest.ParsePath(s)
		if err != nil {
			return fmt.Errorf("marks[%d] is not a compilation §2.2 path", i)
		}
		in.marks[i] = p
	}
	return nil
}

// keyedDigest covers the document. A source machine request carries none; its fingerprint is
// still keyed (§7.1), over the request alone.
func (in *ingestionInput) keyedDigest(ctx context.Context, h ingest.HMAC, material []byte, version int) (provider.Digest, error) {
	if in.Source == "machine" {
		return ingest.FingerprintRequest(ctx, h, material, version)
	}
	return ingest.Fingerprint(ctx, h, material, in.Document, version)
}

// job is one ingestion as the runner takes it from T11: the claim at its generation, the
// operation, the draft revision it binds and the request's input, held in memory only. A source
// machine job has no input yet: the runner reads it from node, the machine as T11 read it. A
// resumed job has none either: the runner decrypts resume, the claim's staged envelope.
type job struct {
	claim    staging.Claim
	op       string
	draft    string
	draftRev int
	marks    []ingest.Path
	decl     ingest.Declarations
	input    ingest.Unresolved
	name     string // the machine's stored name when the request read it, or empty
	node     *node
	resume   *staged
}

// staged is a taken-over claim's payload, the envelope's ciphertext, and its plaintext's digest.
type staged struct {
	ct  provider.Ciphertext
	sum [32]byte
}

// node is a machine's Talos endpoint and the identity its node must report (§3.3): its identity
// key, exactly one of SMBIOS UUID and Talos node ID, and its cluster's Talos cluster ID.
type node struct {
	endpoint                      string
	smbiosUUID, nodeID, clusterID string
}

func startIngestion(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*ingestionInput)
	// The operator review keeps the staged input until it is continued (compilation §3.6), so only
	// an encrypted claim, which holds its envelope, can pause.
	if in.Review && in.Staging != "encrypted" {
		return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed", "a review needs encrypted staging").
			with("rule", "review-needs-encrypted-staging")
	}
	if a.d.owner.ID == "" || a.d.ing == nil {
		return result{}, refuse(http.StatusServiceUnavailable, "dependency-unavailable", "ingestion is not configured; nothing was committed")
	}
	// Rule 5: machine rows before the draft. A machine's cluster never changes, and the claim's
	// key on (machine, cluster) holds the row. A source machine job takes the endpoint and the
	// identity as read here (§3.3).
	var machineCluster string
	var nd node
	var uuid, nodeID, machineName sql.NullString
	switch err := tx.QueryRowContext(ctx, `SELECT m.cluster, m.talos_endpoint, m.smbios_uuid, m.talos_node_id, c.talos_cluster_id, m.name
		FROM machine m JOIN cluster c ON c.id = m.cluster WHERE m.id = $1`, in.Machine).
		Scan(&machineCluster, &nd.endpoint, &uuid, &nodeID, &nd.clusterID, &machineName); {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, refuse(http.StatusNotFound, "not-found", "no such machine").with("machine", in.Machine)
	case err != nil:
		return result{}, err
	}
	nd.smbiosUUID, nd.nodeID = uuid.String, nodeID.String
	var cluster, state, token string
	var rev int
	switch err := tx.QueryRowContext(ctx, `SELECT cluster, state, revision, etag_token FROM draft WHERE id = $1 FOR UPDATE`,
		in.Draft).Scan(&cluster, &state, &rev, &token); {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, refuse(http.StatusNotFound, "not-found", "no such draft").with("draft", in.Draft)
	case err != nil:
		return result{}, err
	case state != "open":
		return result{}, refuse(http.StatusConflict, "conflict", "the draft is not open").with("draft", in.Draft)
	case etag(rev, token) != q.ifMatch:
		return result{}, refuse(http.StatusPreconditionFailed, "precondition-failed", "the draft has moved").with("draft", in.Draft)
	case machineCluster != cluster:
		return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed", "the machine is not in the draft's cluster").
			with("machine", in.Machine).with("draft", in.Draft)
	}
	// A drift adoption ingests a drifted machine (execution and recovery §6.3, choice §10.37). It binds
	// no drift record: the adopt plan does, and its record requires that record still open.
	if in.Kind == "drift-adoption" {
		switch open, err := openDrift(ctx, tx, in.Machine); {
		case err != nil:
			return result{}, err
		case !open.Valid:
			return result{}, refuse(http.StatusConflict, "conflict", "the machine has no open drift record").with("machine", in.Machine)
		}
	}
	// §7.3's natural key, under the draft's lock: one running ingest per draft revision. A running
	// operation whose claim is due is abandoned here first, as the sweep would: a late sweep
	// delays only the clearing of ciphertext, never a start (compilation §3.5). A claim another
	// transaction holds is not waited for: T1 takes its claim before this draft.
	var running, claim string
	switch err := tx.QueryRowContext(ctx, `SELECT id, ingestion FROM operation
		WHERE kind = 'ingest' AND state = 'running' AND draft = $1 AND draft_revision = $2`, in.Draft, rev).Scan(&running, &claim); {
	case err == nil:
		abandoned, err := staging.AbandonDueNoWait(ctx, tx, claim, q.epoch)
		if err != nil {
			return result{}, err
		}
		if !abandoned {
			return result{}, refuse(http.StatusConflict, "conflict", "an ingestion of this draft revision is running").
				with("operation", running)
		}
	case !errors.Is(err, sql.ErrNoRows):
		return result{}, err
	}
	c := staging.Claim{ID: id.New(id.Ingestion), Kind: in.Kind, Mode: in.Staging, Cluster: cluster, Machine: in.Machine, Source: in.Source, Gen: 1}
	if in.Review {
		c.Review = "pending"
	}
	timers := staging.Timers{Lease: a.d.timers.Lease, AbsoluteExpiry: a.d.timers.AbsoluteExpiry}
	owner := a.d.owner
	if a.o.noProcessEpoch { // the control: staging.Create drops its comparison and writes this process's own epoch
		owner = owner.WithoutProcessEpoch()
	}
	if err := staging.Create(ctx, tx, owner, timers, c, q.principal.ID, q.key); err != nil {
		return result{}, err
	}
	// The operation is the claim's, one to one: its owner, generation, epoch and lease (§5.1).
	op := id.New(id.Operation)
	if _, err := tx.ExecContext(ctx, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch, lease_until,
		last_event, draft, draft_revision, ingestion, created_by, created_by_kind, created_role, created_at)
		SELECT $1, 'ingest', 'running', $2, owner, owner_gen, owner_epoch, lease_until, 1, $3, $4, id, $5, $6, $7, now()
		FROM staging_claim WHERE id = $8`,
		op, q.epoch, in.Draft, rev, q.principal.ID, string(q.principal.Kind), string(q.role), c.ID); err != nil {
		return result{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO operation_event (operation, number, epoch, kind, entry, at)
		VALUES ($1, 1, $2, 'ingest', '{"type": "started"}', now())`, op, q.epoch); err != nil {
		return result{}, err
	}
	// The name step 2a compares is the one read here, for this request (compilation.md §2.3 step 2a).
	j := job{claim: c, op: op, draft: in.Draft, draftRev: rev, marks: in.marks, decl: in.Declarations, input: in.Document,
		name: machineName.String}
	if in.Source == "machine" {
		j.node = &nd
	}
	return result{status: http.StatusAccepted, location: prefix + "/operations/" + op,
		body: map[string]string{"operation": op, "ingestion": c.ID}, subjects: []string{op, c.ID, in.Draft, in.Machine},
		operation: op, afterCommit: func() { a.startRunner(j) },
		atActOrder: func(ctx context.Context, tx *sql.Tx) error { return staging.Restart(ctx, tx, c.ID, timers, true) }}, nil
}

// ingestionBody is the ingestion resource (§9.2): its staging claim as every read treats it
// (compilation §3.5) and its ingest operation. An import's claim names its machine; a draft
// update's names its draft and has no operation, so both are null. Review is the operator review's
// state (compilation §3.6), null when none was requested. The owner string, the payload and its
// digest are never answered.
type ingestionBody struct {
	ID              string    `json:"id"`
	Kind            string    `json:"kind"`
	Mode            string    `json:"mode"`
	State           string    `json:"state"`
	Machine         *string   `json:"machine"`
	Draft           string    `json:"draft"`
	Operation       *string   `json:"operation"`
	Review          *string   `json:"review"`
	OwnerGeneration int64     `json:"ownerGeneration"`
	LeaseUntil      time.Time `json:"leaseUntil"`
	ExpiresAt       time.Time `json:"expiresAt"`
	CreatedAt       time.Time `json:"createdAt"`
}

// subjects are the act subjects the ingestion names: the claim, then its operation, draft and
// machine where it has them.
func (b ingestionBody) subjects() []string {
	s := []string{b.ID}
	for _, v := range []*string{b.Operation, &b.Draft, b.Machine} {
		if v != nil && *v != "" {
			s = append(s, *v)
		}
	}
	return s
}

// An import's claim has exactly one ingest operation; a draft update's has none.
// selectIngestionsAt judges each claim's state at the time the SQL term clock names.
func selectIngestionsAt(clock string) string {
	return `SELECT c.id, c.kind, c.mode, c.state, c.machine, COALESCE(o.draft, c.draft), o.id, c.review, c.owner_gen,
		c.lease_until, c.expires_at, c.created_at
	FROM (SELECT id, kind, mode, ` + staging.EffectiveStateAtSQL(clock) + ` AS state, machine, cluster, draft, review, owner_gen, lease_until,
		expires_at, created_at FROM staging_claim) c
	LEFT JOIN operation o ON o.ingestion = c.id`
}

var selectIngestions = selectIngestionsAt("clock_timestamp()")

func scanIngestion(r interface{ Scan(...any) error }) (ingestionBody, error) {
	var b ingestionBody
	err := r.Scan(&b.ID, &b.Kind, &b.Mode, &b.State, &b.Machine, &b.Draft, &b.Operation,
		&b.Review, &b.OwnerGeneration, &b.LeaseUntil, &b.ExpiresAt, &b.CreatedAt)
	return b, err
}

func readIngestion(ctx context.Context, tx *sql.Tx, claim string) (ingestionBody, error) {
	return scanIngestion(tx.QueryRowContext(ctx, selectIngestions+` WHERE c.id = $1`, claim))
}

// ingestionStates are the states an ingestion reads as (compilation §3.5), the values of the
// list's state filter.
var ingestionStates = []string{"held", "paused", "resumed", "released", "abandoned"}

// listIngestions answers the ingestions in identifier order, filtered by state as every read
// treats it and by machine (§9.2). A draft update's claim names no machine, so a machine filter
// never lists it.
func listIngestions(a *API, w http.ResponseWriter, q *request) {
	readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		limit, after, ref := page(q, id.Ingestion)
		if ref != nil {
			return "", nil, ref
		}
		v := q.r.URL.Query()
		state, machine := v.Get("state"), v.Get("machine")
		if (state != "" && !slices.Contains(ingestionStates, state)) || (machine != "" && id.MustHave(machine, id.Machine) != nil) {
			return "", nil, refuse(http.StatusBadRequest, "invalid-request", "state and machine each name a value of their kind")
		}
		out, err := pageRows(ctx, tx, q, limit, after, selectIngestions+` WHERE c.id > $1 AND ($3 = '' OR c.state = $3)
			AND ($4 = '' OR c.machine = $4) AND `+readable{}.term("c.cluster", 5)+` ORDER BY c.id LIMIT $2`,
			func(r *sql.Rows) (ingestionBody, string, error) {
				b, err := scanIngestion(r)
				return b, b.ID, err
			}, append([]any{state, machine}, readableBy(q).args()...)...)
		return "", out, err
	})
}

var getIngestion = item(id.Ingestion, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
	b, err := readIngestion(ctx, tx, v)
	return "", b, err
})

// POST /ingestions/{id}/takeovers is an operator's takeover of an encrypted claim whose lease
// lapsed (§9.2, compilation §3.4), T8: this process becomes the claim's owner at the next
// generation with the claim resumed, its running ingest operation moves with it, and the
// taken-over event is appended under the new generation. The runner then decrypts the envelope
// and goes to T1. A claim with nothing to decrypt is abandoned in the same transaction and its
// operation fails ingestion-abandoned; the answer is still 202 at the operation.
func ingestionTakeover() effectRoute {
	return effectRoute{action: "ingestion.takeover", input: func() input { return &takeoverInput{} }, effect: takeOverIngestion}
}

type takeoverInput struct{}

func (*takeoverInput) check(*API) error { return nil }

func takeOverIngestion(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	claim := q.r.PathValue("id")
	notFound := refuse(http.StatusNotFound, "not-found", "no such ingestion")
	if id.MustHave(claim, id.Ingestion) != nil {
		return result{}, notFound
	}
	if a.d.owner.ID == "" || a.d.ing == nil {
		return result{}, refuse(http.StatusServiceUnavailable, "dependency-unavailable", "ingestion is not configured; nothing was committed")
	}
	tk, err := staging.TakeOver(ctx, tx, a.d.owner, a.d.timers.Lease, claim)
	conflict := func(detail string) (result, error) {
		return result{}, refuse(http.StatusConflict, "conflict", detail).with("ingestion", claim)
	}
	switch {
	case errors.Is(err, staging.ErrNoClaim):
		return result{}, notFound
	case errors.Is(err, staging.ErrNotEncrypted):
		return conflict("only an encrypted claim is taken over")
	case errors.Is(err, staging.ErrPaused):
		return conflict("the ingestion is paused for the operator's review")
	case errors.Is(err, staging.ErrEnded):
		return conflict("the ingestion has ended")
	case errors.Is(err, staging.ErrLeaseLive):
		return conflict("the claim's lease has not lapsed")
	case errors.Is(err, staging.ErrClaimEpoch):
		return conflict("the claim predates the current epoch")
	case err != nil:
		return result{}, err
	}
	j := job{claim: tk.Claim}
	if err := tx.QueryRowContext(ctx, `SELECT id, draft, draft_revision FROM operation WHERE ingestion = $1 AND state = 'running'`,
		claim).Scan(&j.op, &j.draft, &j.draftRev); err != nil {
		return result{}, err
	}
	res := result{status: http.StatusAccepted, location: prefix + "/operations/" + j.op,
		body: map[string]string{"operation": j.op, "ingestion": claim}, subjects: []string{j.op, claim, j.draft, tk.Claim.Machine},
		operation: j.op}
	if tk.Payload == nil {
		ref := refuse(http.StatusConflict, "ingestion-abandoned", "the claim held no staged envelope to resume; ingest the input again")
		entry := map[string]any{"type": "failed", "code": "ingestion-abandoned", "cause": "nothing-to-decrypt"}
		return res, a.finish(ctx, tx, j, "failed", nil, problemDoc(j.op, ref), entry)
	}
	if err := a.event(ctx, tx, j, map[string]any{"type": "taken-over", "generation": tk.Claim.Gen}); err != nil {
		return result{}, err
	}
	j.resume = &staged{ct: provider.Ciphertext(tk.Payload), sum: tk.Digest}
	res.afterCommit = func() { a.startRunner(j) }
	// The absolute expiry passing in the act-order wait refuses the takeover, as it would before its
	// write.
	res.atActOrder = func(ctx context.Context, tx *sql.Tx) error {
		err := staging.Restart(ctx, tx, claim, staging.Timers{Lease: a.d.timers.Lease}, false)
		if errors.Is(err, staging.ErrEnded) {
			_, err = conflict("the ingestion has ended")
		}
		return err
	}
	return res, nil
}

// POST /ingestions/{id}/abandonments is an operator's abandonment (§9.2, compilation §3.2), T11:
// a claim live as read is written abandoned with its payload cleared, and its running ingest
// operation fails ingestion-abandoned with its terminal event (§8.2). A claim a read already
// treats as abandoned has ended: it refuses 409 and is left for the sweep (compilation §3.5). It is not owner-fenced: a runner still holding the claim is refused at its next
// statement. The claim is locked before its operation, as every claim transaction takes them.
func ingestionAbandonment() effectRoute {
	return effectRoute{action: "ingestion.abandon", input: func() input { return &abandonInput{} }, effect: abandonIngestion}
}

type abandonInput struct{}

func (*abandonInput) check(*API) error { return nil }

func abandonIngestion(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	claim := q.r.PathValue("id")
	notFound := refuse(http.StatusNotFound, "not-found", "no such ingestion")
	if id.MustHave(claim, id.Ingestion) != nil {
		return result{}, notFound
	}
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM staging_claim WHERE id = $1 FOR UPDATE`, claim); err != nil {
		return result{}, err
	}
	var live bool
	// The state as read (compilation §3.5): a claim a read treats as abandoned has ended, and the
	// sweep writes it. A second statement reads it, after any wait for the row: the locking
	// statement would judge the deadlines as they stood before the wait.
	switch err := tx.QueryRowContext(ctx, `SELECT `+staging.EffectiveStateSQL+` IN ('held', 'paused', 'resumed') FROM staging_claim
		WHERE id = $1`, claim).Scan(&live); {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, notFound
	case err != nil:
		return result{}, err
	case !live:
		return result{}, refuse(http.StatusConflict, "conflict", "the ingestion has ended").with("ingestion", claim)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE staging_claim SET state = 'abandoned', payload = NULL, payload_digest = NULL
		WHERE id = $1`, claim); err != nil {
		return result{}, err
	}
	var op string
	switch err := tx.QueryRowContext(ctx, `SELECT id FROM operation WHERE ingestion = $1 AND state = 'running' FOR UPDATE`,
		claim).Scan(&op); {
	case errors.Is(err, sql.ErrNoRows): // its operation has ended already: the claim alone is written
	case err != nil:
		return result{}, err
	default:
		doc := jsonOrNull(problemDoc(op, refuse(http.StatusConflict, "ingestion-abandoned", "an operator abandoned the ingestion")))
		var n int
		if err := tx.QueryRowContext(ctx, `UPDATE operation SET state = 'failed', error = $2::jsonb, owner = NULL, owner_epoch = NULL,
			lease_until = NULL, last_event = last_event + 1 WHERE id = $1 RETURNING last_event`, op, doc).Scan(&n); err != nil {
			return result{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO operation_event (operation, number, epoch, kind, entry, at)
			VALUES ($1, $2, $3, 'ingest', '{"type": "failed", "code": "ingestion-abandoned"}', now())`, op, n, q.epoch); err != nil {
			return result{}, err
		}
	}
	b, err := readIngestion(ctx, tx, claim)
	if err != nil {
		return result{}, err
	}
	return result{status: http.StatusOK, body: b, subjects: b.subjects()}, nil
}

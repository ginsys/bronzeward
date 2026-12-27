package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/role"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos"
	"github.com/ginsys/bronzeward/internal/talos/signer"
)

// observeFor is what an observation is taken for (execution-recovery.md §4.1): its purpose, and
// the plan and operation it is taken for, if any. cert, when set, is the certificate a dispatch
// signed once for this observation and the attempt made on it (§3.1 item 2); it is not signed again.
type observeFor struct {
	purpose, plan, operation string
	cert                     *signer.Cert
	paced                    bool  // a loop's read, tested under the machine's lock for being due
	generation               int64 // publication owner generation; zero for other purposes
}

// errReadNotDue is a loop's read refused under the machine's lock, so that nothing is recorded and
// nothing is read: a recovery read of the machine was recorded within the settle floor, or a drift
// observation's machine is claimed.
var errReadNotDue = errors.New("the read of the machine is not due")

// nodeUseLife is how many node timeouts a certificate signed for one use of a node covers: the dial
// and its three requests, each bounded by one (persistence-api.md §3.3). An observation and an
// ingestion's node read both use it.
const nodeUseLife = 4

// observedAccess is the access identity an observation records (persistence-api.md §3.3): the CA key
// version's path, version and created_time and the serial and NotAfter of the certificate signed
// from it for the observation's use.
type observedAccess struct {
	Path        string
	Version     int
	CreatedTime time.Time
	Serial      string
	NotAfter    time.Time
}

// accessOf is the access identity of certificate c.
func accessOf(c signer.Cert) *observedAccess {
	ca := c.CA()
	return &observedAccess{Path: ca.Path, Version: ca.Version, CreatedTime: ca.CreatedTime, Serial: c.Serial(), NotAfter: c.NotAfter()}
}

// observed is what observe recorded: the observation's id, its basis (the start entry's revision)
// and revision, the endpoint dialled, and each value read; Unread names each value not read and
// why. Access is nil when the access read failed.
type observed struct {
	ID                 string
	Basis, Revision    int64
	Endpoint           string
	Access             *observedAccess
	Identity           *talos.Identity
	AssignmentEvidence string
	RunningVersion     string
	Digest             *[32]byte
	ResourceVersion    string
	Unread             map[string]unreadValue
}

// unreadValue is why a value was not read: a talos-access-unavailable code and its cause for a
// failed access read, connection or request, or a cause alone.
type unreadValue struct {
	Code  string `json:"code,omitempty"`
	Cause string `json:"cause"`
}

// The forms the observation table holds a node's report in; a report outside them is that read's
// failure, so a node cannot make the record fail.
var (
	talosNodeIDForm = regexp.MustCompile(`^[!-~]{1,128}$`)
	// The cluster ID is the standard spelling: talos.Identity converts what a node prints.
	talosClusterIDForm = regexp.MustCompile(`^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$`)
	runningVersionForm = regexp.MustCompile(`^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[0-9A-Za-z.-]{1,64})?$`)
	resourceVersionFm  = regexp.MustCompile(`^[!-~]{1,64}$`)
)

var errNotController = errors.New("observation: this process is no controller of the current epoch")

// observe takes one observation of machine for f (execution-recovery.md §4.1, persistence-api.md
// §3.3) as this process, the controller: an "observation started" entry recorded first, naming
// the endpoint it dials (the plan's route for a plan, the machine's current endpoint otherwise),
// whose revision is the basis; then the executor's read of the cluster's Talos access, the node
// read through the read-only client (identity, running version, configuration digest and
// resource version, each bounded by the node timeout); then the observation entry recording what
// was read and, for each value not read, why. A failed access read or connection is still an
// observation, reading no node value. The talosconfig and the configuration live only in memory
// for this call; neither is stored, logged or returned. An error before the start entry commits
// records nothing; one after it leaves the start without an observation.
func (a *API) observe(ctx context.Context, machine string, f observeFor) (observed, error) {
	if a.d.owner.ID == "" || a.d.exe == nil {
		return observed{}, errNotController
	}
	o := observed{ID: id.New(id.Observation), Unread: map[string]unreadValue{"health": {Cause: "none-bound"}}}
	var cluster string
	var head sql.NullString
	if err := a.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		cluster, head, err = a.startObservation(ctx, tx, machine, f, &o)
		return err
	}); err != nil {
		return observed{}, err
	}

	// A dispatch's observation uses the certificate it signed once for the observation and its attempt
	// (f.cert); every other observation signs a certificate for its own reads.
	var cert signer.Cert
	var err error
	if f.cert != nil {
		cert = *f.cert
	} else {
		var cause string
		if cert, cause, err = a.certFor(ctx, cluster, role.Admin, nodeUseLife*a.o.nodeTimeout); err != nil {
			if ctx.Err() != nil {
				return observed{}, ctx.Err()
			}
			if cause == "" { // a database failure, not a credential one: nothing is recorded as it
				return observed{}, err
			}
			a.quoteObservation(o.ID, cause, err)
			o.unreadAll(cause, "identity", "runningVersion", "configuration", "assignmentEvidence")
			return o, a.recordObservation(ctx, machine, f, &o)
		}
	}
	o.Access = accessOf(cert)
	if head.Valid {
		o.AssignmentEvidence = head.String
	} else {
		o.Unread["assignmentEvidence"] = unreadValue{Cause: "unassigned"}
	}
	// A certificate that cannot be made into a talosconfig fails like a dial: the assignment
	// evidence above is recorded, and every value that needs the node is named unread.
	var r talos.Reader
	tc, err := cert.Config(o.Endpoint)
	if err == nil {
		r, err = a.o.dial(ctx, tc, o.Endpoint)
	}
	clear(tc)
	if err != nil {
		a.quoteObservation(o.ID, "talosconfig", err)
		o.unreadAll("talosconfig", "identity", "runningVersion", "configuration")
		return o, a.recordObservation(ctx, machine, f, &o)
	}
	r = talos.Bound(r, cert.NotAfter())
	defer r.Close()

	reads := []struct {
		name, cause string
		read        func(context.Context) error
	}{
		{"identity", "identity-read", func(ctx context.Context) error {
			got, err := r.Identity(ctx)
			if err == nil {
				if !validIdentity(got) {
					return errors.New("the node reported an identity outside the recorded forms")
				}
				o.Identity = &got
			}
			return err
		}},
		{"runningVersion", "version-read", func(ctx context.Context) error {
			got, err := r.Version(ctx)
			if err == nil {
				if !runningVersionForm.MatchString(got) {
					return errors.New("the node reported a version outside the recorded form")
				}
				o.RunningVersion = got
			}
			return err
		}},
		{"configuration", "machine-config", func(ctx context.Context) error {
			got, err := r.MachineConfig(ctx)
			if err == nil {
				if !resourceVersionFm.MatchString(got.ResourceVersion()) {
					return errors.New("the node reported a resource version outside the recorded form")
				}
				d := got.Digest()
				o.Digest, o.ResourceVersion = &d, got.ResourceVersion()
			}
			return err
		}},
	}
	for i, rd := range reads {
		_, err := nodeRead(ctx, a.o.nodeTimeout, func(ctx context.Context) (struct{}, error) { return struct{}{}, rd.read(ctx) })
		switch {
		case err == nil:
			continue
		case ctx.Err() != nil:
			return observed{}, ctx.Err()
		case unanswered(err): // the node did not accept the connection or did not answer: read no more
			a.quoteObservation(o.ID, "node-unreachable", err)
			for _, rest := range reads[i:] {
				o.unreadAll("node-unreachable", rest.name)
			}
			return o, a.recordObservation(ctx, machine, f, &o)
		}
		cause := rd.cause
		if rd.name == "configuration" {
			cause = configReadCause(err) // unanswered is handled above; this tells an undecodable answer apart
		}
		a.quoteObservation(o.ID, cause, err)
		o.unreadAll(cause, rd.name)
	}
	return o, a.recordObservation(ctx, machine, f, &o)
}

// accessCause names why a provider read failed, as an observation and a use-time check record it.
func accessCause(err error) string {
	switch {
	case errors.Is(err, provider.ErrAbsent):
		return "absent"
	case errors.Is(err, provider.ErrDenied):
		return "denied"
	case errors.Is(err, provider.ErrProtocol):
		return "malformed"
	}
	return "provider-unavailable" // sealed, silent, or a status the client does not classify
}

// startObservation is the start entry's transaction (T7): the installation's epoch, which must be
// this process's, read FOR SHARE; the machine row FOR NO KEY UPDATE; for the drift loop's start, the
// machine's state FOR UPDATE; the assignment head FOR SHARE, the assignment evidence; the entry at
// the machine's next revision, at a time read after the locks (persistence-api.md §5 rules 4-5). It
// sets o's basis and endpoint, and answers the machine's cluster and assignment head.
func (a *API) startObservation(ctx context.Context, tx *sql.Tx, machine string, f observeFor, o *observed) (string, sql.NullString,
	error) {
	var head sql.NullString
	var current, cluster string
	if err := tx.QueryRowContext(ctx, `SELECT epoch FROM installation_state FOR SHARE`).Scan(&current); err != nil {
		return "", head, err
	}
	if current != a.d.owner.Epoch {
		return "", head, errNotController
	}
	if err := tx.QueryRowContext(ctx, `SELECT cluster, talos_endpoint FROM machine WHERE id = $1 FOR NO KEY UPDATE`, machine).Scan(&cluster,
		&o.Endpoint); err != nil {
		return "", head, fmt.Errorf("observation of machine %s: %w", machine, err)
	}
	// The drift loop's claim (execution-recovery.md §10.36). The state's row is locked here, before
	// the assignment head (persistence-api.md §5 rule 5): publication locks it without this machine's
	// lock, then the heads. It is tested and written below.
	claims := f.paced && f.purpose == "drift"
	var due sql.NullTime
	if claims {
		if err := tx.QueryRowContext(ctx, `SELECT drift_due FROM machine_state WHERE machine = $1 FOR UPDATE`,
			machine).Scan(&due); err != nil {
			return "", head, err
		}
	}
	// The loops found it due outside this lock: another controller may have read it since.
	if f.paced && (f.purpose == "recovery" || f.purpose == "restoration") {
		var recent bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM observation_start s
				JOIN machine_event e ON e.machine = s.machine AND e.revision = s.revision
				LEFT JOIN observation o ON o.machine = s.machine AND o.basis = s.revision
			WHERE s.machine = $1 AND s.purpose = $3
				AND coalesce(o.at, e.at) > clock_timestamp() - make_interval(secs => $2))`,
			machine, a.d.exec.SettleFloor.Seconds(), f.purpose).Scan(&recent); err != nil {
			return "", head, err
		}
		if recent {
			return "", head, errReadNotDue
		}
	}
	if f.plan != "" && !a.o.dispatchRoute { // a plan is immutable: its route needs no lock
		if err := tx.QueryRowContext(ctx, `SELECT route FROM plan WHERE id = $1 AND machine = $2`, f.plan, machine).Scan(&o.Endpoint); err != nil {
			return "", head, fmt.Errorf("observation of machine %s for plan %s: %w", machine, f.plan, err)
		}
	}
	err := tx.QueryRowContext(ctx, `SELECT head_revision_id FROM assignment WHERE machine = $1 FOR SHARE`, machine).Scan(&head)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", head, err
	}
	if err := a.lockPublication(ctx, tx, machine, f); err != nil {
		return "", head, err
	}
	at, err := nextEntry(ctx, tx, machine, &o.Basis)
	if err != nil {
		return "", head, err
	}
	if claims { // at the entry's time, every lock of the start held: an interval lies between two starts
		if due.Valid && due.Time.After(at) {
			return "", head, errReadNotDue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE machine_state SET drift_due = $2::timestamptz + $3::bigint * interval '1 microsecond'
			WHERE machine = $1`, machine, at, a.d.exec.DriftInterval.Microseconds()); err != nil {
			return "", head, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO machine_event (machine, revision, epoch, kind, entry, at)
		VALUES ($1, $2, $3, 'observation-started', jsonb_build_object('purpose', $4::text, 'plan', $5::text, 'operation', $6::text,
			'endpoint', $7::text, 'controller', $8::text) ||
 CASE WHEN $10::bigint > 0 THEN jsonb_build_object('publicationGeneration', $10::bigint) ELSE '{}'::jsonb END, $9)`,
		machine, o.Basis, current, f.purpose, nullable(f.plan), nullable(f.operation), o.Endpoint, a.d.owner.ID, at, f.generation); err != nil {
		return "", head, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO observation_start (machine, revision, purpose, plan, operation, endpoint, controller, publication_generation)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, 0))`, machine, o.Basis, f.purpose, nullable(f.plan), nullable(f.operation), o.Endpoint,
		a.d.owner.ID, f.generation); err != nil {
		return "", head, err
	}
	return cluster, head, nil
}

// recordObservation is the observation entry's transaction (T7), under the same epoch check and
// machine lock as its start. A drift or restoration observation's transaction also applies the drift
// rules to it (execution-recovery.md §6.1, §6.5, §7.3 step 6).
func (a *API) recordObservation(ctx context.Context, machine string, f observeFor, o *observed) error {
	unread, err := json.Marshal(o.Unread)
	if err != nil {
		return err
	}
	var path, version, created, serial, notAfter, smbios, nodeID, clusterID any
	var digest []byte
	if o.Access != nil {
		path, version, created = o.Access.Path, int64(o.Access.Version), createdText(o.Access.CreatedTime)
		if o.Access.Serial != "" {
			serial, notAfter = o.Access.Serial, o.Access.NotAfter
		}
	}
	if o.Identity != nil {
		smbios, nodeID, clusterID = nullable(o.Identity.SMBIOSUUID), o.Identity.NodeID, o.Identity.ClusterID
	}
	assignment, running, resource := nullable(o.AssignmentEvidence), nullable(o.RunningVersion), nullable(o.ResourceVersion)
	if o.Digest != nil {
		digest = o.Digest[:]
	}
	return a.inTx(ctx, func(tx *sql.Tx) error {
		var current string
		if err := tx.QueryRowContext(ctx, `SELECT epoch FROM installation_state FOR SHARE`).Scan(&current); err != nil {
			return err
		}
		if current != a.d.owner.Epoch {
			return errNotController
		}
		if _, err := tx.ExecContext(ctx, `SELECT 1 FROM machine WHERE id = $1 FOR NO KEY UPDATE`, machine); err != nil {
			return err
		}
		if err := a.lockPublication(ctx, tx, machine, f); err != nil {
			return err
		}
		at, err := nextEntry(ctx, tx, machine, &o.Revision)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO machine_event (machine, revision, epoch, kind, entry, at)
			VALUES ($1, $2, $3, 'observation', jsonb_build_object('observation', $4::text, 'purpose', $5::text, 'basis', $6::bigint), $7)`,
			machine, o.Revision, current, o.ID, f.purpose, o.Basis, at); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO observation (id, machine, basis, revision, access_path, access_version, access_created,
				access_serial, access_not_after, smbios_uuid, talos_node_id, talos_cluster_id, assignment_evidence, running_version,
				configuration_digest, resource_version, health, unread, at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::uuid, $11, $12, $13, $14, $15, $16, NULL, $17, $18)`,
			o.ID, machine, o.Basis, o.Revision, path, version, created, serial, notAfter, smbios, nodeID, clusterID, assignment, running, digest,
			resource, unread, at)
		if err != nil || (f.purpose != "drift" && f.purpose != "restoration") {
			return err
		}
		_, err = applyDrift(ctx, tx, machine, current, o.ID, false)
		return err
	})
}

// nextEntry allocates the machine's next timeline revision into rev and answers the entry's time,
// read after every lock the caller took (persistence-api.md §5 rule 4).
func nextEntry(ctx context.Context, tx *sql.Tx, machine string, rev *int64) (time.Time, error) {
	if err := tx.QueryRowContext(ctx, `UPDATE machine SET revision_counter = revision_counter + 1 WHERE id = $1
		RETURNING revision_counter`, machine).Scan(rev); err != nil {
		return time.Time{}, err
	}
	var at time.Time
	err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&at)
	return at, err
}

// unreadAll names each value unread for a talos-access-unavailable cause.
func (o *observed) unreadAll(cause string, names ...string) {
	for _, n := range names {
		o.Unread[n] = unreadValue{Code: "talos-access-unavailable", Cause: cause}
	}
}

// validIdentity is a report the observation table holds: a UUID or none, and the node and cluster
// IDs in their forms.
func validIdentity(got talos.Identity) bool {
	if got.SMBIOSUUID != "" && !uuidShape.MatchString(strings.ToLower(got.SMBIOSUUID)) {
		return false
	}
	return talosNodeIDForm.MatchString(got.NodeID) && talosClusterIDForm.MatchString(got.ClusterID)
}

// quoteObservation logs err's text under the pass-through control only, as quote does.
func (a *API) quoteObservation(obs, cause string, err error) {
	if a.o.quoteErrors && err != nil {
		a.o.logf("observation %s: %s: %v", obs, cause, err)
	}
}

package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/talos/signer"
	"github.com/ginsys/bronzeward/internal/textdiff"
)

func planCreation() effectRoute {
	return effectRoute{action: "plan.create", input: func() input { return &planInput{} }, effect: createPlan}
}

// planInput is T4's request (persistence-api.md §9.2): the release and machine, the operation,
// an apply-config plan's mode, and the durations and attempt limit, each in whole seconds and
// each the deployment's default when left out (choice §17.37). An adopt plan takes no mode,
// deadlines or attempt limit (execution-recovery.md §6.3).
type planInput struct {
	ReleaseID                   string  `json:"releaseId"`
	Machine                     string  `json:"machine"`
	Operation                   string  `json:"operation"`
	Mode                        *string `json:"mode"`
	ExpiresInSeconds            *int64  `json:"expiresInSeconds"`
	MaxObservationAgeSeconds    *int64  `json:"maxObservationAgeSeconds"`
	CheckValiditySeconds        *int64  `json:"checkValiditySeconds"`
	TransportDeadlineSeconds    *int64  `json:"transportDeadlineSeconds"`
	VerificationDeadlineSeconds *int64  `json:"verificationDeadlineSeconds"`
	MaxAttempts                 *int64  `json:"maxAttempts"`
	// SkipStandingRules true creates the plan proposed whatever rule fits it (§10.3.3): a client
	// that makes plans to show them before it asks the person sends it.
	SkipStandingRules *bool `json:"skipStandingRules"`
}

// check validates what the request alone fixes. The defaults and the deployment's maximum are
// applied by resolve, after the key is looked up (§7.2), so a committed request replays whatever
// the deployment says now.
func (in *planInput) check(*API) error {
	if err := id.MustHave(in.ReleaseID, id.Release); err != nil {
		return errors.New("releaseId must be a release id")
	}
	if err := id.MustHave(in.Machine, id.Machine); err != nil {
		return errors.New("machine must be a machine id")
	}
	switch in.Operation {
	case "apply-config":
		if in.Mode == nil || *in.Mode != "no-reboot" {
			return errors.New(`an apply-config plan takes mode "no-reboot"`)
		}
	case "adopt":
		if in.Mode != nil || in.TransportDeadlineSeconds != nil || in.VerificationDeadlineSeconds != nil || in.MaxAttempts != nil {
			return errors.New("an adopt plan takes no mode, deadlines or attempt limit")
		}
	default:
		return errors.New(`operation must be "apply-config" or "adopt"`)
	}
	for _, d := range []struct {
		name string
		v    *int64
	}{
		{"expiresInSeconds", in.ExpiresInSeconds},
		{"maxObservationAgeSeconds", in.MaxObservationAgeSeconds},
		{"checkValiditySeconds", in.CheckValiditySeconds},
		{"transportDeadlineSeconds", in.TransportDeadlineSeconds},
		{"verificationDeadlineSeconds", in.VerificationDeadlineSeconds},
	} {
		if d.v != nil && (*d.v < 1 || *d.v > int64(config.MaxPlanDuration/time.Second)) {
			return fmt.Errorf("%s must be from 1 to %d", d.name, int64(config.MaxPlanDuration/time.Second))
		}
	}
	if in.MaxAttempts != nil && (*in.MaxAttempts < 1 || *in.MaxAttempts > config.MaxPlanAttempts) {
		return fmt.Errorf("maxAttempts must be from 1 to %d", config.MaxPlanAttempts)
	}
	if t, v := in.TransportDeadlineSeconds, in.VerificationDeadlineSeconds; t != nil && v != nil && *t > *v {
		return errors.New("transportDeadlineSeconds must be at most verificationDeadlineSeconds")
	}
	return nil
}

// resolve fills what the request leaves out from the deployment's defaults and holds the transport
// deadline to the deployment's maximum and the verification deadline (choice §17.37). An apply-config
// plan is also held to the one certificate its dispatch signs, which covers nodeUse (the observation's
// node reads), the check's validity and the transport deadline and may not exceed maxCert: a plan
// above it could be approved and then refused at every dispatch. An adopt plan has no check or
// transport deadline, and its observation signs its own certificate for nodeUse alone. It runs in
// T4, so only a request with no record meets it.
func (in *planInput) resolve(exec config.Execution, maxCert, nodeUse time.Duration) error {
	def := exec.PlanDefaults
	fill := func(v **int64, d time.Duration) {
		if *v == nil {
			s := int64(d / time.Second)
			*v = &s
		}
	}
	fill(&in.ExpiresInSeconds, def.Expiry)
	fill(&in.MaxObservationAgeSeconds, def.MaxObservationAge)
	fill(&in.CheckValiditySeconds, def.CheckValidity)
	if in.Operation != "apply-config" {
		return nil
	}
	fill(&in.TransportDeadlineSeconds, def.TransportDeadline)
	fill(&in.VerificationDeadlineSeconds, def.VerificationDeadline)
	if in.MaxAttempts == nil {
		n := int64(def.MaxAttempts)
		in.MaxAttempts = &n
	}
	if limit := int64(exec.MaxTransportDeadline / time.Second); *in.TransportDeadlineSeconds > limit {
		return fmt.Errorf("transportDeadlineSeconds must be at most the deployment's maximum, %d", limit)
	}
	if *in.TransportDeadlineSeconds > *in.VerificationDeadlineSeconds {
		return errors.New("transportDeadlineSeconds must be at most verificationDeadlineSeconds")
	}
	if use := nodeUse + time.Duration(*in.CheckValiditySeconds+*in.TransportDeadlineSeconds)*time.Second; use > maxCert-signer.RoundingSlack {
		return fmt.Errorf("checkValiditySeconds and transportDeadlineSeconds must leave room for the node reads: "+
			"%s of node use, the check validity and the transport deadline are at most the deployment's certificate lifetime, %s", nodeUse, maxCert)
	}
	return nil
}

// planCreator is who created a plan and in which role.
type planCreator struct {
	Principal string `json:"principal"`
	Role      string `json:"role"`
}

// planDiff is an apply-config plan's diff of whole redacted configurations, from Applied's release
// to the plan's (execution-recovery.md §2). It is withheld when either side has no redacted form
// (compilation §8.3).
type planDiff struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Withheld bool   `json:"withheld"`
	Unified  string `json:"unified"`
	// FromFormOnly is true when the diff was shown although the machine's Applied digest is its import
	// base's and not the from-release's artifact's, because the two differ in form only.
	FromFormOnly bool `json:"fromFormOnly"`
	// Hidden is true when a hide withholds it from this caller; never stored (persistence and API §3.2.1).
	Hidden bool `json:"hidden,omitempty"`
	// WithheldReason says why the diff is withheld, one of the withheld* values below; left out for a diff that is
	// shown and for a plan stored before API revision 38. A hide's reason is set when the plan is read (never stored).
	WithheldReason string `json:"withheldReason,omitempty"`
}

// Why a plan's diff is withheld (persistence and API §9.3). Where several hold, the first applies: waiting
// helps only the third, and a side with no redacted form stays unreadable once the machine has converged.
const (
	withheldHidden             = "hidden"              // a hide withholds it from this caller
	withheldNoRedactedForm     = "no-redacted-form"    // the from or the to release has no redacted form
	withheldPendingConvergence = "pending-convergence" // the machine holds a configuration other than its Applied release's artifact
	withheldUnpairable         = "unpairable"          // a side does not parse as YAML free of aliases
)

// planBaseline is an adopt plan's evidence (execution-recovery.md §6.3): the import base revision
// the adopted release was compiled from, and whether its artifact differs from that baseline, so
// that the machine stays pending convergence after the adoption. It names no digest (§9.1).
type planBaseline struct {
	ImportBaseRevision string `json:"importBaseRevision"`
	PendingConvergence bool   `json:"pendingConvergence"`
	// FormOnly is true when the release's compiled configuration differs from the baseline in
	// comments and encoding only: the same documents, keys and values.
	FormOnly bool `json:"formOnly"`
}

// planValidation is the release's validation the plan relies on: it passed at publication.
type planValidation struct {
	Result            string `json:"result"`
	At                string `json:"at"`
	Contract          string `json:"contract"`
	KubernetesVersion string `json:"kubernetesVersion"`
	MachineryVersion  string `json:"machineryVersion"`
	PlatformMode      string `json:"platformMode"`
}

// planDryRun says whether a dry run backs the plan. The PoC has none.
type planDryRun struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}

// planEvidence is what the plan was created on, stored with it and answered as stored.
type planEvidence struct {
	Diff       *planDiff      `json:"diff,omitempty"`
	Baseline   *planBaseline  `json:"baseline,omitempty"`
	Validation planValidation `json:"validation"`
	DryRun     planDryRun     `json:"dryRun"`
}

// planApplyStarted is who started the apply of a plan's approval, and when, and the window the start
// gave the controller; Window is null for a start that means now.
type planApplyStarted struct {
	StartedBy approvalBy       `json:"startedBy"`
	At        time.Time        `json:"at"`
	Window    *planApplyWindow `json:"window"`
}

// planApplyWindow is a start's window and where the plan stands against it when it is read: before
// (not yet open), open, or closed (the plan was not sent, and is not).
type planApplyWindow struct {
	From  time.Time `json:"from"`
	Until time.Time `json:"until"`
	State string    `json:"state"`
}

// planBody is §9.3's plan resource. Its state is the plan's current state; approval stays null
// until approvals exist. ApplyStart is the start under that approval, null without one;
// AwaitsApplyStart is true while a person's approval waits for it. The expected digest it binds is
// never answered (§9.1).
type planBody struct {
	ID                 string            `json:"id"`
	Revision           int64             `json:"revision"`
	State              string            `json:"state"`
	CommittedOperation *string           `json:"committedOperation"`
	Approval           *string           `json:"approval"`
	ApplyStart         *planApplyStarted `json:"applyStart"`
	AwaitsApplyStart   bool              `json:"awaitsApplyStart"`
	// ApplyWindow is the window a rule's approval sends the plan in, the occurrence open now or the next to
	// open; null for a plan no windowed rule approved, and for one that no longer reads approved. A person's
	// approval gives its window with its start (ApplyStart.Window).
	ApplyWindow                 *planApplyWindow `json:"applyWindow"`
	Cluster                     string           `json:"cluster"`
	Machine                     string           `json:"machine"`
	Release                     string           `json:"release"`
	Operation                   string           `json:"operation"`
	Mode                        *string          `json:"mode"`
	AssignmentRevision          string           `json:"assignmentRevision"`
	DesiredRelease              *string          `json:"desiredRelease"`
	BaselineRevision            *int64           `json:"baselineRevision"`
	DriftRecord                 *int64           `json:"driftRecord"`
	Route                       string           `json:"route"`
	MaxObservationAgeSeconds    int64            `json:"maxObservationAgeSeconds"`
	CheckValiditySeconds        int64            `json:"checkValiditySeconds"`
	TransportDeadlineSeconds    *int64           `json:"transportDeadlineSeconds"`
	VerificationDeadlineSeconds *int64           `json:"verificationDeadlineSeconds"`
	MaxAttempts                 *int64           `json:"maxAttempts"`
	RolloutLimit                int              `json:"rolloutLimit"`
	ApprovalPolicy              string           `json:"approvalPolicy"`
	CreatedBy                   planCreator      `json:"createdBy"`
	Epoch                       string           `json:"epoch"`
	TimelineRevision            int64            `json:"timelineRevision"`
	CreatedAt                   time.Time        `json:"createdAt"`
	ExpiresAt                   time.Time        `json:"expiresAt"`
	Evidence                    planEvidence     `json:"evidence"`
}

// createPlan is T4 (persistence-api.md §5): the machine locked, not pre-restore unaccounted; the
// release published and covering it; for apply-config the machine's Desired with an Applied to
// diff from, for adopt a machine with no Applied; the machine's assignment head still the revision
// the release was compiled from. The plan is one plan entry on the machine's timeline, proposed;
// where a standing approval rule fits it (§10.3.3, matching.go) and the request does not skip
// them, the same transaction approves it under the newest such rule.
func createPlan(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*planInput)
	if err := in.resolve(a.d.exec, a.d.maxCert, nodeUseLife*a.o.nodeTimeout); err != nil {
		return result{}, refuse(http.StatusBadRequest, "invalid-request", err.Error())
	}
	b := planBody{ID: id.New(id.Plan), Revision: 1, State: "proposed", Machine: in.Machine, Release: in.ReleaseID,
		Operation: in.Operation, Mode: in.Mode, MaxObservationAgeSeconds: *in.MaxObservationAgeSeconds,
		CheckValiditySeconds: *in.CheckValiditySeconds, TransportDeadlineSeconds: in.TransportDeadlineSeconds,
		VerificationDeadlineSeconds: in.VerificationDeadlineSeconds, MaxAttempts: in.MaxAttempts, RolloutLimit: 1,
		ApprovalPolicy: "one-approver", CreatedBy: planCreator{Principal: q.principal.ID, Role: string(q.role)}, Epoch: q.epoch}
	var scope string
	err := tx.QueryRowContext(ctx, `SELECT cluster, scope_state, talos_endpoint FROM machine WHERE id = $1 FOR NO KEY UPDATE`,
		in.Machine).Scan(&b.Cluster, &scope, &b.Route)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, refuse(http.StatusNotFound, "not-found", "no such machine").with("machine", in.Machine)
	case err != nil:
		return result{}, err
	case scope == "pre-restore-unaccounted":
		return result{}, refuse(http.StatusConflict, "recovery-mode-active",
			"the machine's scope is still pre-restore unaccounted").with("machine", in.Machine).with("scope", scope)
	}

	// The release and, when it covers the machine, the machine's artifact in it.
	var (
		covered                  bool
		ibr, asr, mode, redacted sql.NullString
		thinnedFrom              sql.NullString // the parent of the release's import base, when it is a thinned revision (§3.2.2)
		artifact, baseline       []byte
		formOnly                 sql.NullBool
	)
	err = tx.QueryRowContext(ctx, `SELECT r.contract, r.kubernetes_version, r.machinery_version, m.machine IS NOT NULL,
			m.import_base_revision, m.assignment_revision, m.mode, m.redacted, m.configuration_digest, i.configuration_digest,
			m.form_only, i.parent
		FROM release r
		LEFT JOIN release_machine m ON m.release = r.id AND m.machine = $2
		LEFT JOIN import_base_revision i ON i.id = m.import_base_revision
		WHERE r.id = $1 AND r.cluster = $3`, in.ReleaseID, in.Machine, b.Cluster).Scan(
		&b.Evidence.Validation.Contract, &b.Evidence.Validation.KubernetesVersion, &b.Evidence.Validation.MachineryVersion,
		&covered, &ibr, &asr, &mode, &redacted, &artifact, &baseline, &formOnly, &thinnedFrom)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, refuse(http.StatusNotFound, "not-found", "no such release in the machine's cluster").with("release", in.ReleaseID)
	case err != nil:
		return result{}, err
	case !covered:
		return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed",
			"the release does not cover the machine").with("release", in.ReleaseID).with("machine", in.Machine)
	}
	b.Evidence.Validation.Result, b.Evidence.Validation.At, b.Evidence.Validation.PlatformMode = "passed", "publication", mode.String
	b.Evidence.DryRun.Reason = "no dry run is available for this operation"

	var desired, appliedRelease sql.NullString
	var appliedDigest []byte
	var baselineRev sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT desired, applied_release, applied_digest, baseline_revision
		FROM machine_state WHERE machine = $1 FOR SHARE`, in.Machine).Scan(&desired, &appliedRelease, &appliedDigest, &baselineRev); err != nil {
		return result{}, err
	}
	if desired.Valid {
		b.DesiredRelease = &desired.String
	}
	// A save holds every machine's state while it marks the cluster, so the mark read after the
	// lock above is the one that counts.
	var saved bool
	if err := tx.QueryRowContext(ctx, `SELECT saved FROM cluster WHERE id = $1`, b.Cluster).Scan(&saved); err != nil {
		return result{}, err
	}
	if saved && desired.String != in.ReleaseID {
		return result{}, refuse(http.StatusConflict, "conflict", "a plan of a saved cluster is for the machine's Desired release").
			with("rule", "not-desired").with("desired", b.DesiredRelease)
	}
	switch in.Operation {
	case "apply-config":
		if desired.String != in.ReleaseID {
			return result{}, refuse(http.StatusConflict, "conflict",
				"an apply-config plan is for the machine's Desired release").with("desired", b.DesiredRelease)
		}
		if !appliedRelease.Valid {
			return result{}, refuse(http.StatusConflict, "conflict",
				"the machine has no Applied configuration to plan an apply-config from; adopt it first").with("machine", in.Machine)
		}
		// A plan made on a drifted machine is a revert (execution-recovery.md §2, §6.4): it binds the
		// open drift record and expects, before dispatch, the drifted digest the record names.
		var drifted []byte
		var opened int64
		err := tx.QueryRowContext(ctx, `SELECT opened, observed_digest FROM drift_record WHERE machine = $1 AND closed IS NULL`,
			in.Machine).Scan(&opened, &drifted)
		switch {
		case err == nil:
			b.DriftRecord = &opened
		case !errors.Is(err, sql.ErrNoRows):
			return result{}, err
		}
		b.BaselineRevision = &baselineRev.Int64
		d, err := planDiffFrom(ctx, tx, in.Machine, appliedRelease.String, in.ReleaseID, appliedDigest, redacted, b.DriftRecord != nil)
		if err != nil {
			return result{}, err
		}
		b.Evidence.Diff = d
		if b.DriftRecord != nil {
			appliedDigest = drifted
		}
	case "adopt":
		// An adoption records that the node holds an imported document, and no node was read for a
		// thinned revision (§3.2.2).
		if thinnedFrom.Valid {
			return result{}, refuse(http.StatusConflict, "conflict",
				"the release's import base for the machine was thinned, not imported from a node: apply it, never adopt it").
				with("rule", "thinned-import-base").with("release", in.ReleaseID).with("machine", in.Machine)
		}
		// A machine with an Applied is adopted only while drifted: the plan binds its open drift record
		// and its baseline revision (execution-recovery.md §6.3 step 3); the first adoption of a
		// machine binds neither.
		if appliedRelease.Valid {
			var opened int64
			err := tx.QueryRowContext(ctx, `SELECT opened FROM drift_record WHERE machine = $1 AND closed IS NULL`,
				in.Machine).Scan(&opened)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				return result{}, refuse(http.StatusConflict, "conflict",
					"the machine has an Applied configuration and no open drift record; adopt only a drifted machine or one with none").
					with("machine", in.Machine)
			case err != nil:
				return result{}, err
			}
			b.DriftRecord, b.BaselineRevision = &opened, &baselineRev.Int64
		}
		appliedDigest = nil
		pending := !bytes.Equal(artifact, baseline)
		// Form only is said for a first adoption alone. A machine that has an Applied release is adopting
		// again, and what the verdict compares with is the release's import base, not the configuration that
		// is Applied or the one the drift holds (ginsys/bronzeward#1098).
		b.Evidence.Baseline = &planBaseline{ImportBaseRevision: ibr.String, PendingConvergence: pending,
			FormOnly: pending && formOnly.Bool && !appliedRelease.Valid}
	}

	// The release was compiled from the machine's assignment at one revision; a plan on a moved
	// head would bind a configuration its assignment no longer selects. A release that holds no
	// revision for a machine with no assignment at all was published with the machine's import base
	// (an assignment is what a draft adds to say the machine is managed): the refusal says so.
	var head sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT head_revision_id FROM assignment WHERE machine = $1 FOR SHARE`, in.Machine).Scan(&head)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result{}, err
	}
	if !asr.Valid && !head.Valid {
		return result{}, refuse(http.StatusConflict, "conflict",
			"the machine has no assignment: the release was published with the machine's import base. "+
				"Add an assignment for the machine to a draft (one that selects nothing is enough), publish that draft, then plan the new release.").
			with("release", in.ReleaseID).with("machine", in.Machine)
	}
	if !asr.Valid || !head.Valid || head.String != asr.String {
		return result{}, refuse(http.StatusConflict, "conflict",
			"the machine's assignment has moved since the release was compiled").with("release", in.ReleaseID).with("machine", in.Machine)
	}
	b.AssignmentRevision = asr.String

	evidence, err := json.Marshal(b.Evidence)
	if err != nil {
		return result{}, err
	}
	// The rules that fit, unless the request skips them, then the principal and rule locks.
	var rules, authors []string
	if in.SkipStandingRules == nil || !*in.SkipStandingRules {
		if rules, authors, err = a.ruleCandidates(ctx, tx, &b); err != nil {
			return result{}, err
		}
	}
	if err := lockForCreation(ctx, tx, q.principal.ID, rules, authors); err != nil {
		return result{}, err
	}
	// PA §5 rule 4: the plan's creation time, and so its expiry, follow every lock wait, the
	// act-order lock's included; now() is fixed when the transaction began. The writes reference
	// the machine this transaction holds, rows nothing locks FOR UPDATE, and the principals and
	// rules locked above, before the act-order lock (rule 5): an identity revocation of the
	// creator locks it FOR UPDATE and then waits for act-order, so a reference taken only after
	// that lock would deadlock with it.
	write := func(ctx context.Context, tx *sql.Tx) error {
		var at time.Time
		if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&at); err != nil {
			return err
		}
		if err := insertPlan(ctx, tx, q, in, &b, appliedDigest, evidence, at); err != nil {
			return err
		}
		rule, author, err := a.chooseRule(ctx, tx, rules, at)
		if err != nil || rule == "" {
			return err
		}
		if err := approveByRule(ctx, tx, &b, rule, author, at); err != nil {
			return err
		}
		// The answer carries the window the rule gives the plan, as a read of the plan would.
		denied, err := a.deniedHumans()
		if err != nil {
			return err
		}
		read, err := scanPlan(tx.QueryRowContext(ctx, selectPlan("$2")+` WHERE p.id = $1`, b.ID, denied))
		if err != nil {
			return err
		}
		b.ApplyWindow = read.ApplyWindow
		return nil
	}
	return result{status: http.StatusCreated, location: prefix + "/plans/" + b.ID, body: &b, subjects: []string{b.ID, in.Machine},
		atActOrder: write, afterCommit: func() {
			if b.State == "approved" {
				a.wakeLoops()
			}
		}}, nil
}

// insertPlan writes b, created at at, as one plan entry on its machine's timeline, proposed.
func insertPlan(ctx context.Context, tx *sql.Tx, q *request, in *planInput, b *planBody, appliedDigest, evidence []byte,
	at time.Time) error {
	if err := tx.QueryRowContext(ctx, `UPDATE machine SET revision_counter = revision_counter + 1 WHERE id = $1
		RETURNING revision_counter`, in.Machine).Scan(&b.TimelineRevision); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO machine_event (machine, revision, epoch, kind, entry, at)
		VALUES ($1, $2, $3, 'plan', jsonb_build_object('plan', $4::text, 'operation', $5::text, 'release', $6::text,
			'principal', $7::text, 'role', $8::text), $9)`,
		in.Machine, b.TimelineRevision, q.epoch, b.ID, in.Operation, in.ReleaseID, b.CreatedBy.Principal, b.CreatedBy.Role, at); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO plan (id, cluster, machine, kind, mode, release, assignment_revision,
			desired_release, baseline_revision, expected_digest, route, max_observation_age, check_validity, transport_deadline,
			verification_deadline, max_attempts, expires_at, idempotency_key, approval_policy, created_by, created_by_kind,
			created_role, epoch, created_at, evidence, revision, drift_record)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, make_interval(secs => $12), make_interval(secs => $13),
			make_interval(secs => $14), make_interval(secs => $15), $16, $24::timestamptz + make_interval(secs => $17), $18,
			'one-approver', $19, $20, 'publisher', $21, $24, $22, $23, $25)
		RETURNING created_at, expires_at`,
		b.ID, b.Cluster, in.Machine, in.Operation, in.Mode, in.ReleaseID, b.AssignmentRevision, b.DesiredRelease,
		b.BaselineRevision, appliedDigest, b.Route, b.MaxObservationAgeSeconds, b.CheckValiditySeconds,
		b.TransportDeadlineSeconds, b.VerificationDeadlineSeconds, b.MaxAttempts, *in.ExpiresInSeconds, q.key,
		b.CreatedBy.Principal, string(q.principal.Kind), q.epoch, evidence, b.TimelineRevision, at, b.DriftRecord).Scan(&b.CreatedAt,
		&b.ExpiresAt); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO plan_state (plan, state, updated_at) VALUES ($1, 'proposed', $2)`, b.ID, at); err != nil {
		return err
	}
	b.CreatedAt, b.ExpiresAt = b.CreatedAt.UTC(), b.ExpiresAt.UTC()
	return nil
}

// selectPlan reads a plan with its state, as reading.go derives it, before any transaction has
// written an expiry or an end (§8.1). The clock is read when the plan is, not at the transaction's
// start, which can precede a wait on the installation state. The list's state filter matches the
// state the read serves. denied is the SQL term of deniedSubjects' humans.
func selectPlan(denied string) string {
	return `SELECT p.id, s.revision, ` + planStateAt("c.t", denied) + `,
		s.operation, s.approval, st.started_by, st.role, st.at, ` + applyWindowFromSQL("c.t") + `, ` + applyWindowUntilSQL("c.t") + `,
			` + applyWindowStateSQL("c.t") + `, a.rule IS NOT NULL,
		` + awaitsStartSQL("c.t", denied) + `,
		p.cluster, p.machine, p.release, p.kind, p.mode,
		p.assignment_revision, p.desired_release, p.baseline_revision, p.drift_record, p.route,
		extract(epoch FROM p.max_observation_age)::bigint,
		extract(epoch FROM p.check_validity)::bigint, extract(epoch FROM p.transport_deadline)::bigint,
		extract(epoch FROM p.verification_deadline)::bigint, p.max_attempts, p.rollout_limit, p.approval_policy, p.created_by,
		p.created_role, p.epoch, p.revision, p.created_at, p.expires_at, p.evidence
	` + planFrom + `
		CROSS JOIN (SELECT clock_timestamp() AS t) c`
}

func scanPlan(r interface{ Scan(...any) error }) (*planBody, error) {
	b := &planBody{}
	var evidence []byte
	var startedBy, startedRole sql.NullString
	var startedAt, windowFrom, windowUntil sql.NullTime
	var windowState string
	var ruled bool
	if err := r.Scan(&b.ID, &b.Revision, &b.State, &b.CommittedOperation, &b.Approval, &startedBy, &startedRole, &startedAt,
		&windowFrom, &windowUntil, &windowState, &ruled, &b.AwaitsApplyStart, &b.Cluster, &b.Machine, &b.Release,
		&b.Operation, &b.Mode, &b.AssignmentRevision, &b.DesiredRelease, &b.BaselineRevision, &b.DriftRecord, &b.Route,
		&b.MaxObservationAgeSeconds, &b.CheckValiditySeconds, &b.TransportDeadlineSeconds, &b.VerificationDeadlineSeconds,
		&b.MaxAttempts, &b.RolloutLimit, &b.ApprovalPolicy, &b.CreatedBy.Principal, &b.CreatedBy.Role, &b.Epoch,
		&b.TimelineRevision, &b.CreatedAt, &b.ExpiresAt, &evidence); err != nil {
		return nil, err
	}
	if startedAt.Valid {
		b.ApplyStart = &planApplyStarted{StartedBy: approvalBy{Principal: startedBy.String, Role: startedRole.String},
			At: startedAt.Time.UTC()}
		if windowFrom.Valid {
			b.ApplyStart.Window = &planApplyWindow{From: windowFrom.Time.UTC(), Until: windowUntil.Time.UTC(), State: windowState}
		}
	}
	if ruled && windowFrom.Valid && b.State == "approved" {
		b.ApplyWindow = &planApplyWindow{From: windowFrom.Time.UTC(), Until: windowUntil.Time.UTC(), State: windowState}
	}
	b.CreatedAt, b.ExpiresAt = b.CreatedAt.UTC(), b.ExpiresAt.UTC()
	return b, json.Unmarshal(evidence, &b.Evidence)
}

// planStates are the states a plan reads as (§8.1), the values of the list's state filter.
var planStates = []string{"proposed", "approved", "committed", "revoked", "cancelled", "expired"}

// listPlans takes the filters state and machine (§9.2).
func listPlans(a *API, w http.ResponseWriter, q *request) {
	readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		limit, after, ref := page(q, id.Plan)
		if ref != nil {
			return "", nil, ref
		}
		v := q.r.URL.Query()
		state, machine := v.Get("state"), v.Get("machine")
		if (state != "" && !slices.Contains(planStates, state)) || (machine != "" && id.MustHave(machine, id.Machine) != nil) {
			return "", nil, refuse(http.StatusBadRequest, "invalid-request", "state and machine each name a value of their kind")
		}
		denied, err := a.deniedHumans()
		if err != nil {
			return "", nil, err
		}
		out, err := pageRows(ctx, tx, q, limit, after, selectPlan("$5")+` WHERE p.id > $1
			AND ($3 = '' OR `+planStateAt("c.t", "$5")+` = $3) AND ($4 = '' OR p.machine = $4)
			AND `+readable{}.term("p.cluster", 6)+` ORDER BY p.id LIMIT $2`,
			func(r *sql.Rows) (*planBody, string, error) {
				b, err := scanPlan(r)
				if err != nil {
					return nil, "", err
				}
				return b, b.ID, nil
			}, append([]any{state, machine, denied}, readableBy(q).args()...)...)
		if err != nil {
			return "", nil, err
		}
		return "", out, withholdHiddenDiffs(ctx, tx, q, out.Items)
	})
}

func getPlan(a *API, w http.ResponseWriter, q *request) {
	item(id.Plan, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		denied, err := a.deniedHumans()
		if err != nil {
			return "", nil, err
		}
		b, err := scanPlan(tx.QueryRowContext(ctx, selectPlan("$2")+` WHERE p.id = $1`, v, denied))
		if err != nil {
			return "", nil, err
		}
		return "", b, withholdHiddenDiffs(ctx, tx, q, []*planBody{b})
	})(a, w, q)
}

// planDiffFrom is the unified diff from Applied's redacted configuration to the target's, or a
// withheld diff when either has none, or when the machine holds a configuration other than its
// Applied release's artifact (pending convergence, execution-recovery.md §6.3), which has no
// redacted form. The one exception is a machine whose Applied digest is its release's import base's
// and whose release differs from that import base in form only (ginsys/bronzeward#1098): while
// no drift is open and Applied is still the import base's digest, the adopted configuration holds what the
// from-release's artifact holds in content (the compiler's verdict, which trusts the provider's pinned
// secret versions), so the diff is shown and says so.
func planDiffFrom(ctx context.Context, tx *sql.Tx, machine, from, to string, appliedDigest []byte, target sql.NullString, drifted bool) (*planDiff, error) {
	d := &planDiff{From: from, To: to}
	var applied sql.NullString
	var artifact, baseline []byte
	var form bool
	if err := tx.QueryRowContext(ctx, `SELECT m.redacted, m.configuration_digest, m.form_only, i.configuration_digest
		FROM release_machine m JOIN import_base_revision i ON i.id = m.import_base_revision
		WHERE m.release = $1 AND m.machine = $2`, from, machine).Scan(&applied, &artifact, &form, &baseline); err != nil {
		return nil, err
	}
	d.FromFormOnly = !bytes.Equal(artifact, appliedDigest) && form && !drifted && bytes.Equal(baseline, appliedDigest)
	// A reason is chosen in this order: a missing redacted form outranks a digest mismatch, which
	// outranks a pair that cannot be made.
	if !applied.Valid || !target.Valid {
		d.Withheld, d.FromFormOnly, d.WithheldReason = true, false, withheldNoRedactedForm
		return d, nil
	}
	if !bytes.Equal(artifact, appliedDigest) && !d.FromFormOnly {
		d.Withheld, d.FromFormOnly, d.WithheldReason = true, false, withheldPendingConvergence
		return d, nil
	}
	base, shown, err := pairRedacted(applied.String, target.String)
	if err != nil {
		d.Withheld, d.FromFormOnly, d.WithheldReason = true, false, withheldUnpairable
		return d, nil
	}
	d.Unified = textdiff.Unified(base, shown)
	return d, nil
}

// pairedToken stands for a base leaf shown beside a redacted target leaf (compilation §8.3).
const pairedToken = "<redacted:paired>"

// pairRedacted applies paired redaction to a diff's two sides (compilation §8.3, §12.2). A redacted
// target value may have come from any base value, not only the one at its path: an index shifts, a
// key is renamed, a value moves to another mapping. So once the target holds a redaction token
// anywhere, every base scalar becomes <redacted:paired>, whatever its kind, so that a boolean or a
// short value cannot be read by elimination, unless it is one whole token or the unchanged one leaf
// of its path on both sides; and every base key becomes <redacted:paired> unless it is one whole
// token or the target shows it in the same mapping. A path is its keys' text and its indexes, so
// redaction that gives two keys of one mapping the same token gives their leaves one path; every
// plaintext base leaf there is paired. An embedded document is one scalar here, so a changed one
// is paired whole. A target with no token pairs nothing. Both sides are encoded again by the same
// encoder so that only what differs shows; a side that does not parse, or holds an alias anywhere,
// mapping keys included, withholds the diff.
func pairRedacted(base, target string) (string, string, error) {
	tdocs, err := yamlDocs(target)
	if err != nil {
		return "", "", err
	}
	values := map[string][]string{}
	keys := map[string]map[string]bool{} // the plaintext keys of each target mapping
	secret := false                      // the target holds a redaction token
	walkScalars(tdocs, func(p string, n *yaml.Node) {
		values[p] = append(values[p], n.Value)
		secret = secret || isRedacted(n.Value)
	}, func(p string, k *yaml.Node) {
		if isRedacted(k.Value) {
			secret = true
		} else if keys[p] == nil {
			keys[p] = map[string]bool{k.Value: true}
		} else {
			keys[p][k.Value] = true
		}
	})
	bdocs, err := yamlDocs(base)
	if err != nil {
		return "", "", err
	}
	count := map[string]int{}
	walkScalars(bdocs, func(p string, _ *yaml.Node) { count[p]++ }, nil)
	walkScalars(bdocs, func(p string, n *yaml.Node) {
		// A base leaf that is one whole token shows nothing, nor does the one leaf of a path on both
		// sides when unchanged. Where a path holds several leaves, which one a token replaced is
		// unknown, so an equal target leaf exempts none; an embedded document holding a token is
		// not a token.
		unchanged := count[p] == 1 && len(values[p]) == 1 && values[p][0] == n.Value
		if secret && !isToken(n.Value) && !unchanged {
			*n = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: pairedToken}
		}
	}, func(p string, k *yaml.Node) {
		// A redacted target leaf or key may hold a base key's text, so a base key the target does not
		// show in the same mapping is paired too.
		if secret && !isToken(k.Value) && !keys[p][k.Value] {
			*k = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: pairedToken}
		}
	})
	paired, err := encodeDocs(bdocs)
	if err != nil {
		return "", "", err
	}
	shown, err := encodeDocs(tdocs)
	if err != nil {
		return "", "", err
	}
	return paired, shown, nil
}

var errPairAlias = errors.New("api: a redacted configuration holds an alias")

// yamlDocs parses every document of a YAML stream into nodes, duplicate keys included.
func yamlDocs(s string) ([]*yaml.Node, error) {
	dec := yaml.NewDecoder(strings.NewReader(s))
	var docs []*yaml.Node
	for {
		var n yaml.Node
		if err := dec.Decode(&n); errors.Is(err, io.EOF) {
			return docs, nil
		} else if err != nil {
			return nil, err
		}
		if hasAlias(&n) {
			return nil, errPairAlias
		}
		docs = append(docs, &n)
	}
}

// hasAlias reports whether n or any node under it, mapping keys included, is an alias.
func hasAlias(n *yaml.Node) bool {
	if n.Kind == yaml.AliasNode {
		return true
	}
	return slices.ContainsFunc(n.Content, hasAlias)
}

// isToken reports whether a scalar is one whole redaction token, `<redacted>` or `<redacted:…>`
// (compilation §8.3).
func isToken(v string) bool {
	return (v == "<redacted>" || strings.HasPrefix(v, "<redacted:")) && strings.HasSuffix(v, ">") &&
		strings.Count(v, "<") == 1 && strings.Count(v, ">") == 1
}

// isRedacted reports whether a scalar holds a redaction token, in an embedded JSON document with
// its angle bracket escaped, matched without the backslash.
func isRedacted(v string) bool {
	return strings.Contains(v, "<redacted") || strings.Contains(v, "u003credacted")
}

// walkScalars calls fn on every scalar leaf of docs with its path, and keyFn, when set, on every
// scalar mapping key with its mapping's path, after the key's value has its path, so keyFn may
// rewrite the key; yamlDocs has refused aliases.
func walkScalars(docs []*yaml.Node, fn, keyFn func(p string, n *yaml.Node)) {
	esc := strings.NewReplacer("~", "~0", "/", "~1")
	var walk func(n *yaml.Node, p string)
	walk = func(n *yaml.Node, p string) {
		switch n.Kind {
		case yaml.DocumentNode:
			for _, c := range n.Content {
				walk(c, p)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := "?" // a key that is not a scalar names no path of its own
				if n.Content[i].Kind == yaml.ScalarNode {
					k = esc.Replace(n.Content[i].Value)
					if keyFn != nil {
						keyFn(p, n.Content[i])
					}
				}
				walk(n.Content[i+1], p+"/"+k)
			}
		case yaml.SequenceNode:
			for i, c := range n.Content {
				walk(c, p+"/"+strconv.Itoa(i))
			}
		case yaml.ScalarNode:
			fn(p, n)
		}
	}
	for i, d := range docs {
		walk(d, "doc"+strconv.Itoa(i))
	}
}

// encodeDocs writes docs as the redacted configuration is written: two-space indentation.
func encodeDocs(docs []*yaml.Node) (string, error) {
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	for _, d := range docs {
		if err := enc.Encode(d); err != nil {
			return "", err
		}
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return b.String(), nil
}

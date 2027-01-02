package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/propose"
)

// GET /clusters/{id}/proposals (persistence-api.md §3.2.4, compilation.md §6.3): which settings a
// cluster's machines repeat, the fragments that would carry them and, for each machine, the projected
// verdict. It stores nothing, records no act, opens no key and reads no node.

const proposalDeadline = 20 * time.Second // PA §3.2.4

// The reasons a machine is left out that the stored inputs decide.
const (
	reasonNotReadable    = "not-readable"
	reasonReleaseWaits   = "release-waits"
	reasonAssignmentFull = "assignment-full"
	reasonRecoveryMode   = "recovery-mode-active"
)

// maxSelected is the most names one assignment selects (§3.1).
const maxSelected = 256

type proposalsBody struct {
	Cluster     string           `json:"cluster"`
	Fingerprint string           `json:"fingerprint"`
	Proposals   []proposalBody   `json:"proposals"`
	LeftOut     []leftOutBody    `json:"leftOut"`
	NotOffered  []notOfferedBody `json:"notOffered"`
}

type proposalBody struct {
	Name     string        `json:"name"`
	Layer    string        `json:"layer"`
	Role     *string       `json:"role"`
	Document string        `json:"document"`
	Covers   []coveredBody `json:"covers"`
	LeftOut  []leftOutBody `json:"leftOut"`
}

type coveredBody struct {
	Machine string `json:"machine"`
	Verdict string `json:"verdict"`
}

// leftOutBody is a machine not covered: in no group (a reason only) or left out of one proposal, with the
// projected verdict, its reason and its differences, and With the other proposal it was projected beside.
type leftOutBody struct {
	Machine     string           `json:"machine"`
	Verdict     string           `json:"verdict,omitempty"`
	Reason      string           `json:"reason,omitempty"`
	Differences []differenceBody `json:"differences,omitempty"`
	With        string           `json:"with,omitempty"`
}

type notOfferedBody struct {
	Name    string        `json:"name"`
	Layer   string        `json:"layer"`
	Role    *string       `json:"role"`
	Why     string        `json:"why"`
	LeftOut []leftOutBody `json:"leftOut"`
}

// proposalMachine is one machine of the cluster as the proposals read it.
type proposalMachine struct {
	id, name, role, scope string
	applied, desired      string
	rec                   releaseRecord
	readable              bool
	names                 int
	reason                string // why it is in no group: "" for none
	base                  ingest.Sanitized
	composed              *propose.Applied // nil: the base alone was read, or this build does not compose the release's contract
}

func (m *proposalMachine) waits() bool { return m.desired != "" && m.desired != m.applied }

// groups is how many fragments the machine would select one of: the group of all and its role's.
func (m *proposalMachine) groups() int {
	if m.role == "" {
		return 1
	}
	return 2
}

// full says the assignment could not take one more name for each group the machine is in (§3.1: 256 names).
func (m *proposalMachine) full() bool { return m.names+m.groups() > maxSelected }

// proposalSet is the groups of one cluster, made from the roots the caller reads.
type proposalSet struct {
	cluster  string
	machines []*proposalMachine // by identifier
	plans    []propose.Plan
}

func (s *proposalSet) machine(id string) *proposalMachine {
	i := slices.IndexFunc(s.machines, func(m *proposalMachine) bool { return m.id == id })
	if i < 0 {
		return nil
	}
	return s.machines[i]
}

// loadProposals reads the cluster's machines and makes their groups. A machine whose id full admits is read
// as the check reads it, so a verdict can be projected on it; the others only as a base. The reads are the
// caller's: a machine whose root they do not admit is in no group.
func loadProposals(ctx context.Context, tx *sql.Tx, q *request, cluster string, full func(string) bool) (*proposalSet, error) {
	// A saved cluster's settings are in its places, which the proposals do not read (§3.2.4).
	var saved bool
	if err := tx.QueryRowContext(ctx, `SELECT saved FROM cluster WHERE id = $1`, cluster).Scan(&saved); err != nil {
		return nil, err
	}
	if saved {
		return nil, refuse(http.StatusConflict, "conflict",
			"a save was asked for this cluster, so no shared settings are proposed for it: change its places and save a version").
			with("rule", "saved-cluster")
	}
	s := &proposalSet{cluster: cluster}
	err := eachRow(ctx, tx, `SELECT m.id, coalesce(m.name, ''), m.scope_state, coalesce(s.desired, ''), coalesce(s.applied_release, ''),
			coalesce((SELECT ib.machine_role FROM import_base_revision ib WHERE ib.machine = m.id ORDER BY ib.created_at DESC, ib.id DESC LIMIT 1), '')
		FROM machine m JOIN machine_state s ON s.machine = m.id WHERE m.cluster = $1 ORDER BY m.id`, cluster, func(row *sql.Rows) error {
		m := &proposalMachine{}
		if err := row.Scan(&m.id, &m.name, &m.scope, &m.desired, &m.applied, &m.role); err != nil {
			return err
		}
		s.machines = append(s.machines, m)
		return nil
	})
	if err != nil {
		return nil, err
	}
	version, _, err := compile.Machinery()
	if err != nil {
		return nil, err
	}
	var in []propose.Machine
	for _, m := range s.machines {
		if m.applied != "" {
			if err := m.readInputs(ctx, tx, q); err != nil {
				return nil, err
			}
		}
		switch {
		case m.scope == "pre-restore-unaccounted":
			m.reason = reasonRecoveryMode
		case m.applied == "":
			m.reason = reasonNoApplied
		case !m.readable:
			m.reason = reasonNotReadable
		case m.waits():
			m.reason = reasonReleaseWaits
		case m.full():
			m.reason = reasonAssignmentFull
		}
		if m.reason != "" {
			continue
		}
		// A release of a contract this build does not compose: its machine has a base and no verdict.
		whole := full(m.id) && compile.CheckContract(version, m.rec.contract) == nil
		if whole {
			side, starts, err := equivalenceSideOf(ctx, tx, m.rec, m.id)
			switch {
			case err == nil:
				m.base, m.composed = side.Base, &propose.Applied{Side: side, Start: starts}
			case isOverBounds(err): // a fragment over the size or nesting bound, or the base
				whole = false
			default:
				return nil, err
			}
		}
		if !whole { // a base and no verdict, so that the grouping is the same with and without one
			m.base, err = baseOf(ctx, tx, m.rec)
			if isOverBounds(err) { // the base itself: in no group
				m.reason = compile.ReasonNotComposed
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		in = append(in, propose.Machine{ID: m.id, Name: m.name, Role: m.role, Base: m.base})
	}
	plans, failed, err := propose.Classify(in)
	if err != nil {
		return nil, err
	}
	s.plans = plans
	// A base that cannot be read as leaves is in no group: a function of its text, never of time.
	for _, id := range failed {
		s.machine(id).reason = compile.ReasonNotComposed
	}
	return s, nil
}

// readInputs reads what the stored records say of a machine with an Applied release: its record, whether
// the caller reads its root, and how many names its assignment selects.
func (m *proposalMachine) readInputs(ctx context.Context, tx *sql.Tx, q *request) error {
	var err error
	if m.rec, err = recordOf(ctx, tx, m.applied, m.id); err != nil {
		return fmt.Errorf("applied release %s of machine %s: %w", m.applied, m.id, err)
	}
	// The root is held to the document read's own refusals; any of them is only "not readable", which
	// shows nothing the revision's summary does not (§3.2.4).
	switch err := checkImportBaseRead(ctx, tx, q, m.rec.importBase); {
	case err == nil:
		m.readable = true
	case !errors.As(err, new(*refusal)):
		return err
	}
	if m.rec.assignment == "" {
		return nil
	}
	return tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM assignment_revision_profile WHERE revision = $1)
		+ (SELECT count(*) FROM assignment_revision_fragment WHERE revision = $1)`, m.rec.assignment).Scan(&m.names)
}

// baseOf is the stored text of a release's import base for machine.
func baseOf(ctx context.Context, tx *sql.Tx, r releaseRecord) (ingest.Sanitized, error) {
	reader := &snapshotReader{ctx: ctx, tx: tx}
	sources, err := reader.readSources([]snapshotMachine{{importBase: r.importBase}})
	if err != nil {
		return ingest.Sanitized{}, err
	}
	s := sources[r.importBase]
	return ingest.Stored(s.document, s.declarations)
}

// fingerprint is the SHA-256 of the stored inputs the answer rests on (§3.2.4): for each machine its
// root, Applied release, role, whether its Desired release waits, its scope, whether the caller reads the
// root and how many names it selects; for each group its name, layer, role and machines. It holds no
// text, no verdict and no reason that composing decided.
func (s *proposalSet) fingerprint() string {
	h := sha256.New()
	fmt.Fprintf(h, "cluster %q\n", s.cluster)
	for _, m := range s.machines {
		fmt.Fprintf(h, "machine %q root=%q applied=%q role=%q waits=%t scope=%q readable=%t names=%d\n",
			m.id, m.rec.importBase, m.applied, m.role, m.waits(), m.scope, m.readable, m.names)
	}
	for _, p := range s.plans {
		fmt.Fprintf(h, "group %q layer=%q role=%q machines=%q\n", p.Name, p.Layer, p.Role, strings.Join(p.Machines, ","))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// verdict is the check's comparison of m's Applied release with the proposed result: the base less the
// leaves the combination moves, and each of its fragments first among the assignment's own of its layer
// (compilation.md §6.3). A comparison that cannot be made, or outlasts ctx, is not-composed.
func (s *proposalSet) verdict(ctx context.Context, m *proposalMachine, combo ...propose.Plan) compile.Equivalence {
	undecided := compile.Equivalence{Verdict: compile.VerdictCannotDecide, Reason: compile.ReasonNotComposed}
	if m.composed == nil || ctx.Err() != nil { // past the deadline no machine's verdict is made: thinning is not cheap either
		return undecided
	}
	var paths []string
	var inserts []propose.Insert
	for _, p := range combo {
		paths = append(paths, p.Moves[m.id]...)
		inserts = append(inserts, propose.Insert{Layer: p.Layer, Fragment: p.Fragment})
	}
	thin, err := propose.Thinned(m.base, paths)
	if err != nil {
		return undecided
	}
	return compare(ctx, m.composed.Side, propose.Projected(*m.composed, thin, inserts))
}

func planRole(p propose.Plan) *string {
	if p.Role == "" {
		return nil
	}
	return &p.Role
}

func leftOutOf(m *proposalMachine, e compile.Equivalence) leftOutBody {
	b := leftOutBody{Machine: m.id, Verdict: e.Verdict, Reason: e.Reason}
	for _, d := range e.Differences {
		b.Differences = append(b.Differences, differenceBody(d))
	}
	return b
}

// body is the answer: each proposal with the verdict of each machine of its group. A role's proposal is
// projected beside the group of all's for a machine both cover, and a machine for which that pair is not
// the same is left out of the role's proposal alone (§6.3).
func (s *proposalSet) body(ctx context.Context) proposalsBody {
	out := proposalsBody{Cluster: s.cluster, Fingerprint: s.fingerprint(),
		Proposals: []proposalBody{}, LeftOut: []leftOutBody{}, NotOffered: []notOfferedBody{}}
	for _, m := range s.machines {
		if m.reason != "" {
			out.LeftOut = append(out.LeftOut, leftOutBody{Machine: m.id, Reason: m.reason})
		}
	}
	var all propose.Plan // the group of all's plan, once it is offered
	coveredByAll := map[string]bool{}
	for _, p := range s.plans {
		if p.Why != "" {
			out.NotOffered = append(out.NotOffered, notOfferedBody{Name: p.Name, Layer: p.Layer, Role: planRole(p), Why: p.Why, LeftOut: []leftOutBody{}})
			continue
		}
		covers, left := []coveredBody{}, []leftOutBody{}
		for _, id := range p.Machines {
			m := s.machine(id)
			e := s.verdict(ctx, m, p)
			var with string
			if e.Verdict == compile.VerdictSame && coveredByAll[id] && p.Layer == propose.LayerRole {
				with = all.Name
				e = s.verdict(ctx, m, all, p)
			}
			if e.Verdict == compile.VerdictSame {
				covers = append(covers, coveredBody{Machine: id, Verdict: e.Verdict})
				continue
			}
			l := leftOutOf(m, e)
			l.With = with
			left = append(left, l)
		}
		if len(covers) < 2 {
			out.NotOffered = append(out.NotOffered, notOfferedBody{Name: p.Name, Layer: p.Layer, Role: planRole(p), Why: "none-covered", LeftOut: left})
			continue
		}
		out.Proposals = append(out.Proposals, proposalBody{Name: p.Name, Layer: p.Layer, Role: planRole(p),
			Document: string(p.Fragment.Documents()), Covers: covers, LeftOut: left})
		if p.Layer == propose.LayerCluster {
			all = p
			for _, c := range covers {
				coveredByAll[c.Machine] = true
			}
		}
	}
	return out
}

func getProposals(a *API, w http.ResponseWriter, q *request) {
	deadline, cancel := context.WithTimeout(q.r.Context(), cmp.Or(a.o.proposalsFor, proposalDeadline))
	defer cancel()
	q.r = q.r.WithContext(deadline)
	w.Header().Set("Cache-Control", "no-store")
	var set *proposalSet
	err := readSnapshot(a, q, func(ctx context.Context, tx *sql.Tx) error {
		set = nil
		// The grants are the snapshot's: one ended since the request was routed admits nothing.
		if err := reread(ctx, tx, q); err != nil {
			return err
		}
		if a.o.inProposalRead != nil {
			a.o.inProposalRead()
		}
		if q.r.URL.RawQuery != "" {
			return refuse(http.StatusBadRequest, "invalid-request", "this request takes no query")
		}
		var found bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM cluster WHERE id = $1)`, q.cluster).Scan(&found); err != nil {
			return err
		}
		if !found {
			return refuse(http.StatusNotFound, "not-found", "no such resource")
		}
		var err error
		set, err = loadProposals(ctx, tx, q, q.cluster, func(string) bool { return true })
		if err == nil && ctx.Err() != nil { // the reads and the classification outlasted it
			return deadlineRefusal()
		}
		return err
	})
	setEpoch(w, q) // the epoch the read held; a 401 drops it again
	// A refusal the snapshot made stays its answer, however late; any other error after the deadline is the deadline's.
	if err != nil && deadline.Err() != nil && !errors.As(err, new(*refusal)) {
		err = deadlineRefusal()
	}
	if err != nil {
		a.fail(w, q, err)
		return
	}
	if a.o.afterProposalReads != nil {
		a.o.afterProposalReads()
	}
	writeJSON(w, "application/json", http.StatusOK, set.body(deadline))
}

// deadlineRefusal is a read that did not finish in time, which stored nothing.
func deadlineRefusal() *refusal {
	return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the proposals were not read within their deadline; nothing was stored").
		with("rule", "deadline")
}

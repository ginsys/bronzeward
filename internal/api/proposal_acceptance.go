package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/propose"
)

// POST /drafts/{id}/proposal-acceptances (persistence-api.md §3.2.4): the person's choice among the
// proposals of GET /clusters/{id}/proposals becomes draft entries: a fragment for each, a thinned import
// base for each machine named and its assignment with the new fragments first in their layers. The body
// holds no configuration; the server derives every entry again from the roots the caller reads now.

func proposalAcceptance() effectRoute {
	return effectRoute{action: "draft.proposal.accept", input: func() input { return &acceptInput{} }, effect: acceptProposals}
}

type acceptInput struct {
	Fingerprint string       `json:"fingerprint"`
	Accept      []acceptItem `json:"accept"`
}

type acceptItem struct {
	Proposal string   `json:"proposal"` // the answer's default name of the proposal
	Name     string   `json:"name"`     // the fragment's name, which the person may change
	Machines []string `json:"machines"` // the machines the answer showed as covered
}

type acceptAnswer struct {
	Draft   string `json:"draft"`
	Entries []any  `json:"entries"` // draftEntry, then sourceEntry values, as GET /drafts/{id} shows them, no fragment text
}

func invalidAccept(rule string, i int, member, detail string) *refusal {
	return refuse(http.StatusUnprocessableEntity, "validation-failed", detail).with("rule", rule).with("path", fmt.Sprintf("accept[%d].%s", i, member))
}

// proposalNames are the default names a proposal has: the group of all and one for each role.
func defaultProposalName(s string) bool {
	return s == propose.ClusterName || s == "controlplane-settings" || s == "worker-settings"
}

func (in *acceptInput) check(*API) error {
	if len(in.Accept) < 1 || len(in.Accept) > 3 {
		return errors.New("accept must list 1 to 3 proposals")
	}
	if len(in.Fingerprint) != 64 || strings.Trim(in.Fingerprint, "0123456789abcdef") != "" {
		return errors.New("fingerprint must be the 64 lowercase hexadecimal digits of a proposals answer's")
	}
	proposals, names := map[string]bool{}, map[string]bool{}
	for i, it := range in.Accept {
		switch {
		case !defaultProposalName(it.Proposal):
			return invalidAccept("proposal", i, "proposal", "proposal must be the default name of a proposal of the answer")
		case proposals[it.Proposal]:
			return invalidAccept("proposal", i, "proposal", "a proposal is accepted once")
		case !validName(it.Name):
			return invalidAccept("name", i, "name", "name must be 1 to 63 lowercase letters, digits and inner hyphens")
		case names[it.Name]:
			return invalidAccept("name", i, "name", "two proposals cannot take one name")
		case len(it.Machines) < 2:
			return invalidAccept("machines", i, "machines", "machines must list at least two machines")
		}
		proposals[it.Proposal], names[it.Name] = true, true
		seen := map[string]bool{}
		for _, m := range it.Machines {
			if id.MustHave(m, id.Machine) != nil || seen[m] {
				return invalidAccept("machines", i, "machines", "machines must list distinct machines")
			}
			seen[m] = true
		}
	}
	return nil
}

// picked is a proposal accepted for a machine, under the name the person chose.
type picked struct {
	plan propose.Plan
	name string
}

func acceptProposals(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*acceptInput)
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(a.o.proposalsFor, proposalDeadline))
	defer cancel()
	d, err := lockDraft(ctx, tx, q)
	if err != nil {
		return result{}, whenLate(ctx, err)
	}
	named := map[string]bool{}
	for _, it := range in.Accept {
		for _, m := range it.Machines {
			named[m] = true
		}
	}
	// The groups are made again from the roots the caller reads now, and only the machines named are composed.
	set, err := loadProposals(ctx, tx, q, d.cluster, func(m string) bool { return named[m] })
	if err != nil {
		return result{}, whenLate(ctx, err)
	}
	stale := refuse(http.StatusConflict, "stale-input", "Acceptance refused: what the proposals were made from moved.").with("cluster", d.cluster)
	if set.fingerprint() != in.Fingerprint {
		return result{}, stale
	}
	per := map[string][]picked{} // machine -> the proposals accepted for it, in the order given
	for i, it := range in.Accept {
		pi := slices.IndexFunc(set.plans, func(p propose.Plan) bool { return p.Name == it.Proposal })
		if pi < 0 || set.plans[pi].Why != "" {
			return result{}, stale
		}
		for _, m := range it.Machines {
			if !slices.Contains(set.plans[pi].Machines, m) {
				return result{}, invalidAccept("machines", i, "machines", "machines must be machines of the proposal's group")
			}
			per[m] = append(per[m], picked{plan: set.plans[pi], name: it.Name})
		}
	}
	heads := map[string]headState{}
	for _, mid := range slices.Sorted(maps.Keys(per)) {
		m := set.machine(mid)
		plans := make([]propose.Plan, len(per[mid]))
		for i, p := range per[mid] {
			plans[i] = p.plan
		}
		if e := set.verdict(ctx, m, plans...); e.Verdict != compile.VerdictSame {
			if ctx.Err() != nil {
				return result{}, deadlineRefusal()
			}
			return result{}, stale
		}
		// The assignment the proposal was projected on is the one the machine has now.
		h, err := headStateOf(ctx, tx, d, sourceKey{kind: "assignment", machine: mid})
		if err != nil {
			return result{}, whenLate(ctx, err)
		}
		if current := derefOr(h.current, ""); current != m.rec.assignment {
			return result{}, stale
		}
		heads[mid] = h
	}
	var held bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM draft_entry WHERE draft = $1)
		OR EXISTS (SELECT 1 FROM draft_source_entry WHERE draft = $1)`, d.id).Scan(&held); err != nil {
		return result{}, whenLate(ctx, err)
	}
	if held {
		return result{}, refuse(http.StatusConflict, "conflict", "the draft holds entries; accept proposals into an empty draft").
			with("rule", "draft-not-clean").with("draft", d.id)
	}
	for _, it := range in.Accept {
		// A name that a current profile of the cluster's view (its own, or one it adopted) pins is taken too, where some
		// machine of the cluster selects that profile: the release would compose two revisions of the name. A profile no
		// machine selects composes nothing (pipeline.go, pinConflict).
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM fragment WHERE cluster = $1 AND name = $2)
			OR EXISTS (SELECT 1 FROM library_adoption WHERE cluster = $1 AND kind = 'fragment' AND name = $2
				AND fragment_revision IS NOT NULL)
			OR EXISTS (SELECT 1 FROM profile_revision_fragment p JOIN fragment_revision f ON f.id = p.fragment_revision
				WHERE f.name = $2 AND p.revision IN (
					SELECT head_revision_id FROM profile WHERE cluster = $1 AND name IN `+selectedProfiles+`
					UNION SELECT profile_revision FROM library_adoption WHERE cluster = $1 AND kind = 'profile'
						AND profile_revision IS NOT NULL AND name IN `+selectedProfiles+`))`,
			d.cluster, it.Name).Scan(&taken); err != nil {
			return result{}, whenLate(ctx, err)
		}
		if taken {
			return result{}, refuse(http.StatusConflict, "conflict", "a fragment of this name exists in the cluster's view").
				with("rule", "name-taken").with("name", it.Name)
		}
	}
	if a.o.afterNameChecks != nil {
		a.o.afterNameChecks()
	}
	var fragments, bases, assignments []any
	// In name order, so two acceptances take the revision-number locks in one order (§5 rule 5).
	for _, it := range slices.SortedFunc(slices.Values(in.Accept), func(x, y acceptItem) int { return cmp.Compare(x.Name, y.Name) }) {
		e, err := writeProposedFragment(ctx, tx, q, d, it.Name, set.plans[slices.IndexFunc(set.plans, func(p propose.Plan) bool { return p.Name == it.Proposal })])
		if err != nil {
			return result{}, err
		}
		fragments = append(fragments, e)
	}
	for _, mid := range slices.Sorted(maps.Keys(per)) {
		m := set.machine(mid)
		var paths []string
		for _, p := range per[mid] {
			paths = append(paths, p.plan.Moves[mid]...)
		}
		thinned, err := propose.Thinned(m.base, paths)
		if err != nil {
			return result{}, err
		}
		_, role, err := importBaseDeclarations(ctx, tx, m.rec.importBase)
		if err != nil {
			return result{}, err
		}
		ibr, err := writeThinned(ctx, tx, q, d, mid, m.rec.importBase, role, thinned)
		if err != nil {
			return result{}, err
		}
		bases = append(bases, draftEntry{Kind: "import-base", Machine: mid, Revision: ibr})
		e, err := writeProposedAssignment(ctx, tx, q, d, m, per[mid], heads[mid])
		if err != nil {
			return result{}, err
		}
		assignments = append(assignments, e)
	}
	subjects := make([]string, 0, len(in.Accept)+len(per))
	for _, it := range in.Accept {
		subjects = append(subjects, it.Name)
	}
	subjects = append(subjects, slices.Sorted(maps.Keys(per))...)
	entries := slices.Concat(bases, fragments, assignments)
	return d.respond(ctx, tx, acceptAnswer{Draft: d.id, Entries: entries}, subjects...)
}

// selectedProfiles is the names of the profiles that the current assignment of some machine of $1's cluster selects.
const selectedProfiles = `(SELECT arp.profile FROM assignment a JOIN assignment_revision_profile arp ON arp.revision = a.head_revision_id
	WHERE a.cluster = $1)`

// whenLate is the deadline's refusal for an error that arrived after ctx expired, and err otherwise.
func whenLate(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return deadlineRefusal()
	}
	return err
}

func derefOr(s *string, or string) string {
	if s == nil {
		return or
	}
	return *s
}

// writeProposedFragment is an ordinary fragment write of a proposal's text under a new name: a cluster-scope
// entry in its layer with no base and no reference. The entry answers without the text, which the
// idempotency record would keep a second time.
func writeProposedFragment(ctx context.Context, tx *sql.Tx, q *request, d lockedDraft, name string, p propose.Plan) (sourceEntry, error) {
	emb, err := json.Marshal(append([]ingest.Embedded{}, p.Fragment.Declarations().Embedded...))
	if err != nil {
		return sourceEntry{}, err
	}
	frv := id.New(id.FragmentRevision)
	if _, err := tx.ExecContext(ctx, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, created_at, embedded)
		VALUES ($1, $2, $3, $4, $5, $6, now(), $7::jsonb)`, frv, d.cluster, name, p.Layer, string(p.Fragment.Documents()), q.principal.ID, string(emb)); err != nil {
		return sourceEntry{}, err
	}
	// The base is the absence the name check found: a publication of the name since is stale at publication, never
	// a base this entry would take from the head it reads now.
	return setEntry(ctx, tx, d, sourceKey{kind: "fragment", name: name}, frv, headState{})
}

// writeProposedAssignment is the machine's assignment entry: its current selections, with each accepted
// fragment first among its own of its layer, which is where the projection judged it.
func writeProposedAssignment(ctx context.Context, tx *sql.Tx, q *request, d lockedDraft, m *proposalMachine, in []picked, h headState) (sourceEntry, error) {
	var profiles []string
	fragments := map[string][]string{}
	if m.rec.assignment != "" {
		err := eachRow(ctx, tx, `SELECT 'profile'::text, ''::text, profile::text, position FROM assignment_revision_profile WHERE revision = $1
			UNION ALL SELECT 'fragment', layer::text, fragment::text, position FROM assignment_revision_fragment WHERE revision = $1 ORDER BY 1, 2, 4`, m.rec.assignment,
			func(row *sql.Rows) error {
				var kind, layer, name string
				var position int
				if err := row.Scan(&kind, &layer, &name, &position); err != nil {
					return err
				}
				if kind == "profile" {
					profiles = append(profiles, name)
				} else {
					fragments[layer] = append(fragments[layer], name)
				}
				return nil
			})
		if err != nil {
			return sourceEntry{}, err
		}
	}
	for _, p := range in {
		fragments[p.plan.Layer] = slices.Insert(fragments[p.plan.Layer], 0, p.name)
	}
	asr := id.New(id.AssignmentRevision)
	if _, err := tx.ExecContext(ctx, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`,
		asr, d.cluster, m.id, q.principal.ID); err != nil {
		return sourceEntry{}, err
	}
	for i, p := range profiles {
		if _, err := tx.ExecContext(ctx, `INSERT INTO assignment_revision_profile (revision, position, profile) VALUES ($1, $2, $3)`, asr, i, p); err != nil {
			return sourceEntry{}, err
		}
	}
	for _, layer := range fragmentLayers {
		for i, f := range fragments[layer] {
			if _, err := tx.ExecContext(ctx, `INSERT INTO assignment_revision_fragment (revision, layer, position, fragment)
				VALUES ($1, $2, $3, $4)`, asr, layer, i, f); err != nil {
				return sourceEntry{}, err
			}
		}
	}
	return setEntry(ctx, tx, d, sourceKey{kind: "assignment", machine: m.id}, asr, h)
}

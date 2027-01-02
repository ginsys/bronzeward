package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// asSave makes rel, in its own transaction, the release of a version saved on base ("" for none), as
// far as the reads of this file need one (§3.8). Its operation stands for the save's.
func asSave(t *testing.T, tx *sql.Tx, rel, base string) {
	t.Helper()
	mustExec(t, tx, `INSERT INTO save_request (operation, cluster, base)
		SELECT operation, cluster, nullif($2, '') FROM release WHERE id = $1`, rel, base)
	mustExec(t, tx, `INSERT INTO version (release, cluster, made_by) SELECT id, cluster, 'save' FROM release WHERE id = $1`, rel)
}

// wroteChange records that the save of rel took a change of author.
func wroteChange(t *testing.T, tx *sql.Tx, rel, author string) {
	t.Helper()
	mustExec(t, tx, `INSERT INTO save_request_change (operation, cluster, change, revision, author)
		SELECT operation, cluster, $2, 1, $3 FROM release WHERE id = $1`, rel, id.New(id.Change), author)
}

// wrotePlace records that author wrote what stands at the place of all machines in rel.
func wrotePlace(t *testing.T, tx *sql.Tx, rel, author string) {
	t.Helper()
	mustExec(t, tx, `INSERT INTO version_author (release, cluster, place, principal)
		SELECT id, cluster, 'all', $2 FROM release WHERE id = $1`, rel, author)
}

// ownFragment writes, in tx, a revision of a fragment of the cluster by author.
func (d *draftEnv) ownFragment(tx *sql.Tx, name, author string) string {
	d.t.Helper()
	frv := id.New(id.FragmentRevision)
	mustExec(d.t, tx, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, $2, $3, 'override', 'machine: {}', $4, '[]', now())`, frv, d.cluster, name, author)
	return frv
}

// attaches puts, at the place of all machines in the version rel, a fragment revision by author,
// brought by a profile revision of profileAuthor where that is not "".
func (d *draftEnv) attaches(tx *sql.Tx, rel, author, profileAuthor string) {
	d.t.Helper()
	frv := d.ownFragment(tx, "attached", author)
	var prv, shown any
	if profileAuthor != "" {
		p := id.New(id.ProfileRevision)
		mustExec(d.t, tx, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, 'brings', $3, now())`,
			p, d.cluster, profileAuthor)
		mustExec(d.t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision) VALUES ($1, $2, 0, $3)`,
			p, d.cluster, frv)
		prv, shown = p, "brings"
	}
	mustExec(d.t, tx, `INSERT INTO version_item (release, cluster, place, position, fragment_revision, fragment_owner,
		profile_revision, profile_owner, shown_name, profile_shown_name, machines)
		VALUES ($1, $2, 'all', 0, $3, $2, $4, CASE WHEN $4::text IS NOT NULL THEN $2 END, 'attached', $5, ARRAY[$6])`,
		rel, d.cluster, frv, prv, shown, d.machine)
}

// publishedFrom puts into the sources of the publication rel a fragment revision by author.
func (d *draftEnv) publishedFrom(tx *sql.Tx, rel, author string) {
	d.t.Helper()
	frv := id.New(id.FragmentRevision)
	mustExec(d.t, d.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, $2, 'published', 'override', 'machine: {}', $3, '[]', now())`, frv, d.cluster, author)
	mustExec(d.t, tx, `INSERT INTO release_source (release, cluster, kind, fragment, name, fragment_revision, head_revision)
		VALUES ($1, $2, 'fragment', $3, 'published', $4, 1)`, rel, d.cluster, d.fragmentHead("published", "override", frv, 1), frv)
}

// shareImportBase makes the releases written after rel compose d.machine from rel's import base, as
// a release that a version names for the machine must.
func (d *draftEnv) shareImportBase(tx *sql.Tx, rel string) {
	d.t.Helper()
	if err := tx.QueryRow(`SELECT import_base_revision FROM release_machine WHERE release = $1 AND machine = $2`,
		rel, d.machine).Scan(&d.importBase); err != nil {
		fatalf(d.t, "%v", err)
	}
}

// assignedBy gives d.machine, before its releases are written, an assignment revision by author
// that selects the named override fragments.
func (d *draftEnv) assignedBy(author string, fragments ...string) {
	d.t.Helper()
	h := [2]string{id.New(id.Assignment), id.New(id.AssignmentRevision)}
	tx, err := d.db.Begin() // a revision's selections are written with it
	if err != nil {
		fatalf(d.t, "%v", err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(d.t, tx, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at)
		VALUES ($1, $2, $3, $4, now())`, h[1], d.cluster, d.machine, author)
	for i, f := range fragments {
		mustExec(d.t, tx, `INSERT INTO assignment_revision_fragment (revision, layer, position, fragment)
			VALUES ($1, 'override', $2, $3)`, h[1], i, f)
	}
	mustExec(d.t, tx, `INSERT INTO assignment (id, cluster, machine, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, $3, $4, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, h[0], d.cluster, d.machine, h[1])
	if err := tx.Commit(); err != nil {
		fatalf(d.t, "%v", err)
	}
	d.heads = map[string][2]string{d.machine: h}
}

// selectNothingFromNowOn moves d.machine's assignment, after the release tx writes, to a revision
// that selects nothing, as a save does: the releases written after this one hold that revision.
func (d *draftEnv) selectNothingFromNowOn(tx *sql.Tx) {
	d.t.Helper()
	head, empty := d.heads[d.machine][0], id.New(id.AssignmentRevision)
	mustExec(d.t, tx, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at)
		VALUES ($1, $2, $3, $4, now())`, empty, d.cluster, d.machine, d.principalOf("h-author"))
	mustExec(d.t, tx, `UPDATE assignment SET head_revision_id = $2, head_revision = 2 WHERE id = $1`, head, empty)
	d.heads[d.machine] = [2]string{head, empty}
}

// savedCase is what one case of the self-approval mark adds:to the publication saved on, and to the
// release of the save. me is the approver.
type savedCase struct {
	published func(d *draftEnv, tx *sql.Tx, rel, me string)
	saved     func(d *draftEnv, tx *sql.Tx, rel, base, me string)
}

// savedPlanEnv is newPlanEnv with its target release made a saved one on the applied publication. It
// returns the principal of sub, the approver the case's rows name. Each setup runs before the
// releases are written.
func savedPlanEnv(t *testing.T, sub string, c savedCase, setup ...func(*draftEnv)) *planEnv {
	t.Helper()
	return newPlanEnv(t, append(setup, func(d *draftEnv) {
		me, base := d.principalOf(sub), ""
		d.releaseRows = func(tx *sql.Tx, rel string) {
			if base == "" {
				base = rel
				if c.published != nil {
					c.published(d, tx, rel, me)
				}
				return
			}
			asSave(t, tx, rel, base)
			c.saved(d, tx, rel, base, me)
		}
	})...)
}

// §3.8 "Plans and rules for a version": a plan of a saved cluster is for the machine's Desired release,
// whatever it does. A cluster never saved answers as before, with no rule.
func TestSavedClusterPlanNotDesired(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	publisher := p.human("h-publisher")
	plan := func(k, body string) map[string]any {
		return wantProblem(t, p.plan(publisher, k, body), http.StatusConflict, "conflict")
	}
	older := []string{applyBody(p.applied.rel, p.machine, ""), adoptBody(p.applied.rel, p.machine, "")}
	for i, body := range older {
		if doc := plan(fmt.Sprintf("k-plan-never-saved-%d", i), body); doc["rule"] != nil {
			t.Fatalf("never saved: rule %v", doc["rule"])
		}
	}
	markSaved(t, p.db, p.cluster)
	for i, body := range older {
		if doc := plan(fmt.Sprintf("k-plan-saved-cluster-%d", i), body); doc["rule"] != "not-desired" || doc["desired"] != p.target.rel {
			t.Fatalf("saved: rule %v, desired %v", doc["rule"], doc["desired"])
		}
	}
	decode[planBody](t, p.plan(publisher, "k-plan-saved-desired0", applyBody(p.target.rel, p.machine, "")), http.StatusCreated)
}

// §3.2.3 and §3.2.4: the equivalence check of a saved release, on either side, is refused.
func TestEquivalenceCheckOfASave(t *testing.T) {
	t.Parallel()
	// The asker imported every base, so they may read every text the check would compare.
	p := savedPlanEnv(t, "h-author", savedCase{saved: func(*draftEnv, *sql.Tx, string, string, string) {}},
		func(d *draftEnv) { d.importedBy = d.principalOf("h-author") })
	for _, rel := range []string{p.applied.rel, p.target.rel} {
		var ibr string
		if err := p.db.QueryRow(`SELECT import_base_revision FROM release_machine WHERE release = $1 AND machine = $2`,
			rel, p.machine).Scan(&ibr); err != nil {
			t.Fatal(err)
		}
		p.readBy(p.machine, ibr, p.principalOf("h-author"))
	}
	check := func(release string) {
		t.Helper()
		rec := p.do(p.api, call{method: "POST", token: p.human("h-author"),
			path: prefix + "/releases/" + release + "/machines/" + p.machine + "/equivalence-checks"})
		if doc := wantProblem(t, rec, http.StatusConflict, "conflict"); doc["rule"] != "saved-cluster" {
			t.Fatalf("rule %v", doc["rule"])
		}
	}
	check(p.target.rel) // the saved release, against a publication
	mustExec(t, p.db, `UPDATE machine_state SET applied_release = $2 WHERE machine = $1`, p.machine, p.target.rel)
	check(p.applied.rel) // a publication, against a saved Applied
}

// §3.2.4: a saved cluster gets no proposals, and accepts none that were read before.
func TestSavedClusterProposals(t *testing.T) {
	t.Parallel()
	p := newProposalEnv(t)
	p.readable()
	read := p.proposals()
	draft, etag := p.newDraft("k-draft-share-0123456789")
	markSaved(t, p.db, p.cluster)
	for _, rec := range []*httptest.ResponseRecorder{
		p.get(p.author, ""),
		p.accept(p.warden, draft, etag, "k-accept-0123456789", read.Fingerprint,
			acceptItem{Proposal: "shared-settings", Name: "shared-settings", Machines: p.all()}),
	} {
		if doc := wantProblem(t, rec, http.StatusConflict, "conflict"); doc["rule"] != "saved-cluster" {
			t.Fatalf("rule %v", doc["rule"])
		}
	}
	if n := count(t, p.db, `SELECT count(*) FROM draft_source_entry WHERE draft = $1`, draft); n != 0 {
		t.Fatalf("%d entries written", n)
	}
}

// §3.8 "Who wrote a version": the self-approval mark of a plan of a saved release reads the records of
// the version and of its save, not a draft's entries.
func TestApprovalSelfApprovalOfASave(t *testing.T) {
	for _, tc := range []struct {
		name     string
		approver string // h-approver when ""
		planner  string // the robot when ""
		savedCase
		want []string
		// selects, where not nil, is what an assignment revision of the approver's selects.
		selects []string
		// usedBy, where not "", is whose assignment revision selects the publication's fragment.
		usedBy string
	}{
		// A save writes a revision that selects nothing, under the person who asked for it.
		{name: "an assignment that selects nothing", selects: []string{}, savedCase: savedCase{
			saved: func(*draftEnv, *sql.Tx, string, string, string) {}}, want: []string{}},
		{name: "a selection that the publication saved on holds", selects: []string{"published"}, savedCase: savedCase{
			published: func(d *draftEnv, tx *sql.Tx, rel, _ string) {
				d.publishedFrom(tx, rel, d.principalOf("h-author"))
				d.shareImportBase(tx, rel)
				// So the approver's selection is in the publication saved on alone.
				d.selectNothingFromNowOn(tx)
			},
			saved: func(d *draftEnv, tx *sql.Tx, rel, base, _ string) {
				mustExec(d.t, tx, `INSERT INTO release_source (release, cluster, kind, fragment, name, fragment_revision, head_revision)
					SELECT $1, cluster, kind, fragment, name, fragment_revision, head_revision FROM release_source
					WHERE release = $2 AND name = 'published'`, rel, base)
				mustExec(d.t, tx, `INSERT INTO version_machine (release, cluster, machine, text_order, result_release, not_compared)
					SELECT release, cluster, machine, ARRAY[import_base_revision], $3, false FROM release_machine
					WHERE release = $1 AND machine = $2`, rel, d.machine, base)
			}}, want: []string{"authored-reused"}},
		{name: "nothing of the approver's", savedCase: savedCase{saved: func(d *draftEnv, tx *sql.Tx, rel, _, _ string) {
			other := d.principalOf("h-author")
			wroteChange(d.t, tx, rel, other)
			wrotePlace(d.t, tx, rel, other)
		}, published: func(d *draftEnv, tx *sql.Tx, rel, me string) { d.publishedFrom(tx, rel, me) }}, want: []string{}},
		{name: "a value that another person saved", savedCase: savedCase{saved: func(d *draftEnv, tx *sql.Tx, rel, _, me string) {
			wroteChange(d.t, tx, rel, me)
			wrotePlace(d.t, tx, rel, me)
		}}, want: []string{"authored-change"}},
		{name: "a value kept from an earlier version", savedCase: savedCase{saved: func(d *draftEnv, tx *sql.Tx, rel, _, me string) {
			wrotePlace(d.t, tx, rel, me)
		}}, want: []string{"authored-reused"}},
		{name: "a fragment that another person attached", savedCase: savedCase{saved: func(d *draftEnv, tx *sql.Tx, rel, _, me string) {
			d.attaches(tx, rel, me, "")
		}}, want: []string{"authored-reused"}},
		{name: "a profile that brings an attached fragment", savedCase: savedCase{saved: func(d *draftEnv, tx *sql.Tx, rel, _, me string) {
			d.attaches(tx, rel, d.principalOf("h-author"), me)
		}}, want: []string{"authored-reused"}},
		{name: "an import that the save took", savedCase: savedCase{
			// The imports of the releases after this one are the approver's.
			published: func(d *draftEnv, _ *sql.Tx, _, me string) { d.importedBy = me },
			saved: func(d *draftEnv, tx *sql.Tx, rel, _, me string) {
				mustExec(d.t, tx, `INSERT INTO save_request_import (operation, cluster, machine, import_base_revision)
					SELECT r.operation, r.cluster, m.machine, m.import_base_revision FROM release r
					JOIN release_machine m ON m.release = r.id WHERE r.id = $1`, rel)
				wrotePlace(d.t, tx, rel, me)
			}}, want: []string{"authored-change"}},
		{name: "a change on top of the publication saved on", usedBy: "h-author", savedCase: savedCase{
			published: func(d *draftEnv, tx *sql.Tx, rel, me string) { d.publishedFrom(tx, rel, me) },
			saved: func(d *draftEnv, tx *sql.Tx, rel, _, me string) {
				wroteChange(d.t, tx, rel, me)
				wrotePlace(d.t, tx, rel, me)
			}}, want: []string{"authored-change", "authored-reused"}},
		// An item counts as reused only where a machine selected it (§3.8).
		{name: "a fragment that the publication lists and no machine selected", savedCase: savedCase{
			published: func(d *draftEnv, tx *sql.Tx, rel, me string) { d.publishedFrom(tx, rel, me) },
			saved: func(d *draftEnv, tx *sql.Tx, rel, _, me string) {
				wroteChange(d.t, tx, rel, me)
				wrotePlace(d.t, tx, rel, me)
			}}, want: []string{"authored-change"}},
		{name: "a machine that keeps the texts of another release", usedBy: "h-author", savedCase: savedCase{
			published: func(d *draftEnv, tx *sql.Tx, rel, me string) {
				d.publishedFrom(tx, rel, me)
				d.shareImportBase(tx, rel)
			},
			saved: func(d *draftEnv, tx *sql.Tx, rel, base, _ string) {
				mustExec(d.t, tx, `INSERT INTO version_machine (release, cluster, machine, text_order, result_release, not_compared)
					SELECT release, cluster, machine, ARRAY[import_base_revision], $3, false FROM release_machine
					WHERE release = $1 AND machine = $2`, rel, d.machine, base)
			}}, want: []string{"authored-reused"}},
		// The plan is a person's, so the robot is in the release through its change alone.
		{name: "a change of the approver's automation", approver: "h-all", planner: "h-publisher", savedCase: savedCase{
			saved: func(d *draftEnv, tx *sql.Tx, rel, _, _ string) { wroteChange(d.t, tx, rel, d.robotID) },
		}, want: []string{"owned-automation"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.approver == "" {
				tc.approver = "h-approver"
			}
			if publication := tc.published; tc.usedBy != "" {
				tc.published = func(d *draftEnv, tx *sql.Tx, rel, me string) {
					publication(d, tx, rel, me)
					d.selectNothingFromNowOn(tx)
				}
			}
			p := savedPlanEnv(t, tc.approver, tc.savedCase, func(d *draftEnv) {
				if tc.selects != nil {
					d.assignedBy(d.principalOf(tc.approver), tc.selects...)
				}
				if tc.usedBy != "" {
					d.assignedBy(d.principalOf(tc.usedBy), "published")
				}
			})
			planner := p.robot
			if tc.planner != "" {
				planner = p.human(tc.planner)
			}
			plan := decode[planBody](t, p.plan(planner, "k-plan-0123456789ab", applyBody(p.target.rel, p.machine, "")), http.StatusCreated)
			b := decode[approvalBody](t, p.approve(p.human(tc.approver), "k-approve-0123456789", plan.ID), http.StatusCreated)
			if want := (selfApproval{Marked: len(tc.want) > 0, Reasons: tc.want}); !reflect.DeepEqual(b.SelfApproval, want) {
				t.Fatalf("self-approval %+v, want %+v", b.SelfApproval, want)
			}
		})
	}
}

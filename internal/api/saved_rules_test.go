package api

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// The rows of a version's places, as far as a standing rule reads them (§3.8). The test writes them;
// no route writes a version yet.

// ownText gives the version rel an own text at place, with one reference where generation is not "".
func (d *draftEnv) ownText(tx *sql.Tx, rel, place, document, generation string) {
	d.t.Helper()
	own := id.New(id.OwnText)
	mustExec(d.t, tx, `INSERT INTO own_text (id, cluster, document, embedded) VALUES ($1, $2, $3, '[]')`,
		own, d.cluster, document)
	if generation != "" {
		mustExec(d.t, tx, `INSERT INTO own_text_reference (own_text, cluster, name, kind, version, generation)
			VALUES ($1, $2, 'registry/x', 'string', 1, $3)`, own, d.cluster,
			"gen/"+d.cluster+"/ing_"+strings.Repeat("a", 26)+"/"+generation)
	}
	mustExec(d.t, tx, `INSERT INTO version_text (release, cluster, place, machine, own_text)
		VALUES ($1, $2, $3, CASE WHEN $3 = 'machine' THEN $4 END, $5)`, rel, d.cluster, place, d.machine, own)
}

// item attaches frv of owner at the place of all machines in the version rel, brought by the profile
// revision prv where that is not "", for the machine of the release that is or is not d.machine.
func (d *draftEnv) item(tx *sql.Tx, rel, frv, owner, prv string, mine bool) {
	d.t.Helper()
	mustExec(d.t, tx, `INSERT INTO version_item (release, cluster, place, position, fragment_revision, fragment_owner,
		profile_revision, profile_owner, shown_name, profile_shown_name, machines)
		SELECT $1, $2, 'all', (SELECT count(*) FROM version_item WHERE release = $1), $3, $4, nullif($5, ''),
			CASE WHEN $5 <> '' THEN $2 END, 'attached',
			CASE WHEN $5 <> '' THEN 'brings' END, ARRAY[machine]
		FROM release_machine WHERE release = $1 AND (machine = $6) = $7`, rel, d.cluster, frv, owner, prv, d.machine, mine)
}

// comparedAs records the machine of the version rel, whose result is that of the release result.
func (d *draftEnv) comparedAs(tx *sql.Tx, rel, result string, notCompared bool) {
	d.t.Helper()
	mustExec(d.t, tx, `INSERT INTO version_machine (release, cluster, machine, text_order, result_release, not_compared)
		VALUES ($1, $2, $3, ARRAY['own'], $4, $5)`, rel, d.cluster, d.machine, result, notCompared)
}

// versionMatch is a matchEnv whose target release is a version saved on the Applied one, in a saved
// cluster. listed and profile are revisions a rule can name; shared is a library revision.
type versionMatch struct {
	*matchEnv
	listed, unlisted, shared, profile string
}

// newVersionMatch is a versionMatch with applied, where not nil, making the Applied release a version
// too, and saved giving the target release its places.
func newVersionMatch(t *testing.T, applied, saved func(v *versionMatch, tx *sql.Tx, rel, base string)) *versionMatch {
	t.Helper()
	v := &versionMatch{}
	v.matchEnv = newMatchEnv(t, false, func(d *draftEnv) {
		v.matchEnv = &matchEnv{planEnv: &planEnv{draftEnv: d}} // the releases are written before it returns
		v.listed = d.fragmentRevision(d.cluster, "listed", "override")
		v.unlisted = d.fragmentRevision(d.cluster, "unlisted", "override")
		v.shared, _ = d.sharedRows("newer-shared", false, 0)
		v.profile = id.New(id.ProfileRevision)
		tx, err := d.db.Begin() // a revision's rows are written with it
		if err != nil {
			fatalf(d.t, "%v", err)
		}
		defer func() { _ = tx.Rollback() }()
		mustExec(d.t, tx, `INSERT INTO profile_revision (id, cluster, name, author, created_at)
			VALUES ($1, $2, 'brings', $3, now())`, v.profile, d.cluster, d.seed)
		mustExec(d.t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision)
			VALUES ($1, $2, 0, $3)`, v.profile, d.cluster, v.listed)
		if err := tx.Commit(); err != nil {
			fatalf(d.t, "%v", err)
		}
		base := ""
		d.releaseRows = func(tx *sql.Tx, rel string) {
			if base == "" {
				base = rel
				d.shareImportBase(tx, rel)
				if applied != nil {
					asSave(d.t, tx, rel, "")
					applied(v, tx, rel, "")
				}
				return
			}
			asSave(d.t, tx, rel, base)
			saved(v, tx, rel, base)
		}
	})
	markSaved(t, v.db, v.cluster)
	v.later(t, v.target.rel, 1)
	return v
}

// later moves the publish time of rel, which the seed gives every release alike: a real one is
// strictly later than the release before it (§6.2).
func (v *versionMatch) later(t *testing.T, rel string, seconds int) {
	t.Helper()
	v.alter(t, "release", `UPDATE release SET published_at = published_at + $1 * interval '1 second' WHERE id = $2`, seconds, rel)
}

// attachedWith is an Applied or a saved version that attaches the listed revision, with an own text at
// place where that is not "".
func attachedWith(place, document, generation string) func(*versionMatch, *sql.Tx, string, string) {
	return func(v *versionMatch, tx *sql.Tx, rel, _ string) {
		v.item(tx, rel, v.listed, v.cluster, "", true)
		if place != "" {
			v.ownText(tx, rel, place, document, generation)
		}
	}
}

// §3.8 "Plans and rules for a version": a standing rule reads the places of a saved release where it
// reads the assignment of a published one.
func TestSavedReleaseRules(t *testing.T) {
	t.Parallel()
	same := attachedWith("", "", "")
	text := func(place string) func(*versionMatch, *sql.Tx, string, string) {
		return attachedWith(place, "machine: {}", "")
	}
	attaching := func(prv string, mine bool, owner, frv func(*versionMatch) string) func(*versionMatch, *sql.Tx, string, string) {
		return func(v *versionMatch, tx *sql.Tx, rel, base string) {
			v.item(tx, rel, frv(v), owner(v), map[string]string{"profile": v.profile}[prv], mine)
		}
	}
	cluster := func(v *versionMatch) string { return v.cluster }
	library := func(*versionMatch) string { return "library" }
	listed := func(v *versionMatch) string { return v.listed }
	unlisted := func(v *versionMatch) string { return v.unlisted }
	shared := func(v *versionMatch) string { return v.shared }
	both := func(a, b func(*versionMatch, *sql.Tx, string, string)) func(*versionMatch, *sql.Tx, string, string) {
		return func(v *versionMatch, tx *sql.Tx, rel, base string) { a(v, tx, rel, base); b(v, tx, rel, base) }
	}
	compared := func(notCompared bool) func(*versionMatch, *sql.Tx, string, string) {
		return func(v *versionMatch, tx *sql.Tx, rel, base string) {
			v.item(tx, rel, v.listed, v.cluster, "", true)
			v.comparedAs(tx, rel, base, notCompared)
		}
	}
	for _, c := range []struct {
		name           string
		applied, saved func(*versionMatch, *sql.Tx, string, string)
		adopt, profile bool // the operation, and whether the rule names the profile too
		ruled          bool
	}{
		{name: "what the rule names, on a publication", saved: same, ruled: true},
		{name: "an own text of all machines", saved: text("all")},
		{name: "an own text of the workers", saved: text("worker")},
		{name: "an own text of the machine", saved: text("machine")},
		{name: "an own text of the control planes", saved: text("controlplane"), ruled: true},
		{name: "the same text and secret", applied: attachedWith("machine", "machine: {}", "one"),
			saved: attachedWith("machine", "machine: {}", "one"), ruled: true},
		{name: "a changed secret", applied: attachedWith("all", "machine: {}", "one"), saved: attachedWith("all", "machine: {}", "two")},
		{name: "a changed value", applied: attachedWith("worker", "machine: {}", ""), saved: attachedWith("worker", "cluster: {}", "")},
		{name: "a text at another place", applied: text("all"), saved: text("worker")},
		{name: "a text taken away", applied: text("machine"), saved: same},
		{name: "a library version the rule does not name", saved: attaching("", true, library, shared)},
		{name: "a profile the rule does not name", saved: attaching("profile", true, cluster, listed)},
		{name: "a profile the rule names", saved: attaching("profile", true, cluster, listed), profile: true, ruled: true},
		{name: "another machine's item", saved: both(same, attaching("", false, library, shared)), ruled: true},
		{name: "nothing attached", saved: func(*versionMatch, *sql.Tx, string, string) {}},
		{name: "a detach, where the rule names what stays", applied: both(same, attaching("", true, cluster, unlisted)),
			saved: same, ruled: true},
		{name: "an adoption of what the rule names, with an own text", saved: text("all"), adopt: true, ruled: true},
		{name: "an adoption with a revision outside the rule", saved: attaching("", true, cluster, unlisted), adopt: true},
		{name: "saved without a comparison", saved: compared(true)},
		{name: "compared", saved: compared(false), ruled: true},
		{name: "an adoption saved without a comparison", saved: compared(true), adopt: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			v := newVersionMatch(t, c.applied, c.saved)
			operation, content := "apply-config", []string{v.listed}
			if c.adopt {
				operation = "adopt"
				mustExec(t, v.db, `UPDATE machine_state SET applied_release = NULL, applied_digest = NULL, applied_source = NULL,
					baseline_revision = NULL WHERE machine = $1`, v.machine)
			}
			if c.profile {
				content = append(content, v.profile)
			}
			rule := v.rule(t, "h-approver", operation, content, nil)
			if b := v.create(t, v.api, operation, ""); c.ruled {
				v.wantRuled(t, b, rule.ID)
			} else {
				v.wantProposed(t, b)
			}
		})
	}
}

// §3.8 "A machine that cannot be compared": no rule approves while a version after the Applied one, up
// to the planned one, saved the machine without a comparison, so a person's apply of it comes first.
func TestSavedReleaseRulesNotCompared(t *testing.T) {
	t.Parallel()
	v := newVersionMatch(t, nil, func(v *versionMatch, tx *sql.Tx, rel, base string) {
		v.item(tx, rel, v.listed, v.cluster, "", true)
		v.comparedAs(tx, rel, base, true)
	})
	first := v.target.rel
	v.releaseRows = func(tx *sql.Tx, rel string) {
		asSave(t, tx, rel, first)
		v.item(tx, rel, v.listed, v.cluster, "", true)
		v.comparedAs(tx, rel, v.applied.rel, false)
	}
	v.target = v.release(v.secondDraft("k-draft3-0123456789"), 1, releaseProvenance)
	v.later(t, v.target.rel, 2)
	v.role(t, "release_machine", v.target.rel, "worker")
	mustExec(t, v.db, `UPDATE machine_state SET desired = $2 WHERE machine = $1`, v.machine, v.target.rel)
	rule := v.rule(t, "h-approver", "apply-config", []string{v.listed}, nil)
	v.wantProposed(t, v.apply(t))
	// An adoption set Applied to that version and the machine still holds another configuration: it
	// runs "as imported" (§3.8 "Which version a machine runs").
	mustExec(t, v.db, `UPDATE machine_state SET applied_release = $2, applied_source = 'adoption',
		applied_digest = sha256('as imported') WHERE machine = $1`, v.machine, first)
	v.wantProposed(t, v.apply(t))
	// A person applied the version that was saved without a comparison.
	mustExec(t, v.db, `UPDATE machine_state SET applied_source = 'operation', applied_digest = (SELECT configuration_digest
		FROM release_machine WHERE release = $2 AND machine = $1) WHERE machine = $1`, v.machine, first)
	v.wantRuled(t, v.apply(t), rule.ID)
}

// §3.8: in a saved release only what is attached counts, not what its assignment revision selects.
func TestSavedReleaseRulesSelectionIsNoAttachment(t *testing.T) {
	t.Parallel()
	base := ""
	m := newMatchEnv(t, true, func(d *draftEnv) {
		selected := d.releaseRows
		d.releaseRows = func(tx *sql.Tx, rel string) {
			selected(tx, rel)
			if base == "" {
				base = rel
				return
			}
			asSave(d.t, tx, rel, base)
		}
	})
	markSaved(t, m.db, m.cluster)
	m.applyRule(t)
	m.wantProposed(t, m.apply(t))
}

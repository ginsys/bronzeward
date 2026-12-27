package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// matchEnv is a planEnv whose machine a standing rule can fit (persistence-api.md §10.3.3): both
// releases compiled on one import base, every role worker, and the machine's assignment selecting a
// profile, which pins a cluster fragment and a shared one, and a fragment of its own. content is
// those four revisions: all the releases compose.
type matchEnv struct {
	*planEnv
	rules                    *ruleEnv
	prv, pinned, shared, own string
	content                  []string
}

// newMatchEnv is a matchEnv; selections false leaves the assignment selecting nothing, so that the
// releases compose the import base alone.
func newMatchEnv(t *testing.T, selections bool, setup ...func(*draftEnv)) *matchEnv {
	t.Helper()
	m := &matchEnv{}
	compose := func(d *draftEnv) {
		if selections {
			m.compose(d)
		}
	}
	m.planEnv = newPlanEnv(t, append([]func(*draftEnv){compose}, setup...)...)
	m.rules = &ruleEnv{draftEnv: m.draftEnv}
	if selections {
		m.content = []string{m.prv, m.pinned, m.shared, m.own}
	}
	m.alter(t, "release_machine", `UPDATE release_machine SET import_base_revision = $1 WHERE release = $2 AND machine = $3`,
		m.target.ibr, m.applied.rel, m.machine)
	m.role(t, "import_base_revision", m.target.ibr, "worker")
	m.role(t, "release_machine", m.applied.rel, "worker")
	m.role(t, "release_machine", m.target.rel, "worker")
	return m
}

// compose gives d.machine an assignment that selects the profile "workers" and the fragment "own",
// and makes each release name what it selects.
func (m *matchEnv) compose(d *draftEnv) {
	t := d.t
	t.Helper()
	m.pinned = d.fragmentRevision(d.cluster, "pinned", "cluster")
	pinnedHead := d.fragmentHead("pinned", "cluster", m.pinned, 1)
	var sharedHead string
	m.shared, sharedHead = d.sharedRows("shared-base", true, 1)
	m.own = d.fragmentRevision(d.cluster, "own", "override")
	ownHead := d.fragmentHead("own", "override", m.own, 1)
	m.prv = id.New(id.ProfileRevision)
	asr, asg, prf := id.New(id.AssignmentRevision), id.New(id.Assignment), id.New(id.Profile)
	tx, err := d.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, 'workers', $3, now())`,
		m.prv, d.cluster, d.seed)
	mustExec(t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision, library)
		VALUES ($1, $2, 0, $3, false), ($1, $2, 1, $4, true)`, m.prv, d.cluster, m.pinned, m.shared)
	mustExec(t, tx, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`,
		asr, d.cluster, d.machine, d.seed)
	mustExec(t, tx, `INSERT INTO assignment_revision_profile (revision, position, profile) VALUES ($1, 0, 'workers')`, asr)
	mustExec(t, tx, `INSERT INTO assignment_revision_fragment (revision, layer, position, fragment) VALUES ($1, 'override', 0, 'own')`, asr)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	mustExec(t, d.db, `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, 'cluster', 'workers', $3, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, prf, d.cluster, m.prv)
	mustExec(t, d.db, `INSERT INTO assignment (id, cluster, machine, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, $3, $4, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, asg, d.cluster, d.machine, asr)
	d.heads = map[string][2]string{d.machine: {asg, asr}}
	d.releaseRows = func(tx *sql.Tx, rel string) {
		mustExec(t, tx, `INSERT INTO release_source (release, cluster, kind, profile, name, profile_revision, head_revision)
			VALUES ($1, $2, 'profile', $3, 'workers', $4, 1)`, rel, d.cluster, prf, m.prv)
		mustExec(t, tx, `INSERT INTO release_source (release, cluster, kind, fragment, name, fragment_revision, head_revision)
			VALUES ($1, $2, 'fragment', $3, 'pinned', $4, 1), ($1, $2, 'fragment', $5, 'own', $6, 1)`,
			rel, d.cluster, pinnedHead, m.pinned, ownHead, m.own)
		mustExec(t, tx, `INSERT INTO release_source (release, cluster, kind, fragment, name, fragment_revision, scope)
			VALUES ($1, $2, 'fragment', $3, 'shared-base', $4, 'library')`, rel, d.cluster, sharedHead, m.shared)
	}
}

// alter runs q on table with its immutability trigger off, to seed a state no route writes.
func (m *matchEnv) alter(t *testing.T, table, q string, args ...any) {
	t.Helper()
	mustExec(t, m.db, `ALTER TABLE `+table+` DISABLE TRIGGER immutable_rows`)
	mustExec(t, m.db, q, args...)
	mustExec(t, m.db, `ALTER TABLE `+table+` ENABLE TRIGGER immutable_rows`)
}

// role sets the recorded role of the machine's import base revision (key its id) or compiled
// artifact (key the release); "" for none.
func (m *matchEnv) role(t *testing.T, table, key, role string) {
	t.Helper()
	q := `UPDATE import_base_revision SET machine_role = NULLIF($1, '') WHERE id = $2 AND machine = $3`
	if table == "release_machine" {
		q = `UPDATE release_machine SET machine_role = NULLIF($1, '') WHERE release = $2 AND machine = $3`
	}
	m.alter(t, table, q, role, key, m.machine)
}

// adoptable leaves the machine with no Applied and no Desired, so that an adopt plan is a first
// adoption.
func (m *matchEnv) adoptable(t *testing.T) {
	t.Helper()
	mustExec(t, m.db, `UPDATE machine_state SET applied_release = NULL, applied_digest = NULL, applied_source = NULL,
		baseline_revision = NULL, desired = NULL WHERE machine = $1`, m.machine)
}

func quoted(ids []string) string {
	out := make([]string, len(ids))
	for i, v := range ids {
		out[i] = strconv.Quote(v)
	}
	return "[" + strings.Join(out, ",") + "]"
}

// rule writes a rule of operation listing content (a library revision of its own where content is
// empty, a rule listing at least one) as the human name; extra replaces members.
func (m *matchEnv) rule(t *testing.T, name, operation string, content []string, extra map[string]string) ruleSeen {
	t.Helper()
	if len(content) == 0 {
		v, _ := m.sharedRows("listed-"+strconv.Itoa(int(m.rules.keys.Load())), false, 0)
		content = []string{v}
	}
	body := map[string]string{"operation": strconv.Quote(operation), "content": quoted(content)}
	for k, v := range extra {
		body[k] = v
	}
	return m.rules.rule(name, body)
}

func (m *matchEnv) applyRule(t *testing.T) ruleSeen {
	t.Helper()
	return m.rule(t, "h-approver", "apply-config", m.content, nil)
}

// create makes a plan of the target release through h as the robot; extra adds body members.
func (m *matchEnv) create(t *testing.T, h http.Handler, operation, extra string) planBody {
	t.Helper()
	body := applyBody(m.target.rel, m.machine, extra)
	if operation == "adopt" {
		body = adoptBody(m.target.rel, m.machine, extra)
	}
	return decode[planBody](t, m.do(h, call{method: "POST", path: prefix + "/plans", token: m.robot, key: m.key(), body: body}),
		http.StatusCreated)
}

func (m *matchEnv) apply(t *testing.T) planBody { return m.create(t, m.api, "apply-config", "") }

func (m *matchEnv) get(t *testing.T, h http.Handler, plan string) planBody {
	t.Helper()
	return decode[planBody](t, m.do(h, call{method: "GET", path: prefix + "/plans/" + plan, token: m.human("h-viewer")}), http.StatusOK)
}

// wantRuled holds b to a plan approved by rule at its creation.
func (m *matchEnv) wantRuled(t *testing.T, b planBody, rule string) {
	t.Helper()
	if b.State != "approved" || b.Approval == nil || b.Revision != 2 {
		t.Fatalf("plan state %q, approval %v, revision %d; want approved by rule %s", b.State, b.Approval, b.Revision, rule)
	}
	if n := count(t, m.db, `SELECT count(*) FROM approval WHERE id = $1 AND plan = $2 AND rule = $3`, *b.Approval, b.ID, rule); n != 1 {
		t.Fatalf("plan %s is not approved by rule %s", b.ID, rule)
	}
}

func (m *matchEnv) wantProposed(t *testing.T, b planBody) {
	t.Helper()
	if b.State != "proposed" || b.Approval != nil || b.Revision != 1 {
		t.Fatalf("plan state %q, approval %v, revision %d; want proposed", b.State, b.Approval, b.Revision)
	}
	if n := count(t, m.db, `SELECT count(*) FROM approval WHERE plan = $1`, b.ID); n != 0 {
		t.Fatalf("%d approvals of a proposed plan", n)
	}
}

// commit is the commitment of plan b by a controller of the current epoch, on matching evidence.
func (m *matchEnv) commit(t *testing.T, b planBody) (*commitEnv, error) {
	t.Helper()
	ce := &commitEnv{planEnv: m.planEnv, pid: b.ID, a: observer(t, m.env, &fakeExecutor{}, options{})}
	ce.evidence(t, ce.pid, nil)
	_, err := ce.a.commitPlan(context.Background(), ce.pid)
	return ce, err
}

// observed records, for the adoption of plan b, an observation by a controller of the current epoch
// that shows what the plan binds, and answers that controller.
func (m *matchEnv) observed(t *testing.T, b planBody, o options) *API {
	t.Helper()
	ae := &adoptEnv{planEnv: m.planEnv, pid: b.ID, a: observer(t, m.env, &fakeExecutor{}, o)}
	if err := m.db.QueryRow(`SELECT p.assignment_revision, mc.smbios_uuid::text, mc.talos_node_id, c.talos_cluster_id,
			i.configuration_digest
		FROM plan p JOIN machine mc ON mc.id = p.machine JOIN cluster c ON c.id = p.cluster
			JOIN release_machine rm ON rm.release = p.release AND rm.machine = p.machine
			JOIN import_base_revision i ON i.id = rm.import_base_revision
		WHERE p.id = $1`, b.ID).Scan(&ae.assignment, &ae.uuid, &ae.nodeID, &ae.clusterID, &ae.baseline); err != nil {
		t.Fatal(err)
	}
	ae.observed(t, nil)
	return ae.a
}

// §10.3.3 "When a rule approves" and "An approval by rule": a plan that fits a rule is approved in
// its creating transaction and answers approved at revision 2; the approval names the rule and its
// author, has no act, approver or role, and is one approval entry after the plan's on the machine's
// timeline; its resource answers approver null and the rule; a replay answers the same plan; and
// the plan commits.
func TestRuleApprovesAtCreation(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	rule := m.applyRule(t)
	k := m.key()
	rec := m.plan(m.robot, k, applyBody(m.target.rel, m.machine, ""))
	b := decode[planBody](t, rec, http.StatusCreated)
	m.wantRuled(t, b, rule.ID)
	if got := m.get(t, m.api, b.ID); got.State != "approved" || *got.Approval != *b.Approval || got.Revision != 2 {
		t.Fatalf("read %+v", got)
	}
	if again := m.plan(m.robot, k, applyBody(m.target.rel, m.machine, "")); again.Body.String() != rec.Body.String() {
		t.Fatalf("replay: %d %s", again.Code, again.Body)
	}
	author, ep := m.principalOf("h-approver"), epoch(t, m.db)
	read := m.do(m.api, call{method: "GET", path: prefix + "/approvals/" + *b.Approval, token: m.human("h-viewer")})
	got := decode[approvalBody](t, read, http.StatusOK)
	want := approvalBody{ID: *b.Approval, Plan: b.ID, Rule: &approvalRule{ID: rule.ID, Author: author}, Epoch: ep,
		SelfApproval: selfApproval{Reasons: []string{}}}
	if !reflect.DeepEqual(got, want) || !strings.Contains(read.Body.String(), `"approver":null`) {
		t.Fatalf("approval %s", read.Body)
	}
	if n := count(t, m.db, `SELECT count(*) FROM approval a
			JOIN machine_event e ON e.machine = a.machine AND e.revision = a.revision AND e.kind = 'approval'
		WHERE a.id = $1 AND a.act IS NULL AND a.approver IS NULL AND a.role IS NULL AND a.authority = $2 AND a.epoch = $3
			AND a.revision = $4 AND a.at = (SELECT created_at FROM plan WHERE id = a.plan)
			AND e.entry = jsonb_build_object('plan', a.plan, 'approval', a.id, 'rule', $5::text, 'author', $2::text,
				'selfApproval', jsonb_build_object('marked', false, 'reasons', jsonb_build_array()), 'unseenOverwrite', false)`,
		*b.Approval, author, ep, b.TimelineRevision+1, rule.ID); n != 1 {
		t.Fatal("no approval record and entry as an approval by rule")
	}
	if n := count(t, m.db, `SELECT count(*) FROM act WHERE $1 = ANY (subjects) AND action <> 'plan.create'`, b.ID); n != 0 {
		t.Fatalf("%d acts besides the creation", n)
	}
	if _, err := m.commit(t, b); err != nil {
		t.Fatal(err)
	}
	// A person's approval answers a null rule.
	person := m.create(t, m.api, "apply-config", `,"skipStandingRules":true`)
	apr := decode[approvalBody](t, m.approve(m.human("h-approver"), m.key(), person.ID), http.StatusCreated)
	read = m.do(m.api, call{method: "GET", path: prefix + "/approvals/" + apr.ID, token: m.human("h-viewer")})
	if !strings.Contains(read.Body.String(), `"rule":null`) || !strings.Contains(read.Body.String(), `"role":"warden"`) {
		t.Fatalf("a person's approval %s", read.Body)
	}
}

// §10.3.3 "When a rule approves": a request that skips standing rules creates the plan proposed;
// the same request without the member, or with it false, is approved.
func TestRuleSkippedByRequest(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	rule := m.applyRule(t)
	m.wantProposed(t, m.create(t, m.api, "apply-config", `,"skipStandingRules":true`))
	m.wantRuled(t, m.create(t, m.api, "apply-config", `,"skipStandingRules":false`), rule.ID)
	m.wantRuled(t, m.apply(t), rule.ID)
}

// The seven fit conditions (§10.3.3 "A rule fits a plan only when all of these hold"), each failing
// alone, leave the plan proposed. The control of every case is TestRuleApprovesAtCreation's plan.
func TestRuleFitConditions(t *testing.T) {
	t.Parallel()
	without := func(m *matchEnv, v string) []string {
		return slices.DeleteFunc(slices.Clone(m.content), func(x string) bool { return x == v })
	}
	rule := func(t *testing.T, m *matchEnv) { m.applyRule(t) }
	listing := func(drop func(*matchEnv) string) func(*testing.T, *matchEnv) {
		return func(t *testing.T, m *matchEnv) { m.rule(t, "h-approver", "apply-config", without(m, drop(m)), nil) }
	}
	role := func(table string, key func(*matchEnv) string, v string) func(*testing.T, *matchEnv) {
		return func(t *testing.T, m *matchEnv) {
			m.applyRule(t)
			m.role(t, table, key(m), v)
		}
	}
	target := func(m *matchEnv) string { return m.target.rel }
	base := func(m *matchEnv) string { return m.target.ibr }
	held := func(m *matchEnv) string { return m.applied.rel }
	for _, c := range []struct {
		name  string
		setup func(*testing.T, *matchEnv)
	}{
		{"no rule", func(*testing.T, *matchEnv) {}},
		{"a rule of the other operation", func(t *testing.T, m *matchEnv) { m.rule(t, "h-approver", "adopt", m.content, nil) }},
		{"a revoked rule", func(t *testing.T, m *matchEnv) {
			r := m.applyRule(t)
			decode[ruleRevocationBody](t, m.rules.revokeRule(m.api, m.human("h-approver"), m.key(), r.ID),
				http.StatusCreated)
		}},
		{"an expired rule", func(t *testing.T, m *matchEnv) {
			r := m.applyRule(t)
			m.alter(t, "approval_rule", `UPDATE approval_rule SET at = at - interval '2 hours', expires_at = at - interval '1 hour'
				WHERE id = $1`, r.ID)
		}},
		{"a rule of a lapsed epoch", func(t *testing.T, m *matchEnv) {
			r := m.applyRule(t)
			earlier := id.New(id.Epoch)
			mustExec(t, m.db, `INSERT INTO recovery_epoch (epoch, entered_at) VALUES ($1, now() - interval '1 day')`, earlier)
			mustExec(t, m.db, `INSERT INTO lapsed_epoch (epoch) VALUES ($1)`, earlier)
			m.alter(t, "approval_rule", `UPDATE approval_rule SET epoch = $2 WHERE id = $1`, r.ID, earlier)
		}},
		{"a rule naming another machine", func(t *testing.T, m *matchEnv) {
			m.rule(t, "h-approver", "apply-config", m.content,
				map[string]string{"allWorkers": "", "machines": quoted([]string{m.target.machine2})})
		}},
		{"an import base that is not worker", role("import_base_revision", base, "controlplane")},
		{"an import base with no role", role("import_base_revision", base, "")},
		{"a compiled artifact that is control plane", role("release_machine", target, "controlplane")},
		{"a compiled artifact with no role", role("release_machine", target, "")},
		{"an Applied artifact that is control plane", role("release_machine", held, "controlplane")},
		{"an Applied artifact with no role", role("release_machine", held, "")},
		{"a drift record the plan binds", func(t *testing.T, m *matchEnv) {
			m.applyRule(t)
			openDriftOn(t, m.db, m.machine)
		}},
		{"the profile revision unlisted", listing(func(m *matchEnv) string { return m.prv })},
		{"a fragment the profile pins unlisted", listing(func(m *matchEnv) string { return m.pinned })},
		{"a shared revision unlisted", listing(func(m *matchEnv) string { return m.shared })},
		{"the assignment's own fragment unlisted", listing(func(m *matchEnv) string { return m.own })},
		{"another import base than Applied's", func(t *testing.T, m *matchEnv) {
			rule(t, m)
			other := id.New(id.ImportBase)
			mustExec(t, m.db, `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
				baseline_digest_key, configuration_digest, machine_role, created_at, author)
				SELECT $1, machine, document, embedded, baseline_ciphertext, baseline_digest, baseline_digest_key, configuration_digest,
					machine_role, created_at, author FROM import_base_revision WHERE id = $2`, other, m.target.ibr)
			m.alter(t, "release_machine", `UPDATE release_machine SET import_base_revision = $1 WHERE release = $2 AND machine = $3`,
				other, m.applied.rel, m.machine)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := newMatchEnv(t, true)
			c.setup(t, m)
			m.wantProposed(t, m.apply(t))
		})
	}
	// A deniedSubjects listing of the author, with no revocation recorded.
	t.Run("a listed author", func(t *testing.T) {
		t.Parallel()
		m := newMatchEnv(t, true)
		m.applyRule(t)
		m.cfg.DeniedSubjects = []config.DeniedSubject{{Iss: m.iss.URL, Sub: "h-approver"}}
		m.wantProposed(t, m.create(t, m.build(options{}), "apply-config", ""))
	})
	// An apply that composes the import base alone waits for a person, whatever the rule lists.
	t.Run("an apply composing the import base alone", func(t *testing.T) {
		t.Parallel()
		m := newMatchEnv(t, false)
		m.applyRule(t)
		m.wantProposed(t, m.apply(t))
	})
}

// An adoption fits where its composition is listed, the import base alone included; a rule of
// another cluster does not name it.
func TestRuleAdoption(t *testing.T) {
	t.Parallel()
	for name, selections := range map[string]bool{"with selections": true, "the import base alone": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMatchEnv(t, selections)
			m.adoptable(t)
			rule := m.rule(t, "h-approver", "adopt", m.content, nil)
			b := m.create(t, m.api, "adopt", "")
			m.wantRuled(t, b, rule.ID)
			// The controller's loop picks the plan, and its adoption record reads the rule in place of
			// the approver.
			a := m.observed(t, b, options{})
			candidates, err := a.adoptCandidates(context.Background())
			if err != nil || len(candidates) != 1 || candidates[0].plan != b.ID {
				t.Fatalf("candidates %+v, %v", candidates, err)
			}
			if _, err := a.commitAdoption(context.Background(), b.ID); err != nil {
				t.Fatal(err)
			}
			if n := count(t, m.db, `SELECT count(*) FROM adoption_record WHERE plan = $1 AND approval = $2`, b.ID, *b.Approval); n != 1 {
				t.Fatalf("%d adoption records under the rule's approval", n)
			}
		})
	}
	t.Run("a rule of another cluster", func(t *testing.T) {
		t.Parallel()
		m := newMatchEnv(t, false)
		m.adoptable(t)
		other := m.createCluster(m.api, m.human("h-importer"), m.key())
		m.rule(t, "h-approver", "adopt", nil, map[string]string{"cluster": strconv.Quote(other)})
		m.wantProposed(t, m.create(t, m.api, "adopt", ""))
	})
}

// The newest rule that fits approves, by writing time then identifier; a rule written after a plan
// existed approves nothing for it.
func TestRuleNewestFits(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	before := m.apply(t)
	older := m.applyRule(t)
	newer := m.rule(t, "h-all", "apply-config", m.content, nil)
	// A newer rule that does not fit is passed over.
	m.rule(t, "h-approver", "adopt", m.content, nil)
	m.wantRuled(t, m.apply(t), newer.ID)
	m.wantProposed(t, m.get(t, m.api, before.ID))
	decode[ruleRevocationBody](t, m.rules.revokeRule(m.api, m.human("h-approver"), m.key(), newer.ID),
		http.StatusCreated)
	m.wantRuled(t, m.apply(t), older.ID)
}

// A candidate that expires while the creation waits is dropped at the reading that gives the plan
// its creation time, and the next that fits approves it (§10.3.3 "Locks and checks").
func TestRuleExpiryJudgedAtCreationTime(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	older := m.applyRule(t)
	short := m.applyRule(t)
	m.alter(t, "approval_rule", `UPDATE approval_rule SET expires_at = clock_timestamp() + interval '2 seconds' WHERE id = $1`, short.ID)
	lock := holdActOrder(t, m.db)
	done, k := make(chan *httptest.ResponseRecorder, 1), m.key()
	go func() {
		done <- m.plan(m.robot, k, applyBody(m.target.rel, m.machine, ""))
	}()
	waitForLockWaits(t, m.db, 1)
	time.Sleep(2500 * time.Millisecond)
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	m.wantRuled(t, decode[planBody](t, <-done, http.StatusCreated), older.ID)
}

// The self-approval mark of an approval by rule is computed against the rule's author (§10.5), and
// never blocks.
func TestRuleSelfApprovalOfAuthor(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true, func(d *draftEnv) { d.seed = d.principalOf("h-approver") })
	rule := m.applyRule(t)
	b := m.apply(t)
	m.wantRuled(t, b, rule.ID)
	got := decode[approvalBody](t, m.do(m.api, call{method: "GET", path: prefix + "/approvals/" + *b.Approval,
		token: m.human("h-viewer")}), http.StatusOK)
	if !got.SelfApproval.Marked || !slices.Contains(got.SelfApproval.Reasons, "authored-reused") {
		t.Fatalf("self-approval %+v", got.SelfApproval)
	}
}

// The first test §10.3.3 requires before a rule is enabled for a send: a control plane plan that
// fits a rule in every other respect is created proposed.
func TestRuleControlPlanePlanWaits(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"apply-config", "adopt"} {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			m := newMatchEnv(t, true)
			if operation == "adopt" {
				m.adoptable(t)
			}
			m.rule(t, "h-approver", operation, m.content, nil)
			m.role(t, "import_base_revision", m.target.ibr, "controlplane")
			m.role(t, "release_machine", m.target.rel, "controlplane")
			if operation == "apply-config" {
				m.role(t, "release_machine", m.applied.rel, "controlplane")
			}
			m.wantProposed(t, m.create(t, m.api, operation, ""))
		})
	}
}

// ruleApprovalOf puts an approval of plan b by rule in place as a creation writes one, which no
// creation does for a plan whose machine is not a worker.
func (m *matchEnv) ruleApprovalOf(t *testing.T, b planBody, rule ruleSeen) {
	t.Helper()
	tx, err := m.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	b.Machine = m.machine
	var at time.Time
	if err := tx.QueryRow(`SELECT clock_timestamp()`).Scan(&at); err != nil {
		t.Fatal(err)
	}
	if err := approveByRule(context.Background(), tx, &b, rule.ID, rule.Author, at); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// The second and third: a rule approval put in place for such a plan is refused at commitment with
// not-a-worker, nothing sent or recorded; a person's apply to a control plane machine still
// commits.
func TestRuleControlPlaneCommitment(t *testing.T) {
	t.Parallel()
	controlPlane := func(t *testing.T) (*matchEnv, ruleSeen) {
		m := newMatchEnv(t, true)
		rule := m.applyRule(t)
		m.role(t, "import_base_revision", m.target.ibr, "controlplane")
		m.role(t, "release_machine", m.target.rel, "controlplane")
		m.role(t, "release_machine", m.applied.rel, "controlplane")
		return m, rule
	}
	t.Run("a rule approval is refused", func(t *testing.T) {
		t.Parallel()
		m, rule := controlPlane(t)
		b := m.apply(t)
		m.ruleApprovalOf(t, b, rule)
		ce, err := m.commit(t, b)
		ce.wantRefused(t, err, "1", "not-a-worker", "")
	})
	// Each of the three roles the restriction reads refuses on its own.
	for name, change := range map[string]func(*testing.T, *matchEnv){
		"the import base": func(t *testing.T, m *matchEnv) { m.role(t, "import_base_revision", m.target.ibr, "controlplane") },
		"the compiled artifact": func(t *testing.T, m *matchEnv) {
			m.role(t, "release_machine", m.target.rel, "")
		},
		"the Applied artifact": func(t *testing.T, m *matchEnv) {
			m.role(t, "release_machine", m.applied.rel, "controlplane")
		},
	} {
		t.Run("a rule approval is refused for "+name, func(t *testing.T) {
			t.Parallel()
			m := newMatchEnv(t, true)
			rule := m.applyRule(t)
			b := m.apply(t)
			m.wantRuled(t, b, rule.ID)
			change(t, m)
			ce, err := m.commit(t, b)
			ce.wantRefused(t, err, "1", "not-a-worker", "")
		})
	}
	t.Run("a person's apply commits", func(t *testing.T) {
		t.Parallel()
		m, _ := controlPlane(t)
		b := m.apply(t)
		m.wantProposed(t, b)
		decode[approvalBody](t, m.approve(m.human("h-approver"), m.key(), b.ID), http.StatusCreated)
		decode[applyStartBody](t, m.startApply(m.human("h-approver"), m.key(), b.ID), http.StatusCreated)
		if _, err := m.commit(t, b); err != nil {
			t.Fatal(err)
		}
	})
}

// A rule approval of an adoption whose machine is not a worker is refused at the adoption record.
func TestRuleControlPlaneAdoption(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	m.adoptable(t)
	rule := m.rule(t, "h-approver", "adopt", m.content, nil)
	b := m.create(t, m.api, "adopt", "")
	m.wantRuled(t, b, rule.ID)
	a := m.observed(t, b, options{}) // evidence that would record the adoption
	m.role(t, "release_machine", m.target.rel, "controlplane")
	_, err := a.commitAdoption(context.Background(), b.ID)
	var refused *adoptionRefused
	if !errors.As(err, &refused) || refused.Comparison != "4.2" || refused.Cause != "not-a-worker" {
		t.Fatalf("got %v", err)
	}
	if n := count(t, m.db, `SELECT count(*) FROM operation WHERE plan = $1`, b.ID); n != 0 {
		t.Fatalf("%d operations", n)
	}
}

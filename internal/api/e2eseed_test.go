package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/database"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/staging"
)

// seeded names the records the e2e harness's browser cases read (web/e2e/auth.conf.ts serves this
// as JSON): one cluster of two machines and its release, and one plan of the target release in each
// state a plan page shows. Committed is the plan of Operation, whose first attempt is recorded, or
// with no attempt where the seed is asked for none (BW_E2E_SEED_ATTEMPT=none): a resolution to
// cancelled is refused once an attempt exists (recovery_acts.go), so the browser cases that cancel
// the operation read the seed without one.
type seeded struct {
	Cluster   string `json:"cluster"`
	Release   string `json:"release"`
	Machine   string `json:"machine"`  // the committed plan's
	Machine2  string `json:"machine2"` // the others'
	Operation string `json:"operation"`
	Plans     struct {
		Proposed  string `json:"proposed"`
		Approved  string `json:"approved"`
		Committed string `json:"committed"`
		Expired   string `json:"expired"`
		Cancelled string `json:"cancelled"`
		Revoked   string `json:"revoked"`
	} `json:"plans"`
	// Observations are the recovery observations of the accounting cases (BW_E2E_SEED_OBSERVATIONS=1), absent otherwise.
	Observations *seededObservations `json:"observations,omitempty"`
}

// seededObservations names the recovery observations written for the accounting of a scope and of an attempt, with the shifts
// TestRecoveryAccounting uses. The seeded attempt's transport deadline is one minute ahead, so the committed plan's machine has
// First as the first read after it (the one start the server accepts), Later after that (a start it refuses) and End after the
// settle floor; the other machine has no attempt, and has Start, Soon (within the settle floor of it, reading another resource
// version) and End (a version that moved).
type seededObservations struct {
	Machine struct {
		First string `json:"first"`
		Later string `json:"later"`
		End   string `json:"end"`
	} `json:"machine"`
	Machine2 struct {
		Start string `json:"start"`
		Soon  string `json:"soon"`
		End   string `json:"end"`
	} `json:"machine2"`
}

// seedObservations writes the recovery observations of seededObservations. The accounting decision reads them after a recovery
// entry whose stop is older than they are, so a browser case enters recovery with a stop an hour back.
func seedObservations(t *testing.T, ae *attemptEnv) *seededObservations {
	t.Helper()
	o := &seededObservations{}
	o.Machine.First = ae.recoveryRead(t, ae.machine, 3*time.Minute, "rv1")
	o.Machine.Later = ae.recoveryRead(t, ae.machine, 5*time.Minute, "rv1")
	o.Machine.End = ae.recoveryRead(t, ae.machine, 6*time.Minute, "rv1")
	o.Machine2.Start = ae.recoveryRead(t, ae.machine2, 5*time.Minute, "rv1")
	o.Machine2.Soon = ae.recoveryRead(t, ae.machine2, 5*time.Minute+10*time.Second, "rv2")
	o.Machine2.End = ae.recoveryRead(t, ae.machine2, 6*time.Minute, "rv2")
	return o
}

// seedEnv is newAttemptEnv whose controller is registered before it commits: its owner stands for
// another instance that still runs. Without the registration the deployment's controller, already
// running, would take the operation over (execution-recovery.md §3.4).
func seedEnv(t *testing.T) *attemptEnv {
	t.Helper()
	ae := &attemptEnv{commitEnv: newCommitEnv(t, "")}
	ae.registerAs(t, ae.a.d.owner.ID, 24*365*time.Hour, 24*365*time.Hour)
	ae.commit(t)
	return ae
}

// seedPlans makes ae's records into one plan per state. The committed plan goes first: its
// operation holds the cluster's rollout scope, so a running controller dispatches none of the
// others. With no attempt (attempt false) the operation is itself one a controller might dispatch:
// TestE2ESeedWithoutAttemptSurvivesARunningController proves it does not. Only the proposed plan is left for a browser sign-in to approve, and it is made by the
// automation identity, so any warden other than that identity may.
func seedPlans(t *testing.T, ae *attemptEnv, attempt bool) seeded {
	t.Helper()
	if attempt {
		ae.seedAttempt(t)
	}
	ae.second(t)
	s := seeded{Cluster: ae.cluster, Release: ae.target.rel, Machine: ae.machine, Machine2: ae.machine2, Operation: ae.op}
	s.Plans.Committed, s.Plans.Approved = ae.pid, ae.plan2
	fresh := func(k string) string {
		return decode[planBody](t, ae.plan(ae.robot, "k-seed-"+k+"-0123456789", applyBody(ae.target.rel, ae.machine2, "")), http.StatusCreated).ID
	}
	s.Plans.Proposed = fresh("proposed")
	s.Plans.Expired = fresh("expired")
	ae.expirePlan(t, s.Plans.Expired, 0)
	s.Plans.Cancelled = fresh("cancelled")
	if rec := ae.cancel(ae.robot, "k-seed-cancel-0123456789", s.Plans.Cancelled, `{"reason":"seeded"}`); rec.Code != http.StatusOK { // a cancellation answers 200, a revocation 201
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
	}
	s.Plans.Revoked = fresh("revoked")
	apr := decode[approvalBody](t, ae.approve(ae.human("h-approver"), "k-seed-approve-0123456789", s.Plans.Revoked), http.StatusCreated).ID
	if rec := ae.revokeApproval(ae.human("h-recovery"), "k-seed-revoke-0123456789", apr, `{"reason":"seeded"}`); rec.Code != http.StatusCreated {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
	}
	return s
}

// useDatabase points newEnvWith at db until the test ends.
func useDatabase(t *testing.T, db *sql.DB) {
	t.Helper()
	was := testDB
	testDB = func(*testing.T) *sql.DB { return db }
	t.Cleanup(func() { testDB = was })
}

// seedRules writes the records of the standing approval rule case (BW_E2E_SEED_RULES=1, ginsys/bronzeward#1318): one
// cluster whose machine reads worker, and releases whose assignment for it composes a profile, the two fragments the
// profile pins and a fragment of its own (newMatchEnv). It seeds no plan. Release is the target release.
func seedRules(t *testing.T) (seeded, *matchEnv) {
	t.Helper()
	m := newMatchEnv(t, true)
	return seeded{Cluster: m.cluster, Release: m.target.rel, Machine: m.machine}, m
}

// seedProposals writes the records of the shared settings case (BW_E2E_SEED_PROPOSALS=1, ginsys/bronzeward#1385): a cluster of two
// workers and two control planes Applied from one release, whose imported configurations repeat settings, with every machine's
// imported configuration readable. It names the cluster and the machines.
func seedProposals(t *testing.T) (seeded, *proposalEnv) {
	t.Helper()
	p := newProposalEnv(t)
	p.readable()
	return seeded{Cluster: p.cluster, Release: p.rel, Machine: p.ids["w1"], Machine2: p.ids["w2"]}, p
}

// seedPlaces writes the records of the configuration page's case (BW_E2E_SEED_PLACES, ginsys/bronzeward#1730): a cluster of two
// control planes and three workers. "places-import" selects no fragment anywhere. "places" has fragments for all machines, for the
// workers and for one machine. "places-unread" has beside them a fragment of one worker that cannot be read as settings, and one
// that is selected and has no revision. "places-order" is "places" with a fragment for all machines that today's order lets win over
// what cp-1 was imported with. "places-changes" is "places" with changes that wait. "places-cards" is "places" with network cards at
// cp-1. "places-profiles" is "places" with the library profile base at every machine and storage at w-1 and w-2.
func seedPlaces(t *testing.T, state string) (seeded, placeEnv) {
	t.Helper()
	e := newPlaceEnv(t)
	mustExec(t, e.db, `UPDATE machine SET name = 'cp-1' WHERE id = $1`, e.machine)
	mustExec(t, e.db, `UPDATE import_base_revision SET machine_role = 'controlplane' WHERE id = $1`, e.ibr)
	mustExec(t, e.db, `ALTER TABLE assignment DISABLE TRIGGER USER`)
	var everywhere, twoWorkers []string // the profiles of every machine, and of w-1 and w-2
	if state == "places-profiles" {
		e.adoptedSharedProfile("base", e.sharedRevision("tuning"))
		e.adoptedSharedProfile("storage", e.sharedRevision("volumes"))
		everywhere, twoWorkers = []string{"base"}, []string{"base", "storage"}
	}
	selects := func(fragments ...string) {
		mustExec(t, e.db, `UPDATE assignment SET head_revision_id = $2 WHERE machine = $1`, e.machine, e.publishEnv.assignmentRevision(everywhere, fragments...))
	}
	var shared, workers, one []string
	if state != "places-import" {
		e.text("platform", "global", yamlDoc("KubeNodeConfig", "labels:\n  site: office\n  tier: standard\n")+"---\n"+
			yamlDoc("TimeSyncConfig", "ntp:\n  servers: [time.example.test]\n")+"---\n"+
			buildFragment("  sysctls:\n    vm.max_map_count: \"262144\"\n  kubelet:\n    extraArgs:\n      max-pods: \"110\"\n      rotate-server-certificates: \"true\"\n"))
		e.text("compute", "role", yamlDoc("KubeNodeConfig", "labels:\n  tier: compute\n  site:\n    $patch: delete\n")+"---\n"+
			"machine:\n  kubelet:\n    extraArgs:\n      max-pods: \"200\"\n  files:\n    - path: /var/etc/motd\n      op: create\n      permissions: 0o644\n      content: |\n        This machine is managed.\n        Ask before you change it.\n")
		e.text("gpu", "override", yamlDoc("KubeNodeConfig", "labels:\n  tier: gpu\n")+"---\nmachine:\n  kubelet:\n    extraArgs:\n      max-pods: \"60\"\n")
		shared, workers = []string{"global/platform"}, []string{"global/platform", "role/compute"}
		one = append(slices.Clone(workers), "override/gpu")
	}
	if state == "places-order" {
		e.text("dns", "global", yamlDoc("KubeNetworkConfig", "dnsDomain: office.example.test\n"))
		shared = append(shared, "global/dns")
	}
	selects(shared...)
	if state == "places-cards" {
		// A card with a fixed address, one with DHCP, one with a long name and three addresses, and a card with a route that is not a default, which
		// cannot be changed here (ginsys/bronzeward#1731).
		e.text("links", "override", yamlDoc("LinkConfig", "name: eth0\naddresses:\n  - address: 192.0.2.10/24\nroutes:\n  - gateway: 192.0.2.1\n")+"---\n"+
			yamlDoc("DHCPv4Config", "name: eth1\n")+"---\n"+
			yamlDoc("LinkConfig", "name: management-uplink-rack-seven\naddresses:\n  - address: 192.0.2.40/24\n  - address: 192.0.2.41/24\n  - address: 2001:db8::40/64\n")+"---\n"+
			yamlDoc("LinkConfig", "name: eth5\naddresses:\n  - address: 192.0.2.66/26\nroutes:\n  - destination: 192.0.2.128/25\n    gateway: 192.0.2.65\n"))
		selects(append(slices.Clone(shared), "override/links")...)
	}
	// An author may read what cp-1 was imported with, so its page names its own settings (ginsys/bronzeward#1730).
	e.readableBase(e.ibr)
	if state == "places-unread" {
		odd := e.text("legacy", "override", "version: v1alpha1\nmachine:\n  sysctls: {vm.swappiness: \"1\"}\n")
		mustExec(t, e.db, `ALTER TABLE fragment_revision DISABLE TRIGGER USER`)
		mustExec(t, e.db, `UPDATE fragment_revision SET document = $2 WHERE id = $1`, odd, "machine:\n  sysctls: {$patch: replace, vm.swappiness: \"1\"}\n")
	}
	e.joinsWith("cp-2", "controlplane", true, everywhere, shared...)
	e.joinsWith("w-1", "worker", true, twoWorkers, workers...)
	e.joinsWith("w-2", "worker", true, twoWorkers, one...)
	if state == "places-unread" {
		e.joins("w-3", "worker", true, append(slices.Clone(workers), "override/legacy", "site/rack")...)
	} else {
		e.joinsWith("w-3", "worker", true, everywhere, workers...)
	}
	if state == "places-changes" {
		// An author reads every machine's import here, so the page Changes compares each of them (ginsys/bronzeward#1731).
		rows, err := e.db.Query(`SELECT machine, id FROM import_base_revision WHERE machine <> $1`, e.machine)
		if err != nil {
			t.Fatal(err)
		}
		joined := map[string]string{} // the import of each other machine
		for rows.Next() {
			var machine, ibr string
			if err := rows.Scan(&machine, &ibr); err != nil {
				t.Fatal(err)
			}
			joined[machine] = ibr
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
		for machine, ibr := range joined {
			e.readableFor(machine, ibr)
		}
		seedWaiting(t, e)
	}
	return seeded{Cluster: e.cluster, Release: e.rel, Machine: e.machine}, e
}

// seedWaiting writes five changes that wait, of different kinds and places, by two named people, one of them at cp-1
// (ginsys/bronzeward#1731).
func seedWaiting(t *testing.T, e placeEnv) {
	t.Helper()
	person := func(sub, name string) string {
		p := e.principalOf(sub)
		mustExec(t, e.db, `UPDATE principal SET display = $2 WHERE id = $1`, p, name)
		return p
	}
	alex, sam := person("h-author", "Alex Example"), person("h-publisher", "Sam Example")
	for i, c := range []struct{ act, place, machine, document, pointer, text, author string }{
		{"set", "all", "", "", "/machine/kubelet/extraArgs/max-pods", "150", alex},
		{"leave-out", "all", "", "TimeSyncConfig", "/ntp", "", sam},
		{"unset", "controlplane", "", "", "/machine/sysctls/vm.max_map_count", "", alex},
		{"set", "worker", "", "KubeNodeConfig", "/labels/tier", "batch", sam},
		{"set", "machine", e.machine, "", "/machine/sysctls/vm.swappiness", "10", alex},
	} {
		mustExec(t, e.db, `INSERT INTO waiting_change (id, cluster, act, place, machine, document, pointer, text, author, at, revision)
			VALUES ($1, $2, $3, $4, nullif($5, ''), $6, $7, $8, $9, now(), $10)`,
			id.New(id.Change), e.cluster, c.act, c.place, c.machine, c.document, c.pointer, c.text, c.author, i+1)
	}
	mustExec(t, e.db, `UPDATE cluster SET change_counter = 5 WHERE id = $1`, e.cluster)
}

// TestE2ESeedPlacesStates proves what the browser case relies on: the three states of the configuration page.
func TestE2ESeedPlacesStates(t *testing.T) {
	for _, c := range []struct {
		state, place      string
		readable, settled bool
		refused           int
	}{
		{"places-import", "all", true, false, 0},
		{"places", "all", true, true, 0},
		{"places", "worker", true, true, 0},
		{"places-unread", "all", false, false, 1},
		{"places-unread", "controlplane", true, false, 0},
		{"places-order", "all", true, true, 0},
		{"places-changes", "all", true, true, 0},
		{"places-cards", "all", true, true, 0},
		{"places-profiles", "worker", true, true, 0},
	} {
		t.Run(c.state+" "+c.place, func(t *testing.T) {
			_, e := seedPlaces(t, c.state)
			b := e.at(c.place)
			if len(b.WithoutRole) != 0 || b.Readable != c.readable || (len(b.Settings) > 0) != c.settled || len(b.Refused) != c.refused {
				t.Errorf("%+v", b)
			}
			if c.state != "places-cards" {
				return
			}
			// The cards are given only to a caller who reads the machine's own text, as the browser case's author does.
			rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/configuration?cards=true&machine=" + e.machine, token: e.human("h-author")})
			got := map[string]bool{} // a card of the fixture, and whether it can be changed
			for _, card := range decode[struct {
				Cards []configurationCard `json:"cards"`
			}](t, rec, http.StatusOK).Cards {
				got[card.Name] = card.Unchangeable == ""
			}
			want := map[string]bool{"eth0": true, "eth1": true, "management-uplink-rack-seven": true, "eth5": false}
			for name, changeable := range want {
				if is, ok := got[name]; !ok || is != changeable {
					t.Errorf("card %s: given %t, changeable %t, want %t; %s", name, ok, is, changeable, rec.Body)
				}
			}
		})
	}
}

// seedApprovals writes the records of the approvals case (BW_E2E_SEED_APPROVALS=1, ginsys/bronzeward#1509): two clusters, each with
// one machine, and three plans nobody approved, made by the automation identity so any other warden may approve them: one on
// the first cluster and two on the second. Cluster and Machine are the first cluster's, Machine2 the second cluster's machine;
// the plans are read from the plan list.
func seedApprovals(t *testing.T) seeded {
	t.Helper()
	m := newManyEnv(t)
	// The two clusters read apart in the page: the test helpers name both "office".
	mustExec(t, m.a.db, `UPDATE cluster SET name = 'office' WHERE id = $1`, m.a.cluster)
	mustExec(t, m.a.db, `UPDATE cluster SET name = 'lab' WHERE id = $1`, m.b.cluster)
	s := seeded{Cluster: m.a.cluster, Release: m.a.target.rel, Machine: m.a.machine, Machine2: m.b.machine}
	s.Plans.Proposed = m.a.newPlan(t, "k-seed-approvals-a-0123456789")
	m.b.newPlan(t, "k-seed-approvals-b1-0123456789")
	m.b.newPlan(t, "k-seed-approvals-b2-0123456789")
	return s
}

// TestE2ESeedProposalsOffersProposals proves what the browser case relies on: an author reads at least two proposals of the seeded cluster.
func TestE2ESeedProposalsOffersProposals(t *testing.T) {
	s, p := seedProposals(t)
	got := p.proposals()
	if len(got.Proposals) < 2 {
		t.Fatalf("seeded cluster %s offers %d proposals, want at least 2", s.Cluster, len(got.Proposals))
	}
}

// TestE2ESeedRulesTakesARule proves what the browser case relies on: the seeded machine reads worker, and a rule of
// the content its release composes is written.
func TestE2ESeedRulesTakesARule(t *testing.T) {
	s, m := seedRules(t)
	got := decode[machineBody](t, m.do(m.api, call{method: "GET", path: prefix + "/machines/" + s.Machine, token: m.robot}), http.StatusOK)
	if got.Role == nil || *got.Role != "worker" {
		t.Fatalf("seeded machine role %v, want worker", got.Role)
	}
	// The write page reads every revision it offers.
	for _, rev := range m.content {
		kind := "/fragment-revisions/"
		if rev == m.prv {
			kind = "/profile-revisions/"
		}
		if rec := m.do(m.api, call{method: "GET", path: prefix + kind + rev, token: m.robot}); rec.Code != http.StatusOK {
			t.Fatalf("read %s: %d %s", rev, rec.Code, rec.Body)
		}
	}
	r := m.rules.rule("h-approver", map[string]string{"operation": `"apply-config"`, "allWorkers": "",
		"machines": `["` + s.Machine + `"]`, "content": quoted(m.content)})
	if r.State != "active" || r.Cluster != s.Cluster {
		t.Fatalf("rule %+v", r)
	}
}

// TestE2ESeed is the e2e harness's seeding step (ginsys/bronzeward#822): with BW_E2E_SEED_DSN naming
// a migrated database, it writes the seeded records there and their identifiers to BW_E2E_SEED_OUT.
// It skips otherwise.
func TestE2ESeed(t *testing.T) {
	dsn, out := os.Getenv("BW_E2E_SEED_DSN"), os.Getenv("BW_E2E_SEED_OUT")
	if dsn == "" || out == "" {
		t.Skip("BW_E2E_SEED_DSN and BW_E2E_SEED_OUT unset: this is the browser harness's step")
	}
	db, err := database.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	useDatabase(t, db)
	var s seeded
	if os.Getenv("BW_E2E_SEED_RULES") == "1" {
		s, _ = seedRules(t)
	} else if os.Getenv("BW_E2E_SEED_APPROVALS") == "1" {
		s = seedApprovals(t)
	} else if os.Getenv("BW_E2E_SEED_PROPOSALS") == "1" {
		s, _ = seedProposals(t)
	} else if state := os.Getenv("BW_E2E_SEED_PLACES"); state != "" {
		s, _ = seedPlaces(t, state)
	} else {
		ae := seedEnv(t)
		s = seedPlans(t, ae, os.Getenv("BW_E2E_SEED_ATTEMPT") != "none")
		if os.Getenv("BW_E2E_SEED_OBSERVATIONS") == "1" {
			s.Observations = seedObservations(t, ae)
		}
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// shown is what a plan page and an operation page read: the plans' states and approvals, the
// operations and their attempts.
func shown(t *testing.T, db *sql.DB) string {
	t.Helper()
	var s string
	if err := db.QueryRow(`SELECT coalesce(string_agg(x, E'\n' ORDER BY x), '') FROM (
			SELECT row_to_json(s)::text x FROM plan_state s UNION ALL SELECT row_to_json(a)::text FROM approval a
			UNION ALL SELECT row_to_json(o)::text FROM operation o UNION ALL SELECT row_to_json(t)::text FROM attempt t) q`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// The seed is written after the disposable deployment's controller has started, which takes over,
// in any pass, a non-terminal operation whose owner is lapsed (execution-recovery.md §3.4) and
// dispatches any approved plan whose scope is open. This runs that controller's executor and
// drift loops over the database, lets the first pass end, seeds, and then runs many passes more:
// every plan keeps its state, and the operation keeps its owner, its state and its one attempt. A
// controller that moved a seeded record would fail here, on every CI run.
func TestE2ESeedSurvivesARunningController(t *testing.T) { seedSurvives(t, true) }

// The seed with no attempt (BW_E2E_SEED_ATTEMPT=none) has the same proof: its committed operation
// is still its seeded owner's and not unresolved, and no controller pass wrote an attempt for it.
func TestE2ESeedWithoutAttemptSurvivesARunningController(t *testing.T) { seedSurvives(t, false) }

func seedSurvives(t *testing.T, attempt bool) {
	db := migrated(t)
	useDatabase(t, db)
	idle := make(chan struct{}, 1000)
	var execPasses, driftPasses atomic.Int64
	// The controller has no environment of its own: a second one on this database would issue the
	// automation token the seed's environment issues, and the principal's name is unique.
	cfg := testAuth("http://127.0.0.1:1")
	var d deps
	d.exe = &fakeExecutor{}
	life, stop := context.WithCancel(t.Context())
	d.life, d.runs = life, &sync.WaitGroup{}
	d.timers = config.Ingestion{Heartbeat: 10 * time.Millisecond, Lease: 10 * time.Millisecond}
	d.exec = testExecution()
	d.exec.DriftInterval = 10 * time.Millisecond
	d.owner = staging.Owner{ID: "live/1/" + rand.Text(), Epoch: epoch(t, db)}
	// A lease that does not lapse under this test's 10 ms heartbeat: a lapsed controller takes nothing over, and
	// the proof would say nothing.
	a := newAPI(db, auth.NewVerifier(cfg, db, auth.Discover(cfg.OIDC)), cfg, d, options{logf: t.Logf, instanceLease: time.Hour, onDriftIdle: func() { driftPasses.Add(1) }, onExecIdle: func() {
		execPasses.Add(1)
		select {
		case idle <- struct{}{}:
		default:
		}
	}})
	a.startExecutor()
	a.startDrifter()
	t.Cleanup(func() { stop(); d.runs.Wait() })
	waitIdle(t, idle, 1) // the first pass, so the seed is written under a running controller

	ae := seedEnv(t)
	s := seedPlans(t, ae, attempt)
	execFrom, driftFrom := execPasses.Load(), driftPasses.Load() // passes before this point may have read nothing of the seed
	before := shown(t, db)
	if before == "" {
		t.Fatal("nothing seeded")
	}
	for len(idle) > 0 { // passes that ended before the seed was written
		<-idle
	}
	waitIdle(t, idle, 2) // the first signal may be of a pass begun before the drain, the second is not
	for range 30 {
		a.wakeExecutor()
		waitIdle(t, idle, 1)
	}
	// The drift loop's passes: two, because one begun before driftFrom was read ends after it and may have
	// read nothing of the seed (as the executor's first signal above). A wait for the counter, bounded, not
	// a sleep: a loaded runner can starve the loop's ticker for longer than any fixed time.
	for deadline := time.Now().Add(10 * time.Second); driftPasses.Load()-driftFrom < 2 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	execRan, driftRan := execPasses.Load()-execFrom, driftPasses.Load()-driftFrom
	t.Logf("passes after the seed: executor %d, drift %d", execRan, driftRan)
	if execRan < 30 || driftRan < 2 {
		t.Fatalf("only %d executor and %d drift passes ran after the seed: the proof below would say nothing", execRan, driftRan)
	}
	if after := shown(t, db); after != before {
		t.Fatalf("a running controller changed the seeded records:\nbefore\n%s\nafter\n%s", before, after)
	}
	for state, plan := range map[string]string{"proposed": s.Plans.Proposed, "approved": s.Plans.Approved, "committed": s.Plans.Committed,
		"expired": s.Plans.Expired, "cancelled": s.Plans.Cancelled, "revoked": s.Plans.Revoked} {
		got := decode[planBody](t, ae.do(ae.a, call{method: "GET", path: prefix + "/plans/" + plan, token: ae.human("h-viewer")}), http.StatusOK)
		if got.State != state {
			t.Errorf("plan %s reads %s, want %s", plan, got.State, state)
		}
	}
	// The snapshot above was taken after the seed, so a takeover between the two would sit in both:
	// the operation must still be its seeded owner's and not unresolved.
	var owner, state string
	if err := db.QueryRow(`SELECT coalesce(owner, ''), state FROM operation WHERE id = $1`, s.Operation).Scan(&owner, &state); err != nil {
		t.Fatal(err)
	}
	if owner == d.owner.ID || state == "unresolved" {
		t.Errorf("the controller took over the seeded operation: owner %s, state %s", owner, state)
	}
	want := 0
	if attempt {
		want = 1
	}
	if n := count(t, db, `SELECT count(*) FROM attempt WHERE operation = $1`, s.Operation); n != want {
		t.Errorf("the operation has %d attempts, want %d", n, want)
	}
}

// TestE2EDrift is the e2e harness's drift step (ginsys/bronzeward#363): with BW_E2E_DRIFT_DSN naming the
// disposable deployment's database and BW_E2E_DRIFT_MACHINE a machine in it, it opens a drift record on that
// machine as a drift observation's recording transaction does (openDriftOn). The deployment's detector runs
// every 5 minutes and the stand-in nodes' configuration is fixed, so no read of one ever differs from Applied:
// a case that needs a record the server itself binds to a plan opens it here. It skips otherwise.
func TestE2EDrift(t *testing.T) {
	dsn, machine := os.Getenv("BW_E2E_DRIFT_DSN"), os.Getenv("BW_E2E_DRIFT_MACHINE")
	if dsn == "" || machine == "" {
		t.Skip("BW_E2E_DRIFT_DSN and BW_E2E_DRIFT_MACHINE unset: this is the browser harness's step")
	}
	db, err := database.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	openDriftOn(t, db, machine)
}

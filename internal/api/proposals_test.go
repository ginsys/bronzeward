package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/talos"
)

// proposalEnv is a cluster of four machines, two workers and two control planes, Applied from one release of
// generated Talos configurations that repeat settings: one every machine holds, one each role holds, and one
// each machine holds of its own. w1 also selects a cluster-layer fragment of its own that writes the first
// setting differently (ginsys/bronzeward#1385, point 2).
type proposalEnv struct {
	*buildEnv
	ids            map[string]string // w1, w2, c1, c2 -> machine identifier
	bases          map[string]string // machine identifier -> the import base revision it is Applied from
	rel            string
	author, warden string
	requests       atomic.Int64 // provider requests: a publication makes some, a read of proposals none
}

// The settings the fixture adds: sharedKey is every machine's, roleKey is the role's (a sysfs attribute), and
// ownNote is the fragment w1 selects, which writes the shared one differently.
const (
	sharedKey = "vm.max_map_count"
	roleKey   = "kernel.cpu.scaling_governor"
	ownNote   = "machine:\n  sysctls:\n    " + sharedKey + ": \"65530\"\n"
)

var proposalMachines = []struct{ name, role string }{{"w1", "worker"}, {"w2", "worker"}, {"c1", "controlplane"}, {"c2", "controlplane"}}

// proposalText is a generated configuration with three settings added to its machine: an own one, one every
// machine repeats, and one that is the role's. The own value is a sentinel that no answer may show.
func proposalText(t *testing.T, name, role string) string {
	t.Helper()
	text := generatedConfig(t, "1.37.1")
	if strings.Contains(text, "sysctls:") || strings.Contains(text, "sysfs:") || strings.Contains(text, "BW_OWN") {
		t.Fatal("the generated configuration already holds a setting the fixture adds")
	}
	governor := map[string]string{"worker": "performance", "controlplane": "powersave"}[role]
	extra := "    env:\n        BW_OWN: own-" + name + "-sentinel\n    sysctls:\n        " + sharedKey + ": \"262144\"\n    sysfs:\n        " + roleKey + ": " + governor + "\n"
	out := strings.Replace(text, "\nmachine:\n", "\nmachine:\n"+extra, 1)
	if out == text {
		t.Fatal("the generated configuration has no machine mapping")
	}
	return out
}

// importBaseAs is importBase for a machine whose import bases record a role.
func (b *buildEnv) importBaseAs(machine, text, role string) string {
	b.t.Helper()
	ibr := id.New(id.ImportBase)
	src := b.ingested(text)
	b.store(`INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
		baseline_digest_key, configuration_digest, created_at, author, machine_role) VALUES ($1, $2, $3, $4, '\x01', $5, 'transit/baseline-digest:1', $5, now(),
		(SELECT min(id) FROM principal), nullif($6, ''))`,
		"import_base_reference", src, ibr, machine, src.document, src.embedded, make([]byte, 32), role)
	mustExec(b.t, b.db, `DELETE FROM draft_entry WHERE draft = $1 AND machine = $2`, b.draft, machine)
	mustExec(b.t, b.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
		VALUES ($1, $2, 'import-base', $3, $4)`, b.draft, b.cluster, machine, ibr)
	return ibr
}

// assignFragments gives the machine in the draft an assignment that selects the named fragments of one layer.
func (b *buildEnv) assignFragments(machine, layer string, names ...string) {
	b.t.Helper()
	asr := b.assignmentRevision(machine, layer, names...)
	mustExec(b.t, b.db, `UPDATE draft_source_entry SET assignment_revision = $3 WHERE draft = $1 AND kind = 'assignment' AND machine = $2`,
		b.draft, machine, asr)
	b.asr = asr
}

// assignmentRevision stores a revision of the machine's assignment that selects the named fragments of one layer.
func (b *buildEnv) assignmentRevision(machine, layer string, names ...string) string {
	b.t.Helper()
	asr := id.New(id.AssignmentRevision)
	tx, err := b.db.Begin() // a revision's rows are written with it (refuse_late_revision_row)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(b.t, tx, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`,
		asr, b.cluster, machine, b.seed)
	for i, n := range names {
		mustExec(b.t, tx, `INSERT INTO assignment_revision_fragment (revision, layer, position, fragment) VALUES ($1, $2, $3, $4)`, asr, layer, i, n)
	}
	if err := tx.Commit(); err != nil {
		b.t.Fatal(err)
	}
	return asr
}

// readableFor records that ibr was read from the machine itself (readableBase, for any machine).
func (b *buildEnv) readableFor(machine, ibr string) {
	b.t.Helper()
	b.readBy(machine, ibr, b.seed)
}

// readBy records that the principal by imported ibr from the machine itself.
func (d *draftEnv) readBy(machine, ibr, by string) {
	d.t.Helper()
	claim, op := id.New(id.Ingestion), id.New(id.Operation)
	mustExec(d.t, d.db, `INSERT INTO staging_claim (id, mode, state, owner, owner_gen, owner_epoch, lease_until, expires_at,
		principal, idempotency_key, cluster, machine, kind, source, created_at)
		SELECT $1, 'transient', 'held', 'run/1/start', 1, epoch, now() + interval '1 minute', now() + interval '1 hour',
		$4, 'k-' || $1, $2, $3, 'import', 'machine', now() FROM installation_state`, claim, d.cluster, machine, by)
	mustExec(d.t, d.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch, lease_until, last_event,
		draft, draft_revision, ingestion, result, created_by, created_by_kind, created_role, created_at)
		SELECT $1, 'ingest', 'succeeded', epoch, 'run/1/start', 1, epoch, now() + interval '1 minute', 2, $2, 1, $3,
		jsonb_build_object('importBaseRevision', $4::text), $5, 'human', 'warden', now()
		FROM installation_state`, op, d.draft, claim, ibr, by)
}

func newProposalEnv(t *testing.T) *proposalEnv {
	t.Helper()
	b := newBuildEnv(t)
	p := &proposalEnv{buildEnv: b, ids: map[string]string{}, bases: map[string]string{}}
	b.fragment("own-note", "cluster", ownNote)
	b.assignFragments(b.machine, "cluster", "own-note")
	for i, m := range proposalMachines {
		machine := b.machine
		if i > 0 {
			rec := b.do(b.api, machineCall(b.human("h-importer"), "k-machine-"+m.name+"-0123456789", b.cluster,
				fmt.Sprintf("%dc6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c", i+1)))
			machine = decode[machineBody](t, rec, http.StatusCreated).ID
			mustExec(t, b.db, `UPDATE machine SET talos_endpoint = $2 WHERE id = $1`, machine, fmt.Sprintf("10.55.0.2%d:50000", i))
		}
		p.ids[m.name] = machine
		p.bases[machine] = b.importBaseAs(machine, proposalText(t, m.name, m.role), m.role)
	}
	b.ibr = p.bases[b.machine]
	// Every provider request is counted from here: the publication below is the control that the counter sees.
	b.env.keys.kv.before = func(string, string) { p.requests.Add(1) }
	dial := b.a.o.dial
	b.a.o.dial = func(ctx context.Context, key []byte, endpoint string) (talos.Reader, error) {
		p.requests.Add(1)
		return dial(ctx, key, endpoint)
	}
	p.rel, _ = b.published()
	if p.requests.Load() == 0 {
		t.Fatal("control: a publication made no provider request, so the counter sees none")
	}
	for _, machine := range p.ids {
		mustExec(t, b.db, `UPDATE machine_state SET applied_release = $2, applied_digest = (SELECT configuration_digest FROM import_base_revision WHERE id = $3),
			applied_source = 'adoption', baseline_revision = 1 WHERE machine = $1`, machine, p.rel, p.bases[machine])
	}
	p.author, p.warden = b.human("h-author"), b.human("h-approver")
	return p
}

// readable makes the roots of the named machines (all, with none named) readable to an author.
func (p *proposalEnv) readable(names ...string) {
	p.t.Helper()
	if len(names) == 0 {
		for _, m := range proposalMachines {
			names = append(names, m.name)
		}
	}
	for _, n := range names {
		p.readableFor(p.ids[n], p.bases[p.ids[n]])
	}
}

func (p *proposalEnv) all() []string {
	var out []string
	for _, m := range proposalMachines {
		out = append(out, p.ids[m.name])
	}
	return out
}

func (p *proposalEnv) get(token, query string) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do(p.a, call{method: "GET", path: prefix + "/clusters/" + p.cluster + "/proposals" + query, token: token})
}

func (p *proposalEnv) proposals() proposalsBody {
	p.t.Helper()
	rec := p.get(p.author, "")
	if rec.Code != http.StatusOK {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.t.Fatalf("%d %s\nserver log: %s", rec.Code, rec.Body, strings.Join(p.logs, "\n"))
	}
	return decode[proposalsBody](p.t, rec, http.StatusOK)
}

func (b proposalsBody) proposal(name string) *proposalBody {
	for i := range b.Proposals {
		if b.Proposals[i].Name == name {
			return &b.Proposals[i]
		}
	}
	return nil
}

func (b proposalBody) covered() []string {
	var out []string
	for _, c := range b.Covers {
		out = append(out, c.Machine)
	}
	slices.Sort(out)
	return out
}

func sortedIDs(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func (p *proposalEnv) newDraft(key string) (draft, etag string) {
	p.t.Helper()
	rec := p.do(p.api, call{method: "POST", path: prefix + "/drafts", token: p.author, key: key,
		body: `{"cluster":"` + p.cluster + `","title":"share"}`})
	return decode[draftBody](p.t, rec, http.StatusCreated).ID, rec.Header().Get("ETag")
}

func (p *proposalEnv) accept(token, draft, etag, key, fingerprint string, items ...acceptItem) *httptest.ResponseRecorder {
	p.t.Helper()
	b, err := json.Marshal(acceptInput{Fingerprint: fingerprint, Accept: items})
	if err != nil {
		p.t.Fatal(err)
	}
	return p.do(p.a, call{method: "POST", path: prefix + "/drafts/" + draft + "/proposal-acceptances", token: token, key: key, ifMatch: etag, body: string(b)})
}

// pinProfile makes a profile of the cluster's view (its head) with one pin: a revision of the library fragment of the given name.
func (p *proposalEnv) pinProfile(fragment, profile string) {
	p.t.Helper()
	var author string
	if err := p.db.QueryRow(`SELECT id FROM principal ORDER BY id LIMIT 1`).Scan(&author); err != nil {
		p.t.Fatal(err)
	}
	frv, prv := id.New(id.FragmentRevision), id.New(id.ProfileRevision)
	mustExec(p.t, p.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, NULL, $2, 'cluster', 'machine: {}', $3, '[]', now())`, frv, fragment, author)
	tx, err := p.db.Begin() // a revision and its rows are written together
	if err != nil {
		p.t.Fatal(err)
	}
	mustExec(p.t, tx, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, $3, $4, now())`, prv, p.cluster, profile, author)
	mustExec(p.t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision, library) VALUES ($1, $2, 0, $3, true)`,
		prv, p.cluster, frv)
	if err := tx.Commit(); err != nil {
		p.t.Fatal(err)
	}
	// Only a profile of the cluster's view reserves a name: this revision is the profile's head.
	mustExec(p.t, p.db, `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, 'cluster', $3, $4, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, id.New(id.Profile), p.cluster, profile, prv)
}

// selecting makes the head of the machine's assignment a revision that selects the profile, which the machine's
// Applied release does not record. The returned function puts the head back.
func (p *proposalEnv) selecting(machine, profile string) (restore func()) {
	p.t.Helper()
	asr := id.New(id.AssignmentRevision)
	tx, err := p.db.Begin()
	if err != nil {
		p.t.Fatal(err)
	}
	mustExec(p.t, tx, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`, asr, p.cluster, machine, p.seed)
	mustExec(p.t, tx, `INSERT INTO assignment_revision_profile (revision, position, profile) VALUES ($1, 0, $2)`, asr, profile)
	if err := tx.Commit(); err != nil {
		p.t.Fatal(err)
	}
	var head sql.NullString
	if err := p.db.QueryRow(`SELECT head_revision_id FROM assignment WHERE machine = $1`, machine).Scan(&head); err != nil {
		p.t.Fatal(err)
	}
	move := func(to any) {
		mustExec(p.t, p.db, `UPDATE assignment SET head_revision = head_revision + 1, head_revision_id = $2 WHERE machine = $1`, machine, to)
	}
	move(asr)
	return func() { move(head) }
}

// everything is the three default proposals,the control planes' under a name of the person's own.
func (p *proposalEnv) everything() []acceptItem {
	return []acceptItem{
		{Proposal: "shared-settings", Name: "shared-settings", Machines: p.all()},
		{Proposal: "worker-settings", Name: "worker-settings", Machines: []string{p.ids["w1"], p.ids["w2"]}},
		{Proposal: "controlplane-settings", Name: "cp-shared", Machines: []string{p.ids["c1"], p.ids["c2"]}},
	}
}

// refusedWith checks a problem answer: its status, code and, where given, its rule.
func refusedWith(t *testing.T, rec *httptest.ResponseRecorder, status int, code, rule string) map[string]any {
	t.Helper()
	got, doc := problem(t, rec)
	if rec.Code != status || got != code || (rule != "" && doc["rule"] != rule) {
		t.Fatalf("%d %s rule %v; want %d %s rule %s: %s", rec.Code, got, doc["rule"], status, code, rule, rec.Body)
	}
	return doc
}

// PA §3.2.4, compilation.md §6.3: what the cluster's machines repeat, as proposals with the verdict of each
// machine; the answer is read only, shows nothing the author may not read, opens no key and reads no node.
func TestProposalsRead(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	before, requests := p.dump(), p.requests.Load()
	rec := p.get(p.author, "")
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control %q", rec.Header().Get("Cache-Control"))
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s\nserver log: %s", rec.Code, rec.Body, strings.Join(p.logs, "\n"))
	}
	got := decode[proposalsBody](t, rec, http.StatusOK)
	if got.Cluster != p.cluster || len(got.Fingerprint) != 64 || len(got.LeftOut) != 0 || len(got.NotOffered) != 0 {
		t.Fatalf("answer %s", rec.Body)
	}
	var names []string
	for _, pr := range got.Proposals {
		names = append(names, pr.Name)
	}
	if !slices.Equal(names, []string{"shared-settings", "controlplane-settings", "worker-settings"}) {
		t.Fatalf("proposals %v", names)
	}
	all, cp, workers := got.proposal("shared-settings"), got.proposal("controlplane-settings"), got.proposal("worker-settings")
	if all.Layer != "cluster" || all.Role != nil || cp.Layer != "role" || *cp.Role != "controlplane" || *workers.Role != "worker" {
		t.Fatalf("layers and roles: %s", rec.Body)
	}
	// Every machine is covered, w1 included: it selects a fragment of its own in the layer that writes the setting
	// differently, and the proposal is the first among its own, so its value stays the last word (point 2).
	if !slices.Equal(all.covered(), sortedIDs(p.all())) || !slices.Equal(cp.covered(), sortedIDs([]string{p.ids["c1"], p.ids["c2"]})) ||
		!slices.Equal(workers.covered(), sortedIDs([]string{p.ids["w1"], p.ids["w2"]})) {
		t.Fatalf("covers: %s", rec.Body)
	}
	for _, pr := range got.Proposals {
		if len(pr.LeftOut) != 0 {
			t.Errorf("%s leaves out %+v", pr.Name, pr.LeftOut)
		}
		for _, c := range pr.Covers {
			if c.Verdict != "same" {
				t.Errorf("%s: %+v", pr.Name, c)
			}
		}
	}
	if !strings.Contains(all.Document, sharedKey) || !strings.Contains(workers.Document, "performance") ||
		!strings.Contains(cp.Document, "powersave") {
		t.Fatalf("documents:\n%s\n%s\n%s", all.Document, workers.Document, cp.Document)
	}
	// What never moves: what a machine holds of its own, and every reference.
	if strings.Contains(rec.Body.String(), "-sentinel") || strings.Contains(rec.Body.String(), "bwref") {
		t.Fatalf("an own setting or a reference is shown: %s", rec.Body)
	}
	if again := decode[proposalsBody](t, p.get(p.author, ""), http.StatusOK); again.Fingerprint != got.Fingerprint {
		t.Fatalf("the fingerprint moved with nothing: %s then %s", got.Fingerprint, again.Fingerprint)
	}
	if after := p.dump(); !reflect.DeepEqual(after, before) {
		t.Fatalf("a read wrote: %v, was %v", after, before)
	}
	if n := p.requests.Load(); n != requests {
		t.Fatalf("the read made %d provider requests", n-requests)
	}
	// Who may read it: a person of the author's role, never a viewer or an automation identity.
	refusedWith(t, p.get(p.human("h-viewer"), ""), http.StatusForbidden, "forbidden", "")
	refusedWith(t, p.get(p.robot, ""), http.StatusForbidden, "forbidden", "")
	refusedWith(t, p.get("", ""), http.StatusUnauthorized, "unauthenticated", "")
	refusedWith(t, p.get(p.author, "?x=1"), http.StatusBadRequest, "invalid-request", "")
	rec = p.do(p.a, call{method: "GET", path: prefix + "/clusters/" + id.New(id.Cluster) + "/proposals", token: p.author})
	refusedWith(t, rec, http.StatusNotFound, "not-found", "")
}

// §3.2.4 "who learns it": a root the caller may not read puts its machine in no group, with the reason
// not-readable, and the answer shows nothing of that root; the other reasons are read from stored inputs.
func TestProposalsLeftOutReasons(t *testing.T) {
	p := newProposalEnv(t)
	p.readable("w1", "w2", "c1") // c2's root is read by no one
	got := p.proposals()
	raw, _ := json.Marshal(got)
	if !reflect.DeepEqual(got.LeftOut, []leftOutBody{{Machine: p.ids["c2"], Reason: "not-readable"}}) || strings.Contains(string(raw), "-sentinel") {
		t.Fatalf("not readable: %s", raw)
	}
	if len(got.NotOffered) != 1 || got.NotOffered[0].Name != "controlplane-settings" || got.NotOffered[0].Why != "one-machine" ||
		!slices.Equal(got.proposal("shared-settings").covered(), sortedIDs([]string{p.ids["w1"], p.ids["w2"], p.ids["c1"]})) {
		t.Fatalf("what is left: %s", raw)
	}
	first := got.Fingerprint
	p.readable("c2")
	if got = p.proposals(); len(got.LeftOut) != 0 || got.Fingerprint == first {
		t.Fatalf("readable again: fingerprint %s then %s, left out %+v", first, got.Fingerprint, got.LeftOut)
	}
	// A machine in recovery mode, and one with no Applied release.
	mustExec(t, p.db, `UPDATE machine SET scope_state = 'pre-restore-unaccounted' WHERE id = $1`, p.ids["w2"])
	rec := p.do(p.api, machineCall(p.human("h-importer"), "k-machine-fresh-0123456789", p.cluster, "9c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c"))
	fresh := decode[machineBody](t, rec, http.StatusCreated).ID
	after := p.proposals()
	want := []leftOutBody{{Machine: fresh, Reason: "no-applied"}, {Machine: p.ids["w2"], Reason: "recovery-mode-active"}}
	slices.SortFunc(want, func(a, b leftOutBody) int { return strings.Compare(a.Machine, b.Machine) })
	if !reflect.DeepEqual(after.LeftOut, want) || after.Fingerprint == got.Fingerprint {
		t.Fatalf("recovery mode and no Applied: %+v", after.LeftOut)
	}
}

// §3.2.4 "release-waits": a machine whose Desired release is not its Applied one is in no group.
func TestProposalsReleaseWaits(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	before := p.proposals()
	next := p.republish("k-proposal-waits-0001", func() {
		p.fragment("own-note", "cluster", ownNote)
	})
	// A publication sets the Desired release of every machine of the cluster; only w2's waits here.
	mustExec(t, p.db, `UPDATE machine_state SET desired = applied_release WHERE machine IN (SELECT id FROM machine WHERE cluster = $1)`, p.cluster)
	mustExec(t, p.db, `UPDATE machine_state SET desired = $2 WHERE machine = $1`, p.ids["w2"], next)
	got := p.proposals()
	if !reflect.DeepEqual(got.LeftOut, []leftOutBody{{Machine: p.ids["w2"], Reason: "release-waits"}}) || got.Fingerprint == before.Fingerprint {
		t.Fatalf("a waiting release: %+v", got.LeftOut)
	}
}

// §3.2.4 "Fingerprint and deadlines": the groups and the fingerprint are of stored inputs, so a verdict that
// cannot be made in time changes neither; reads that outlast the deadline are an error that stored nothing.
func TestProposalsDeadlines(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	whole := p.proposals()
	before := p.dump()
	p.a.o.proposalsFor = 3 * time.Second
	p.a.o.afterProposalReads = func() { time.Sleep(3500 * time.Millisecond) }
	late := decode[proposalsBody](t, p.get(p.author, ""), http.StatusOK)
	if late.Fingerprint != whole.Fingerprint || len(late.Proposals) != 0 {
		t.Fatalf("a deadline passed after the reads: %+v", late)
	}
	var left []leftOutBody
	for _, n := range late.NotOffered {
		left = append(left, n.LeftOut...)
	}
	if len(left) != 2*len(proposalMachines) { // each machine in the group of all and in its role's
		t.Fatalf("%d left out: %+v", len(left), late.NotOffered)
	}
	for _, l := range left {
		if l.Verdict != "cannot-decide" || l.Reason != "not-composed" {
			t.Errorf("a verdict made after the deadline: %+v", l)
		}
	}
	if len(late.NotOffered) != 3 {
		t.Fatalf("not offered: %+v", late.NotOffered)
	}
	p.a.o.afterProposalReads = nil
	p.a.o.proposalsFor = time.Nanosecond
	rec := p.get(p.author, "")
	refusedWith(t, rec, http.StatusServiceUnavailable, "dependency-unavailable", "deadline")
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control %q", rec.Header().Get("Cache-Control"))
	}
	if after := p.dump(); !reflect.DeepEqual(after, before) {
		t.Fatalf("a deadline wrote: %v, was %v", after, before)
	}
}

// A refusal the read made is its answer, however late it was made: only an error that came from the deadline is
// the 503 that says nothing was read in time.
func TestProposalsKeepARefusalPastTheDeadline(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	p.a.o.proposalsFor = 200 * time.Millisecond
	p.a.o.inProposalRead = func() { time.Sleep(400 * time.Millisecond) }
	refusedWith(t, p.get(p.author, "?x=1"), http.StatusBadRequest, "invalid-request", "")
	// A read with no refusal to keep is the deadline's, whatever the same sleep did to it.
	refusedWith(t, p.get(p.author, ""), http.StatusServiceUnavailable, "dependency-unavailable", "deadline")
	// And with no sleep both are what they are.
	p.a.o.inProposalRead = nil
	p.a.o.proposalsFor = 0
	refusedWith(t, p.get(p.author, "?x=1"), http.StatusBadRequest, "invalid-request", "")
	if rec := p.get(p.author, ""); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// §3.2.4 acceptance: the choice becomes draft entries, derived again from what the caller reads now. Each
// entry is what a person would have written: a fragment under the chosen name in its layer, one thinned base
// of each machine, and its assignment with the new fragments first in their layers and its own kept.
func TestProposalAcceptance(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	draft, etag := p.newDraft("k-proposal-draft-0123456789")
	fp := p.proposals().Fingerprint
	rec := p.accept(p.warden, draft, etag, "k-proposal-accept-0123456789", fp, p.everything()...)
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") == "" || rec.Header().Get("ETag") == etag {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	answer := decode[struct {
		Draft   string
		Entries []map[string]any
	}](t, rec, http.StatusOK)
	var kinds []string
	for _, e := range answer.Entries {
		kinds = append(kinds, fmt.Sprint(e["kind"]))
		if _, ok := e["document"]; ok {
			t.Errorf("an entry holds a document: %v", e)
		}
	}
	want := slices.Concat(slices.Repeat([]string{"import-base"}, 4), slices.Repeat([]string{"fragment"}, 3), slices.Repeat([]string{"assignment"}, 4))
	if answer.Draft != draft || !slices.Equal(kinds, want) {
		t.Fatalf("entries %v: %s", kinds, rec.Body)
	}
	for _, text := range []string{sharedKey, roleKey} {
		if strings.Contains(rec.Body.String(), text) {
			t.Fatalf("the answer holds %s: %s", text, rec.Body)
		}
	}
	// The fragments: each in its layer, the text the proposal showed.
	for name, layer := range map[string]string{"shared-settings": "cluster", "worker-settings": "role", "cp-shared": "role"} {
		var doc string
		if err := p.db.QueryRow(`SELECT r.document FROM draft_source_entry e JOIN fragment_revision r ON r.id = e.fragment_revision
			WHERE e.draft = $1 AND e.kind = 'fragment' AND e.name = $2 AND r.layer = $3 AND r.cluster = $4`, draft, name, layer, p.cluster).Scan(&doc); err != nil {
			t.Fatalf("fragment %s: %v", name, err)
		}
		if !strings.Contains(doc, sharedKey) && !strings.Contains(doc, roleKey) {
			t.Errorf("fragment %s:\n%s", name, doc)
		}
	}
	// A thinned base for each machine: its Applied one as parent, less what moved, with its own and its role kept.
	for _, m := range proposalMachines {
		var doc, parent, role string
		var refs, parentRefs int
		if err := p.db.QueryRow(`SELECT i.document, coalesce(i.parent, ''), coalesce(i.machine_role, ''),
				(SELECT count(*) FROM import_base_reference r WHERE r.revision = i.id),
				(SELECT count(*) FROM import_base_reference r WHERE r.revision = i.parent)
			FROM draft_entry e JOIN import_base_revision i ON i.id = e.import_base_revision WHERE e.draft = $1 AND e.machine = $2`,
			draft, p.ids[m.name]).Scan(&doc, &parent, &role, &refs, &parentRefs); err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		if parent != p.bases[p.ids[m.name]] || role != m.role || refs != parentRefs || refs == 0 ||
			strings.Contains(doc, sharedKey) || strings.Contains(doc, roleKey) || !strings.Contains(doc, "own-"+m.name+"-sentinel") {
			t.Errorf("%s: parent %s role %s references %d of %d:\n%s", m.name, parent, role, refs, parentRefs, doc)
		}
	}
	selected := func(machine string) map[string][]string {
		rows, err := p.db.Query(`SELECT f.layer, f.fragment FROM draft_source_entry e JOIN assignment_revision_fragment f ON f.revision = e.assignment_revision
			WHERE e.draft = $1 AND e.kind = 'assignment' AND e.machine = $2 ORDER BY f.layer, f.position`, draft, machine)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string][]string{}
		for rows.Next() {
			var layer, name string
			if err := rows.Scan(&layer, &name); err != nil {
				t.Fatal(err)
			}
			out[layer] = append(out[layer], name)
		}
		return out
	}
	for machine, want := range map[string]map[string][]string{
		p.ids["w1"]: {"cluster": {"shared-settings", "own-note"}, "role": {"worker-settings"}},
		p.ids["w2"]: {"cluster": {"shared-settings"}, "role": {"worker-settings"}},
		p.ids["c1"]: {"cluster": {"shared-settings"}, "role": {"cp-shared"}},
	} {
		if got := selected(machine); !reflect.DeepEqual(got, want) {
			t.Errorf("selections of %s: %v, want %v", machine, got, want)
		}
	}
	// The act names what was written, and no text of a fragment is kept in the act, the record or the log.
	var subjects string
	if err := p.db.QueryRow(`SELECT array_to_string(subjects, ',') FROM act WHERE action = 'draft.proposal.accept' AND idempotency_key = $1`,
		"k-proposal-accept-0123456789").Scan(&subjects); err != nil {
		t.Fatal(err)
	}
	for _, s := range slices.Concat([]string{"shared-settings", "worker-settings", "cp-shared"}, p.all()) {
		if !strings.Contains(subjects, s) {
			t.Errorf("the act's subjects lack %s: %s", s, subjects)
		}
	}
	var kept string
	if err := p.db.QueryRow(`SELECT coalesce(string_agg(convert_from(body, 'UTF8'), ''), '') FROM idempotency_record WHERE key = $1`,
		"k-proposal-accept-0123456789").Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept == "" || strings.Contains(kept, sharedKey) || p.logged(sharedKey) || p.logged(roleKey) {
		t.Fatalf("what is kept (%d bytes) or logged holds text", len(kept))
	}
	// A replay answers the same and writes nothing; a second acceptance into the same draft is refused.
	state := p.dump()
	again := p.accept(p.warden, draft, etag, "k-proposal-accept-0123456789", fp, p.everything()...)
	if again.Code != http.StatusOK || again.Body.String() != rec.Body.String() || !reflect.DeepEqual(p.dump(), state) {
		t.Fatalf("replay %d %s", again.Code, again.Body)
	}
	refusedWith(t, p.accept(p.warden, draft, rec.Header().Get("ETag"), "k-proposal-accept-second-1", fp, p.everything()[:1]...),
		http.StatusConflict, "conflict", "draft-not-clean")
}

// §3.2.4 acceptance refusals: every one stores nothing.
func TestProposalAcceptanceRefusals(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	draft, etag := p.newDraft("k-proposal-draft-0123456789")
	fp := p.proposals().Fingerprint
	one := []acceptItem{{Proposal: "shared-settings", Name: "shared-settings", Machines: p.all()}}
	before := p.rows()
	try := func(name string, status int, code, rule string, token, key, fingerprint string, items ...acceptItem) map[string]any {
		t.Helper()
		doc := refusedWith(t, p.accept(token, draft, etag, key, fingerprint, items...), status, code, rule)
		if after := p.rows(); !reflect.DeepEqual(after, before) {
			var changed []string
			for table := range after {
				if after[table] != before[table] {
					changed = append(changed, table)
				}
			}
			t.Fatalf("%s wrote to %v", name, changed)
		}
		return doc
	}
	flipped := "0" + fp[1:]
	if fp[0] == '0' {
		flipped = "1" + fp[1:]
	}
	// What the proposals were made from moved: the fingerprint, then a machine's own state.
	doc := try("another fingerprint", http.StatusConflict, "stale-input", "", p.warden, "k-proposal-stale-0000001", flipped, one...)
	if doc["cluster"] != p.cluster {
		t.Errorf("the refusal does not name the cluster: %v", doc)
	}
	mustExec(t, p.db, `UPDATE machine SET scope_state = 'pre-restore-unaccounted' WHERE id = $1`, p.ids["c2"])
	before = p.rows() // the machine's own change is the test's, not the refusal's
	try("a machine moved", http.StatusConflict, "stale-input", "", p.warden, "k-proposal-stale-0000002", fp, one...)
	mustExec(t, p.db, `UPDATE machine SET scope_state = (SELECT scope_state FROM machine WHERE id = $2) WHERE id = $1`, p.ids["c2"], p.ids["c1"])
	// An assignment written since the Applied release: the fragment's position was judged against another one.
	asr := p.assignmentRevision(p.ids["w1"], "cluster", "own-note", "later-note")
	var head string
	if err := p.db.QueryRow(`SELECT head_revision_id FROM assignment WHERE machine = $1`, p.ids["w1"]).Scan(&head); err != nil {
		t.Fatal(err)
	}
	mustExec(t, p.db, `UPDATE assignment SET head_revision = head_revision + 1, head_revision_id = $2 WHERE machine = $1`, p.ids["w1"], asr)
	before = p.rows()
	try("an assignment written since", http.StatusConflict, "stale-input", "", p.warden, "k-proposal-stale-0000003", fp, one...)
	mustExec(t, p.db, `UPDATE assignment SET head_revision = head_revision + 1, head_revision_id = $2 WHERE machine = $1`, p.ids["w1"], head)
	before = p.rows()
	// The body: a proposal that is not one, twice, a name twice or badly formed, a machine alone or not a machine.
	for _, c := range []struct {
		name, rule, path string
		items            []acceptItem
	}{
		{"an unknown proposal", "proposal", "accept[0].proposal", []acceptItem{{Proposal: "other-settings", Name: "x-name", Machines: p.all()}}},
		{"a proposal twice", "proposal", "accept[1].proposal", []acceptItem{one[0], {Proposal: "shared-settings", Name: "another", Machines: p.all()}}},
		{"a name twice", "name", "accept[1].name", []acceptItem{one[0], {Proposal: "worker-settings", Name: "shared-settings", Machines: p.all()[:2]}}},
		{"a bad name", "name", "accept[0].name", []acceptItem{{Proposal: "shared-settings", Name: "Bad_Name", Machines: p.all()}}},
		{"one machine", "machines", "accept[0].machines", []acceptItem{{Proposal: "shared-settings", Name: "x-name", Machines: p.all()[:1]}}},
		{"a machine twice", "machines", "accept[0].machines", []acceptItem{{Proposal: "shared-settings", Name: "x-name", Machines: []string{p.all()[0], p.all()[0]}}}},
		{"not a machine", "machines", "accept[0].machines", []acceptItem{{Proposal: "shared-settings", Name: "x-name", Machines: []string{p.all()[0], "mch_nope"}}}},
		{"a machine of another group", "machines", "accept[0].machines", []acceptItem{{Proposal: "worker-settings", Name: "x-name", Machines: []string{p.ids["w1"], p.ids["c1"]}}}},
	} {
		doc := try(c.name, http.StatusUnprocessableEntity, "validation-failed", c.rule, p.warden, "k-proposal-body-"+strings.ReplaceAll(c.name, " ", "-"), fp, c.items...)
		if doc["path"] != c.path {
			t.Errorf("%s: path %v, want %s", c.name, doc["path"], c.path)
		}
	}
	refusedWith(t, p.accept(p.warden, draft, etag, "k-proposal-none-0000001", fp), http.StatusBadRequest, "invalid-request", "")
	refusedWith(t, p.accept(p.warden, draft, etag, "k-proposal-badfp-0000001", "XYZ", one...), http.StatusBadRequest, "invalid-request", "")
	// A name the cluster's view already has, on the second proposal: nothing of the first is kept.
	try("a name taken", http.StatusConflict, "conflict", "name-taken", p.warden, "k-proposal-taken-0000001", fp,
		one[0], acceptItem{Proposal: "worker-settings", Name: "network", Machines: []string{p.ids["w1"], p.ids["w2"]}})
	// A name a profile of the cluster pins to a revision of the library: a fragment of the name would make the
	// release compose two revisions of it, which publication refuses.
	p.pinProfile("pinned-x", "pins-x")
	// A profile that no machine selects composes nothing, so it reserves no name (TestProposalAcceptanceIgnoresAProfileNoMachineSelects).
	// One machine the acceptance does not name selects it: the release would compose two revisions of the name.
	restore := p.selecting(p.ids["w1"], "pins-x")
	before = p.rows()
	try("a name a selected profile pins", http.StatusConflict, "conflict", "name-taken", p.warden, "k-proposal-pinned-000001", fp,
		acceptItem{Proposal: "controlplane-settings", Name: "pinned-x", Machines: []string{p.ids["c1"], p.ids["c2"]}})
	restore()
	before = p.rows()
	// A draft that holds an entry.
	other, otherETag := p.newDraft("k-proposal-draft-0000000002")
	mustExec(t, p.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision) VALUES ($1, $2, 'import-base', $3, $4)`,
		other, p.cluster, p.ids["w1"], p.bases[p.ids["w1"]])
	held := p.rows()
	refusedWith(t, p.accept(p.warden, other, otherETag, "k-proposal-held-00000001", fp, one...), http.StatusConflict, "conflict", "draft-not-clean")
	if after := p.rows(); !reflect.DeepEqual(after, held) {
		t.Fatalf("a draft that holds an entry was written: %v, was %v", after, held)
	}
	// Who, and how: a warden, with If-Match, on a draft that exists.
	refusedWith(t, p.accept(p.author, draft, etag, "k-proposal-role-00000001", fp, one...), http.StatusForbidden, "forbidden", "")
	refusedWith(t, p.accept(p.warden, draft, "", "k-proposal-noif-00000001", fp, one...), http.StatusPreconditionRequired, "precondition-required", "")
	refusedWith(t, p.accept(p.warden, draft, `"stale"`, "k-proposal-oldif-0000001", fp, one...), http.StatusPreconditionFailed, "precondition-failed", "")
	refusedWith(t, p.accept(p.warden, id.New(id.Draft), etag, "k-proposal-nodraft-00001", fp, one...), http.StatusNotFound, "not-found", "")
	// A deadline: nothing is stored.
	p.a.o.proposalsFor = time.Nanosecond
	refusedWith(t, p.accept(p.warden, draft, etag, "k-proposal-late-00000001", fp, one...), http.StatusServiceUnavailable, "dependency-unavailable", "deadline")
	if after := p.rows(); !reflect.DeepEqual(after, held) {
		t.Fatalf("a deadline wrote: %v, was %v", after, held)
	}
}

// A profile revision that is no profile's head, and that no adoption holds, reserves no name: it is no part of the
// cluster's view, so the refusal of a pinned name does not reach it.
func TestProposalAcceptanceIgnoresAPinOfNoCurrentProfile(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	draft, etag := p.newDraft("k-proposal-hist-draft-0001")
	fp := p.proposals().Fingerprint
	var author string
	if err := p.db.QueryRow(`SELECT id FROM principal ORDER BY id LIMIT 1`).Scan(&author); err != nil {
		t.Fatal(err)
	}
	frv, prv := id.New(id.FragmentRevision), id.New(id.ProfileRevision)
	mustExec(t, p.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, NULL, 'pinned-x', 'cluster', 'machine: {}', $2, '[]', now())`, frv, author)
	tx, err := p.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, tx, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, 'old-pins', $3, now())`, prv, p.cluster, author)
	mustExec(t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision, library) VALUES ($1, $2, 0, $3, true)`,
		prv, p.cluster, frv)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	rec := p.accept(p.warden, draft, etag, "k-proposal-hist-0000000001", fp, acceptItem{Proposal: "shared-settings", Name: "pinned-x", Machines: p.all()})
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// A profile of the cluster's view that no machine selects composes nothing, as publication's pin check reads it
// (a release composes only what its machines select), so its pin reserves no name.
func TestProposalAcceptanceIgnoresAProfileNoMachineSelects(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	draft, etag := p.newDraft("k-proposal-unsel-draft-001")
	fp := p.proposals().Fingerprint
	p.pinProfile("pinned-y", "pins-y")
	rec := p.accept(p.warden, draft, etag, "k-proposal-unsel-00000001", fp, acceptItem{Proposal: "shared-settings", Name: "pinned-y", Machines: p.all()})
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// A fragment of the chosen name published after the name was found free is not a base the new entry takes: the
// entry records the absence the check found, so publishing the draft is refused as stale and never overwrites it.
func TestProposalAcceptanceKeepsTheAbsenceItChecked(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	draft, etag := p.newDraft("k-proposal-race-draft-0001")
	fp := p.proposals().Fingerprint
	var author string
	if err := p.db.QueryRow(`SELECT id FROM principal ORDER BY id LIMIT 1`).Scan(&author); err != nil {
		t.Fatal(err)
	}
	p.a.o.afterNameChecks = func() {
		frv := id.New(id.FragmentRevision)
		mustExec(t, p.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
			VALUES ($1, $2, 'race-name', 'cluster', 'machine: {}', $3, '[]', now())`, frv, p.cluster, author)
		mustExec(t, p.db, `INSERT INTO fragment (id, cluster, scope, name, layer, head_revision_id, head_revision, etag_token, created_at)
			VALUES ($1, $2, 'cluster', 'race-name', 'cluster', $3, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, id.New(id.Fragment), p.cluster, frv)
	}
	rec := p.accept(p.warden, draft, etag, "k-proposal-race-0000000001", fp, acceptItem{Proposal: "shared-settings", Name: "race-name", Machines: p.all()})
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var base sql.NullInt64
	if err := p.db.QueryRow(`SELECT base FROM draft_source_entry WHERE draft = $1 AND kind = 'fragment' AND name = 'race-name'`, draft).Scan(&base); err != nil {
		t.Fatal(err)
	}
	if base.Valid {
		t.Errorf("the entry takes the base %d from a head published since the name was checked", base.Int64)
	}
}

// PA §5 rule 5: an acceptance stores several source revisions and takes their number locks in name order, so
// two that accept the same names in opposite orders cannot each hold the one the other waits for. A
// transaction here holds the second name's lock; the waiting acceptance already holds the first name's.
func TestProposalAcceptanceTakesNameLocksInNameOrder(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	fp := p.proposals().Fingerprint
	items := p.everything()[:2]
	const key = `(1651995254, hashtext('fragment/' || $1 || '/' || $2))`
	// Each proposal takes each name, in each request order: no order of the proposals alone passes all four.
	var orders [][]acceptItem
	for _, names := range [][2]string{{"lock-b", "lock-a"}, {"lock-a", "lock-b"}} {
		items[0].Name, items[1].Name = names[0], names[1]
		orders = append(orders, []acceptItem{items[0], items[1]}, []acceptItem{items[1], items[0]})
	}
	for _, order := range orders {
		draft, etag := p.newDraft(p.key())
		holder, err := p.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = holder.Rollback() }()
		var pid int
		if err := holder.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid); err != nil {
			t.Fatal(err)
		}
		if _, err := holder.Exec(`SELECT pg_advisory_xact_lock`+key, p.cluster, "lock-b"); err != nil {
			t.Fatal(err)
		}
		answered := make(chan *httptest.ResponseRecorder, 1)
		idem := p.key()
		go func() { answered <- p.accept(p.warden, draft, etag, idem, fp, order...) }()
		waitBlockedBy(t, p.db, pid)
		var free bool
		if err := holder.QueryRow(`SELECT pg_try_advisory_xact_lock`+key, p.cluster, "lock-a").Scan(&free); err != nil {
			t.Fatal(err)
		}
		if free {
			t.Errorf("an acceptance naming %s first waits for lock-b without holding lock-a", order[0].Name)
		}
		if err := holder.Rollback(); err != nil {
			t.Fatal(err)
		}
		if rec := <-answered; rec.Code != http.StatusOK {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	}
}

// rows is every row of every table but the idempotency records, which keep a refusal's answer for its replay,
// and the principals, which a person's first request records.
func (p *proposalEnv) rows() map[string]string {
	p.t.Helper()
	d := p.dump()
	delete(d, "idempotency_record")
	delete(d, "principal")
	return d
}

// equivalenceOf is the check of one release against the machine's Applied one.
func (p *proposalEnv) equivalenceOf(machine, release string) equivalenceBody {
	p.t.Helper()
	rec := p.do(p.a, call{method: "POST", token: p.author, path: prefix + "/releases/" + release + "/machines/" + machine + "/equivalence-checks"})
	return decode[equivalenceBody](p.t, rec, http.StatusOK)
}

// The projection and the check agree (§16): the draft an acceptance makes is published as it is, and the
// check finds each machine's release equivalent to the one it is Applied from.
func TestProposalAcceptanceIsEquivalent(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	draft, etag := p.newDraft("k-proposal-publish-00001")
	rec := p.accept(p.warden, draft, etag, "k-proposal-accept-publish1", p.proposals().Fingerprint, p.everything()...)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// Publish the draft as it stands (republish's steps, with the accepted draft in place of its own).
	var revision int
	if err := p.db.QueryRow(`SELECT revision FROM draft WHERE id = $1`, draft).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	op := id.New(id.Operation)
	mustExec(t, p.db, `INSERT INTO operation (id, kind, state, owner, owner_gen, owner_epoch, lease_until, draft, draft_revision,
		created_by, created_by_kind, created_role, epoch, created_at)
		VALUES ($1, 'publish', 'running', $2, 1, $3, now() + interval '1 minute', $4, $5, $6, 'human', 'publisher', $3, now())`,
		op, p.owner.ID, p.owner.Epoch, draft, revision, p.seed)
	p.draft = draft
	p.job = publishJob{op: op, draft: draft, cluster: p.cluster, draftRev: revision, gen: 1}
	u, ref := p.build()
	if ref != nil {
		t.Fatal(ref, ref.extra)
	}
	p.unit = u
	rel, ref := p.commit()
	if ref != nil {
		t.Fatal(ref, ref.extra)
	}
	for _, m := range proposalMachines {
		if got := p.equivalenceOf(p.ids[m.name], rel); got.Verdict != "same" {
			t.Errorf("%s: %+v", m.name, got)
		}
	}
}

// A cluster whose releases another library version made gets proposals and can accept them (compilation choice §16.55,
// ginsys/bronzeward#1212); a machine this library does not compose is left out, never an error.
func TestProposalsAcrossLibraryVersions(t *testing.T) {
	p := newProposalEnv(t)
	p.readable()
	own := p.proposals()
	_, checksum, err := compile.Machinery()
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, p.db, `ALTER TABLE release DISABLE TRIGGER immutable_rows`)
	var got proposalsBody
	other := `machinery_checksum = 'h1:' || repeat('A', 43) || '='`
	// The checksum alone, the version alone, and both, which the acceptance below then has.
	for _, set := range []string{other, `machinery_version = 'v1.14.1', machinery_checksum = '` + checksum + `'`, other} {
		mustExec(t, p.db, `UPDATE release SET `+set+` WHERE id = $1`, p.rel)
		if got = p.proposals(); len(got.Proposals) != 3 || !reflect.DeepEqual(got, own) {
			t.Fatalf("%s changes the answer: %d proposals, was %d; not offered %+v", set, len(got.Proposals), len(own.Proposals), got.NotOffered)
		}
	}
	draft, etag := p.newDraft("k-proposal-library-000001")
	if rec := p.accept(p.warden, draft, etag, "k-proposal-library-accept1", got.Fingerprint, p.everything()...); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}

	// leftOut holds every group to the machines it leaves out, each with the reason.
	leftOut := func(what string, want map[string][]string) {
		t.Helper()
		now := p.proposals()
		if now.Fingerprint != own.Fingerprint {
			t.Errorf("%s: the fingerprint moved", what)
		}
		groups := map[string][]leftOutBody{}
		for _, pr := range now.Proposals {
			groups[pr.Name] = pr.LeftOut
		}
		for _, n := range now.NotOffered {
			groups[n.Name] = n.LeftOut
		}
		for group, left := range groups {
			var got, names []string
			for _, l := range left {
				got = append(got, l.Machine)
				if l.Verdict != "cannot-decide" || l.Reason != "not-composed" {
					t.Errorf("%s, %s: %+v", what, group, l)
				}
			}
			for _, n := range want[group] {
				names = append(names, p.ids[n])
			}
			if !slices.Equal(sortedIDs(got), sortedIDs(names)) {
				t.Errorf("%s, %s: left out %v, want %v", what, group, got, names)
			}
		}
		if names := slices.Sorted(maps.Keys(groups)); !slices.Equal(names, []string{"controlplane-settings", "shared-settings", "worker-settings"}) {
			t.Errorf("%s: the groups are %v", what, names)
		}
		if len(now.LeftOut) != 0 {
			t.Errorf("%s: left out of every group: %+v", what, now.LeftOut)
		}
	}
	mustExec(t, p.db, `ALTER TABLE fragment_revision DISABLE TRIGGER immutable_rows`)
	ownNote := func(document string) {
		t.Helper()
		mustExec(t, p.db, `UPDATE fragment_revision SET document = $2 WHERE id =
			(SELECT fragment_revision FROM release_source WHERE release = $1 AND kind = 'fragment' AND name = 'own-note')`, p.rel, document)
	}
	w1 := map[string][]string{"shared-settings": {"w1"}, "worker-settings": {"w1"}}
	// A key that a v1.14 node merges otherwise than a newer library, which the build's own library is. A
	// stated v1.14 library stands for an older build.
	version := compile.LibraryVersion
	t.Cleanup(func() { compile.LibraryVersion = version })
	compile.LibraryVersion = func() (string, error) { return "v1.14.9", nil }
	twice := "apiVersion: v1alpha1\nkind: ContainerConfig\nname: web\nimage: docker.io/library/nginx:1.27\nargs: [--%s]\n"
	ownNote(fmt.Sprintf(twice, "a") + "---\n" + fmt.Sprintf(twice, "b"))
	leftOut("a key set twice, the library of the contract's minor", nil)
	compile.LibraryVersion = version
	leftOut("a key set twice, a newer library", w1)

	ownNote("machine:\n  bwNoSuchField: true\n")
	leftOut("w1's own fragment does not load", w1)
	mustExec(t, p.db, `UPDATE release SET contract = 'v1.13' WHERE id = $1`, p.rel)
	leftOut("a contract this build does not compose", map[string][]string{"shared-settings": {"w1", "w2", "c1", "c2"},
		"worker-settings": {"w1", "w2"}, "controlplane-settings": {"c1", "c2"}})
}

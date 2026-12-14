package api

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/constants"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
)

// readableBase records that ibr was read from the machine itself, so that an author reads its
// document.
func (b *buildEnv) readableBase(ibr string) {
	b.t.Helper()
	claim, op := id.New(id.Ingestion), id.New(id.Operation)
	mustExec(b.t, b.db, `INSERT INTO staging_claim (id, mode, state, owner, owner_gen, owner_epoch, lease_until, expires_at,
		principal, idempotency_key, cluster, machine, kind, source, created_at)
		SELECT $1, 'transient', 'held', 'run/1/start', 1, epoch, now() + interval '1 minute', now() + interval '1 hour',
		$4, 'k-' || $1, $2, $3, 'import', 'machine', now() FROM installation_state`,
		claim, b.cluster, b.machine, b.seed)
	mustExec(b.t, b.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch, lease_until, last_event,
		draft, draft_revision, ingestion, result, created_by, created_by_kind, created_role, created_at)
		SELECT $1, 'ingest', 'succeeded', epoch, 'run/1/start', 1, epoch, now() + interval '1 minute', 2, $2, 1, $3,
		jsonb_build_object('importBaseRevision', $4::text), $5, 'human', 'warden', now()
		FROM installation_state`, op, b.draft, claim, ibr, b.seed)
}

// republish publishes a further release of the machine, from a new draft holding what change adds.
func (b *buildEnv) republish(k string, change func(), alter ...func(*releaseUnit)) string {
	b.t.Helper()
	b.draft = b.secondDraft(k)
	op := id.New(id.Operation)
	mustExec(b.t, b.db, `INSERT INTO operation (id, kind, state, owner, owner_gen, owner_epoch, lease_until, draft, draft_revision,
		created_by, created_by_kind, created_role, epoch, created_at)
		VALUES ($1, 'publish', 'running', $2, 1, $3, now() + interval '1 minute', $4, 1, $5, 'human', 'publisher', $3, now())`,
		op, b.owner.ID, b.owner.Epoch, b.draft, b.seed)
	b.job = publishJob{op: op, draft: b.draft, cluster: b.cluster, draftRev: 1, gen: 1}
	change()
	u, ref := b.build()
	if ref != nil {
		b.t.Fatal(ref, ref.extra)
	}
	for _, f := range alter {
		f(&u)
	}
	b.unit = u
	rel, ref := b.commit()
	if ref != nil {
		b.t.Fatal(ref, ref.extra)
	}
	return rel
}

func (b *buildEnv) equivalence(token, release string) (int, equivalenceBody, string) {
	b.t.Helper()
	rec := b.do(b.api, call{method: "POST", token: token,
		path: prefix + "/releases/" + release + "/machines/" + b.machine + "/equivalence-checks"})
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		b.t.Fatalf("Cache-Control %q on %d", got, rec.Code)
	}
	var body equivalenceBody
	if rec.Code == http.StatusOK {
		body = decode[equivalenceBody](b.t, rec, http.StatusOK)
	}
	return rec.Code, body, rec.Body.String()
}

// dump is every row of every table.
func (b *buildEnv) dump() map[string]string {
	b.t.Helper()
	var tables []string
	rows, err := b.db.Query(`SELECT quote_ident(tablename) FROM pg_tables WHERE schemaname = current_schema()`)
	if err != nil {
		b.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			b.t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil || len(tables) == 0 {
		b.t.Fatal(len(tables), err)
	}
	out := map[string]string{}
	for _, name := range tables {
		var digest string
		if err := b.db.QueryRow(`SELECT coalesce(md5(string_agg(t::text, ',' ORDER BY t::text)), '') FROM ` + name + ` t`).
			Scan(&digest); err != nil {
			b.t.Fatal(err)
		}
		out[name] = digest
	}
	return out
}

// A release names a pin-only revision under the name the assignment selects: the composed one is
// taken, never the pin's.
func TestEquivalenceReleaseFragments(t *testing.T) {
	p := newPublishEnv(t)
	f := p.sharedFragment("ntp")
	p.adopt("fragment", "ntp", f.head, f.older, 2)
	p.share("profile", "shared-set", p.sharedProfileRevision("shared-set", f.newer), nil, nil)
	p.selectToo(nil, "cluster/ntp")
	p.compiled()
	m := &p.unit.machines[0]
	m.effective = nil
	m.provenance[0].Output = ""
	m.provenance[0].OverriddenBy = &compile.Origin{Fragment: 0, Revision: f.older, Digest: textDigest("machine: {}")}
	rel := p.published()
	tx, err := p.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	got, err := releaseFragments(t.Context(), tx, releaseRecord{release: rel, assignment: m.assignment}, p.machine)
	if err != nil || !slices.Contains(got, f.older) || slices.Contains(got, f.newer) {
		t.Fatalf("fragments %v %v; want %s and never %s", got, err, f.older, f.newer)
	}
}

// PA §16: no provider request is made by any verdict or reason. The counter sees every request to
// the provider's key store; its control is a publication, which signs and so reads it.
func TestEquivalenceNoProviderRequest(t *testing.T) {
	b := newBuildEnv(t)
	kv, _ := b.publicationReader()
	var requests atomic.Int64
	kv.before = func(string, string) { requests.Add(1) }
	rel, base := b.published()
	if requests.Load() == 0 {
		t.Fatal("control: a publication made no provider request, so the counter sees none")
	}
	requests.Store(0)
	b.readableBase(b.ibr)
	author := b.human("h-author")
	if code, got, raw := b.equivalence(author, rel); code != http.StatusOK || got.Reason != "no-applied" {
		t.Fatalf("with no Applied: %d %s", code, raw)
	}
	b.adopted(rel, base)
	if code, got, raw := b.equivalence(author, rel); code != http.StatusOK || got.Reason != "unsupported-reference" {
		t.Fatalf("a reference in a fragment: %d %s", code, raw)
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("%d provider requests", n)
	}
}

// A grant ended after the request was routed admits nothing: the reads are judged in the snapshot.
func TestEquivalenceEndedGrant(t *testing.T) {
	b := newBuildEnv(t)
	rel, base := b.published()
	b.readableBase(b.ibr)
	b.adopted(rel, base)
	token := b.human("h-viewer")
	grant := b.grant("h-viewer", auth.Author)
	if code, _, raw := b.equivalence(token, rel); code != http.StatusOK {
		t.Fatalf("with the grant: %d %s", code, raw)
	}
	var armed bool
	b.api = b.env.build(options{beforeRead: func() {
		if armed {
			armed = false
			b.endGrant(grant)
		}
	}})
	armed = true
	if code, _, raw := b.equivalence(token, rel); code != http.StatusForbidden {
		t.Fatalf("the grant ended after routing: %d %s", code, raw)
	}
}

// PA §3.2.3. The server under test has no provider configured, so no answer here opened a key.
func TestEquivalenceCheck(t *testing.T) {
	b := newBuildEnv(t)
	plainNetwork := func(value string) func() {
		return func() { b.fragment("network", "site", "machine:\n  env:\n    BW_PLAIN: "+value+"\n") }
	}
	// The build environment's own fragment holds a reference: never decided.
	shared, sharedBase := b.published()
	b.readableBase(b.ibr)
	code, got, raw := b.equivalence(b.human("h-viewer"), shared)
	if code != http.StatusOK || got.Verdict != "cannot-decide" || got.Reason != "no-applied" || got.Applied != nil {
		t.Fatalf("with no Applied: %d %s", code, raw)
	}
	// The next draft covers the machine by its Applied release's import base.
	b.adopted(shared, sharedBase)
	if code, got, raw = b.equivalence(b.human("h-author"), shared); got.Reason != "unsupported-reference" {
		t.Fatalf("a reference in a fragment: %d %s", code, raw)
	}
	rel := b.republish("k-equivalence-plain-0001", plainNetwork("kj3Qz8"))
	var base []byte
	if err := b.db.QueryRow(`SELECT configuration_digest FROM import_base_revision WHERE id = $1`, b.ibr).Scan(&base); err != nil {
		t.Fatal(err)
	}
	author := b.human("h-author")
	b.adopted(rel, base)

	before := b.dump()
	if code, _, raw := b.equivalence(b.human("h-viewer"), rel); code != http.StatusForbidden {
		t.Fatalf("a viewer reads no import base: %d %s", code, raw)
	}
	code, got, raw = b.equivalence(author, rel)
	if code != http.StatusOK || got.Verdict != "same" || got.Applied == nil || *got.Applied != rel {
		t.Fatalf("a release against itself: %d %s", code, raw)
	}
	if after := b.dump(); !reflect.DeepEqual(after, before) {
		t.Fatalf("the check wrote: %v, was %v", after, before)
	}

	changed := b.republish("k-equivalence-changed-01", plainNetwork("wm5Tb2"))
	code, got, raw = b.equivalence(author, changed)
	if code != http.StatusOK || got.Verdict != "not-same" ||
		!reflect.DeepEqual(got.Differences, []differenceBody{{Path: "/machine/env/BW_PLAIN"}}) {
		t.Fatalf("a changed value: %d %s", code, raw)
	}
	if strings.Contains(raw, "kj3Qz8") || strings.Contains(raw, "wm5Tb2") {
		t.Fatalf("the answer holds a value: %s", raw)
	}

	for _, c := range []struct {
		name, path, body string
		want             int
	}{
		{"an unknown release", "/releases/" + id.New(id.Release) + "/machines/" + b.machine + "/equivalence-checks", "", http.StatusNotFound},
		{"a query", "/releases/" + rel + "/machines/" + b.machine + "/equivalence-checks?x=1", "", http.StatusBadRequest},
		{"a body", "/releases/" + rel + "/machines/" + b.machine + "/equivalence-checks", "{}", http.StatusBadRequest},
	} {
		rec := b.do(b.api, call{method: "POST", path: prefix + c.path, token: author, body: c.body})
		if rec.Code != c.want || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
	}

	old := b.republish("k-equivalence-renderer-1", plainNetwork("kj3Qz8"),
		func(u *releaseUnit) { u.renderer.MachineryVersion = "v0.0.1" })
	if code, got, raw = b.equivalence(author, old); got.Reason != "renderer" {
		t.Fatalf("another renderer: %d %s", code, raw)
	}

	var next string
	other := b.republish("k-equivalence-base-0001", func() {
		next = b.importBase(b.machine, generatedConfig(t, constants.DefaultKubernetesVersion))
	})
	// The Applied release's base is read, the checked one's is not: the read's refusal, before any reason.
	if code, _, raw = b.equivalence(author, other); code != http.StatusForbidden && code != http.StatusConflict {
		t.Fatalf("a base this author may not read: %d %s", code, raw)
	}
	b.readableBase(next)
	if code, got, raw = b.equivalence(author, other); got.Reason != "import-base" {
		t.Fatalf("another import base: %d %s", code, raw)
	}

	mustExec(t, b.db, `UPDATE machine SET scope_state = 'pre-restore-unaccounted' WHERE id = $1`, b.machine)
	if code, _, raw := b.equivalence(author, rel); code != http.StatusConflict || !strings.Contains(raw, "recovery-mode-active") {
		t.Fatalf("pre-restore unaccounted: %d %s", code, raw)
	}
}

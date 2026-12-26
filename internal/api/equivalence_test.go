package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/talos"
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

// drafted builds a further release of the machine, from a new draft holding what change adds, and leaves it
// uncommitted.
func (b *buildEnv) drafted(k string, change func()) *refusal {
	b.t.Helper()
	b.draft = b.secondDraft(k)
	b.publishing()
	change()
	u, ref := b.build()
	b.unit = u
	return ref
}

// publishing starts a publication of the draft.
func (b *buildEnv) publishing() {
	b.t.Helper()
	op := id.New(id.Operation)
	rev := b.count(`SELECT revision FROM draft WHERE id = $1`, b.draft)
	mustExec(b.t, b.db, `INSERT INTO operation (id, kind, state, owner, owner_gen, owner_epoch, lease_until, draft, draft_revision,
		created_by, created_by_kind, created_role, epoch, created_at)
		VALUES ($1, 'publish', 'running', $2, 1, $3, now() + interval '1 minute', $4, $6, $5, 'human', 'publisher', $3, now())`,
		op, b.owner.ID, b.owner.Epoch, b.draft, b.seed, rev)
	b.job = publishJob{op: op, draft: b.draft, cluster: b.cluster, draftRev: rev, gen: 1}
}

// republish publishes a further release of the machine, from a new draft holding what change adds.
func (b *buildEnv) republish(k string, change func(), alter ...func(*releaseUnit)) string {
	b.t.Helper()
	if ref := b.drafted(k, change); ref != nil {
		b.t.Fatal(ref, ref.extra)
	}
	for _, f := range alter {
		f(&b.unit)
	}
	rel, ref := b.commit()
	if ref != nil {
		b.t.Fatal(ref, ref.extra)
	}
	return rel
}

// statementLog is the statements a pgx connection starts.
type statementLog struct {
	mu  sync.Mutex
	sql []string
}

func (l *statementLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sql = append(l.sql, d.SQL)
	return ctx
}

func (l *statementLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// statementsOf is every statement the API's own database handle starts while run runs.
func statementsOf(t *testing.T, b *buildEnv, run func()) []string {
	t.Helper()
	conn, err := b.a.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var cfg *pgx.ConnConfig
	if err := conn.Raw(func(c any) error {
		cfg = c.(*stdlib.Conn).Conn().Config().Copy()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	log := &statementLog{}
	cfg.Tracer = log
	traced := stdlib.OpenDB(*cfg)
	defer func() { _ = traced.Close() }()
	was := b.a.db
	b.a.db = traced
	defer func() { b.a.db = was }()
	run()
	log.mu.Lock()
	defer log.mu.Unlock()
	return slices.Clone(log.sql)
}

func (b *buildEnv) equivalence(token, release string) (int, equivalenceBody, string) {
	b.t.Helper()
	if b.requests != nil {
		was := b.requests.Load()
		defer func() {
			if n := b.requests.Load(); n != was {
				b.t.Fatalf("the check made %d provider requests", n-was)
			}
		}()
	}
	var h http.Handler = b.a // the instance whose provider seams the counter watches
	if b.serves != nil {
		h = b.serves
	}
	rec := b.do(h, call{method: "POST", token: token,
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

// PA §3.2.3: 60 s from the start of the handler. A read that outlasts it after the caller passed both
// document reads is answered not-composed; before, or after an attempt that failed for another
// cause, it is an error and never the earlier attempt's answer.
func TestEquivalenceDeadline(t *testing.T) {
	b := newBuildEnv(t)
	rel, base := b.published()
	b.readableBase(b.ibr)
	b.adopted(rel, base)
	token := b.human("h-author")
	late := func() error { time.Sleep(1300 * time.Millisecond); return errors.New("past the deadline") }
	// A read that outlasts the deadline fails with the context's own error.
	timedOut := func() error { time.Sleep(1300 * time.Millisecond); return context.DeadlineExceeded }
	for _, c := range []struct {
		name  string
		o     options
		ok    bool
		check string
	}{
		{"after the document reads", options{inEquivalence: func(int) error { return timedOut() }}, true, "not-composed"},
		{"before them", options{inSnapshot: func(n int) error {
			if n == 1 {
				return late()
			}
			return nil
		}}, false, ""},
		{"a retry that never starts, after an attempt that failed past the deadline", options{
			inEquivalence: func(n int) error {
				if n == 1 {
					time.Sleep(1300 * time.Millisecond) // the deadline expires inside the failed attempt
					return &pgconn.PgError{Code: "40001"}
				}
				return nil
			}}, false, ""},
		{"a retry that never starts, after an attempt that failed", options{
			inEquivalence: func(n int) error {
				if n == 1 {
					return &pgconn.PgError{Code: "40001"}
				}
				return nil
			},
			inSnapshot: func(n int) error {
				if n == 2 {
					return late()
				}
				return nil
			}}, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.o.equivalenceFor = time.Second
			b.serves = b.env.build(c.o)
			code, got, raw := b.equivalence(token, rel)
			if c.ok != (code == http.StatusOK) || (c.ok && (got.Verdict != "cannot-decide" || got.Reason != c.check)) {
				t.Fatalf("%d %s", code, raw)
			}
		})
	}
	// An answer that comes after the deadline is not given: compare takes the context's word.
	text := func() compile.EquivalenceSide {
		s, err := ingest.Stored("version: v1alpha1\nmachine:\n  type: worker\n", ingest.Declarations{})
		if err != nil {
			t.Fatal(err)
		}
		return compile.EquivalenceSide{Base: s}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if e := compare(ctx, text(), text()); e.Reason != "not-composed" {
		t.Fatalf("an answer past the deadline: %+v", e)
	}
	if e := compare(t.Context(), text(), text()); e.Verdict != "same" {
		t.Fatalf("control: an answer in time: %+v", e)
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
	b.serves = b.env.build(options{beforeRead: func() {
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
	// Every call below fails if it makes a provider request. The control is a publication, which
	// signs and so reads the provider's store.
	kv, _ := b.publicationReader()
	var requests atomic.Int64
	kv.before = func(string, string) { requests.Add(1) }
	dial := b.a.o.dial // the node reads of an observation are provider-side requests too
	b.a.o.dial = func(ctx context.Context, key []byte, endpoint string) (talos.Reader, error) {
		requests.Add(1)
		return dial(ctx, key, endpoint)
	}
	plainNetwork := func(value string) func() {
		return func() { b.fragment("network", "site", "machine:\n  env:\n    BW_PLAIN: "+value+"\n") }
	}
	// The build environment's own fragment holds a reference: never decided.
	shared, sharedBase := b.published()
	if requests.Load() == 0 {
		t.Fatal("control: a publication made no provider request, so the counter sees none")
	}
	b.requests = &requests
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

	// It reads only what its verdict uses (ginsys/bronzeward#1427): not the live library heads, and
	// not an import base's text for the authority read, since composing reads each side's text itself.
	// The control is the two compositions' own text reads, which the tracer must see.
	var heads, authority, composed int
	for _, s := range statementsOf(t, b, func() { b.equivalence(author, rel) }) {
		switch {
		case strings.Contains(s, "h.owner = 'library'"):
			heads++
		case strings.Contains(s, "SELECT document FROM import_base_revision"):
			authority++
		case strings.Contains(s, "FROM import_base_revision WHERE id = ANY"):
			composed++
		}
	}
	if composed != 2 || heads != 0 || authority != 0 {
		t.Fatalf("statements of one check: %d text reads of a composition (control, want 2), %d live head reads, %d document reads of the authority check (want 0 of each)",
			composed, heads, authority)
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

	// Publication refuses such a contract, so the release's record is changed after it.
	old := b.republish("k-equivalence-renderer-1", plainNetwork("kj3Qz8"))
	mustExec(t, b.db, `ALTER TABLE release DISABLE TRIGGER immutable_rows`)
	mustExec(t, b.db, `UPDATE release SET contract = 'v1.13' WHERE id = $1`, old)
	if code, got, raw = b.equivalence(author, old); got.Verdict != "cannot-decide" || got.Reason != "renderer" {
		t.Fatalf("a contract this build does not compose: %d %s", code, raw)
	}

	var next string
	other := b.republish("k-equivalence-base-0001", func() {
		next = b.importBase(b.machine, generatedConfig(t, "1.37.1"))
	})
	// The Applied release's base is read, the checked one's is not: the read's refusal, before any reason.
	if code, _, raw = b.equivalence(author, other); code != http.StatusForbidden && code != http.StatusConflict {
		t.Fatalf("a base this author may not read: %d %s", code, raw)
	}
	b.readableBase(next)
	if code, got, raw = b.equivalence(author, other); got.Reason != "import-base" {
		t.Fatalf("another import base: %d %s", code, raw)
	}

	// A thinned revision of the Applied release's import base passes the reason (§3.2.2); the control is
	// the other import base just above, which does not. A thinned one of another base cannot be published.
	thinnedOf := func(parent string) string {
		thin := id.New(id.ImportBase)
		tx, err := b.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, `INSERT INTO import_base_revision (id, machine, parent, document, embedded, machine_role, created_at, author)
			SELECT $1, machine, id, document, embedded, machine_role, now(), author FROM import_base_revision WHERE id = $2`, thin, parent)
		mustExec(t, tx, `INSERT INTO import_base_reference (revision, name, kind, version, encoding, generation)
			SELECT $1, name, kind, version, encoding, generation FROM import_base_reference WHERE revision = $2`, thin, parent)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		mustExec(t, b.db, `DELETE FROM draft_entry WHERE draft = $1 AND machine = $2`, b.draft, b.machine)
		mustExec(t, b.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
			VALUES ($1, $2, 'import-base', $3, $4)`, b.draft, b.cluster, b.machine, thin)
		return thin
	}
	var applied string
	if err := b.db.QueryRow(`SELECT rm.import_base_revision FROM machine_state s
		JOIN release_machine rm ON rm.release = s.applied_release AND rm.machine = s.machine WHERE s.machine = $1`, b.machine).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	thinned := b.republish("k-equivalence-thinned-01", func() { thinnedOf(applied) })
	if code, got, raw = b.equivalence(author, thinned); code != http.StatusOK || got.Reason == "import-base" || got.Verdict != "same" {
		t.Fatalf("a thinned import base of the Applied one: %d %s", code, raw)
	}

	mustExec(t, b.db, `UPDATE machine SET scope_state = 'pre-restore-unaccounted' WHERE id = $1`, b.machine)
	if code, _, raw := b.equivalence(author, rel); code != http.StatusConflict || !strings.Contains(raw, "recovery-mode-active") {
		t.Fatalf("pre-restore unaccounted: %d %s", code, raw)
	}
}

// anotherVersion and anotherChecksum record in u a part of another machinery module than the running build's.
func anotherVersion(u *releaseUnit) { u.renderer.MachineryVersion = "v1.14.1" }

func anotherChecksum(u *releaseUnit) {
	u.renderer.MachineryChecksum = "h1:" + strings.Repeat("A", 43) + "="
}

// A release another library version published is compared as any other: both sides are composed here
// (compilation choice §16.55, ginsys/bronzeward#1212).
func TestEquivalenceAcrossLibraryVersions(t *testing.T) {
	b := newBuildEnv(t)
	b.readableBase(b.ibr)
	first, base := b.published()
	b.adopted(first, base) // the next drafts cover the machine by its Applied release's import base
	env := func(value string) func() {
		return func() { b.fragment("network", "site", "machine:\n  env:\n    BW_PLAIN: "+value+"\n") }
	}
	author := b.human("h-author")
	was := b.republish("k-equivalence-library-was", env("kj3Qz8"), anotherVersion, anotherChecksum)
	b.adopted(was, base)
	check := func(what, release, verdict, reason string) equivalenceBody {
		t.Helper()
		code, got, raw := b.equivalence(author, release)
		if code != http.StatusOK || got.Verdict != verdict || got.Reason != reason {
			t.Fatalf("%s: %d %s, want %s %s", what, code, raw, verdict, reason)
		}
		return got
	}
	check("both made by another library", was, "same", "")
	check("another version alone", b.republish("k-equivalence-library-version", env("kj3Qz8"), anotherVersion), "same", "")
	check("another checksum alone", b.republish("k-equivalence-library-checksum", env("kj3Qz8"), anotherChecksum), "same", "")
	check("the same texts under this library", b.republish("k-equivalence-library-same", env("kj3Qz8")), "same", "")
	next := b.republish("k-equivalence-library-next", env("wm5Tb2"))
	if got := check("one changed value", next, "not-same", ""); !reflect.DeepEqual(got.Differences, []differenceBody{{Path: "/machine/env/BW_PLAIN"}}) {
		t.Fatalf("differences %+v", got.Differences)
	}

	// The comparison asks publication's own check of the keys a v1.14 node merges otherwise than a newer
	// library. The build's library is newer than the v1.14 contract, so the release that holds such a key is
	// published under a stated v1.14 library: the check does not run at publication. The artifact is still
	// this library's composition, not the one an older build made. This shows only that the comparison asks
	// the check with the contract the release records.
	version := compile.LibraryVersion
	t.Cleanup(func() { compile.LibraryVersion = version })
	compile.LibraryVersion = func() (string, error) { return "v1.14.9", nil }
	twice := "apiVersion: v1alpha1\nkind: ContainerConfig\nname: web\nimage: docker.io/library/nginx:1.27\nargs: [--%s]\n"
	merged := b.republish("k-equivalence-library-merge", func() {
		b.fragment("network", "site", fmt.Sprintf(twice, "a")+"---\n"+fmt.Sprintf(twice, "b"))
	})
	b.adopted(merged, base)
	check("a key set twice, the library of the contract's minor", merged, "same", "")
	compile.LibraryVersion = version
	check("a key set twice, a newer library", merged, "cannot-decide", "not-composed")
	check("the key set twice in the applied one alone", next, "cannot-decide", "not-composed")
	b.adopted(was, base)
	check("the key set twice in the checked one alone", merged, "cannot-decide", "not-composed")
	check("no such key, a newer library", was, "same", "")

	// An Applied side this library does not compose: a stored text it cannot load stands for one that
	// another version accepted.
	mustExec(t, b.db, `ALTER TABLE fragment_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, b.db, `UPDATE fragment_revision SET document = E'machine:\n  bwNoSuchField: true\n' WHERE id =
		(SELECT fragment_revision FROM release_source WHERE release = $1 AND kind = 'fragment' AND name = 'network')`, was)
	check("an Applied release this library does not compose", next, "cannot-decide", "not-composed")
}

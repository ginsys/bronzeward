package api

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/constants"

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
		(SELECT min(id) FROM principal), 'k-' || $1, $2, $3, 'import', 'machine', now() FROM installation_state`,
		claim, b.cluster, b.machine)
	mustExec(b.t, b.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch, lease_until, last_event,
		draft, draft_revision, ingestion, result, created_by, created_by_kind, created_role, created_at)
		SELECT $1, 'ingest', 'succeeded', epoch, 'run/1/start', 1, epoch, now() + interval '1 minute', 2, $2, 1, $3,
		jsonb_build_object('importBaseRevision', $4::text), (SELECT min(id) FROM principal), 'human', 'warden', now()
		FROM installation_state`, op, b.draft, claim, ibr)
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

// PA §3.2.3. The server under test has no provider configured, so no answer here opened a key.
func TestEquivalenceCheck(t *testing.T) {
	b := newBuildEnv(t)
	plainNetwork := func(value string) func() {
		return func() { b.fragment("network", "site", "machine:\n  env:\n    BW_PLAIN: "+value+"\n") }
	}
	plainNetwork("kj3Qz8")()
	rel, base := b.published()
	b.readableBase(b.ibr)
	author := b.human("h-author")

	code, got, raw := b.equivalence(b.human("h-viewer"), rel)
	if code != http.StatusOK || got.Verdict != "cannot-decide" || got.Reason != "no-applied" || got.Applied != nil {
		t.Fatalf("with no Applied: %d %s", code, raw)
	}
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

	other := b.republish("k-equivalence-base-0001", func() {
		b.readableBase(b.importBase(b.machine, generatedConfig(t, constants.DefaultKubernetesVersion)))

	})
	if code, got, raw = b.equivalence(author, other); got.Reason != "import-base" {
		t.Fatalf("another import base: %d %s", code, raw)
	}

	mustExec(t, b.db, `UPDATE machine SET scope_state = 'pre-restore-unaccounted' WHERE id = $1`, b.machine)
	if code, _, raw := b.equivalence(author, rel); code != http.StatusConflict || !strings.Contains(raw, "recovery-mode-active") {
		t.Fatalf("pre-restore unaccounted: %d %s", code, raw)
	}
}

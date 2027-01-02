package api

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// ownText stores text ingested as an own text of the cluster, as its writer does.
func (b *buildEnv) ownText(text string) string {
	b.t.Helper()
	return b.storeOwnText(b.ingested(text))
}

// storeOwnText stores src as an own text. The typed CA-key reference has no version and no generation.
func (b *buildEnv) storeOwnText(src sanitizedSource) string {
	b.t.Helper()
	own := id.New(id.OwnText)
	tx, err := b.db.Begin()
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(b.t, tx, `INSERT INTO own_text (id, cluster, document, embedded) VALUES ($1, $2, $3, $4)`,
		own, b.cluster, src.document, src.embedded)
	for name, r := range src.refs {
		mustExec(b.t, tx, `INSERT INTO own_text_reference (own_text, cluster, name, kind, version, encoding, generation)
			VALUES ($1, $2, $3, $4, nullif($5::bigint, 0), nullif($6, ''), nullif($7, ''))`,
			own, b.cluster, name, string(r.Kind), r.Version, r.Encoding, src.gens[name])
	}
	if err := tx.Commit(); err != nil {
		b.t.Fatal(err)
	}
	return own
}

// ownTextOrigin is a draft's origin for a release whose one machine is compiled on the own text own
// instead of its import base ibr.
type ownTextOrigin struct {
	draftOrigin
	own, ibr string
	verdict  []byte
}

func (o ownTextOrigin) equalApplied(context.Context, *sql.Tx, string, unitMachine) ([]byte, error) {
	return o.verdict, nil
}

// write makes the release a version that holds the own text: the schema admits the text's
// dependencies for no other release.
func (o ownTextOrigin) write(ctx context.Context, tx *sql.Tx, release string, _ releaseUnit) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'save')`,
		release, o.j.cluster); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO release_own_text (release, cluster, own_text) VALUES ($1, $2, $3)`,
		release, o.j.cluster, o.own)
	return err
}

func (o ownTextOrigin) compositions(ctx context.Context, tx *sql.Tx, release string) (map[string]map[string]bool, error) {
	compositions, err := o.draftOrigin.compositions(ctx, tx, release)
	for _, composition := range compositions {
		delete(composition, o.ibr)
		composition[o.own] = true
	}
	return compositions, err
}

// readOwnText reads the sources of s again, its machine's own text among them, as a snapshot does.
func (b *buildEnv) readOwnText(s *snapshot) *refusal {
	b.t.Helper()
	tx, err := b.db.BeginTx(b.t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	r := snapshotReader{ctx: b.t.Context(), tx: tx, j: b.job}
	if s.sources, err = r.readSources(s.machines); err != nil {
		b.t.Fatal(err)
	}
	var ref *refusal
	if s.caKey, ref, err = r.pinCAKey(s.sources); err != nil {
		b.t.Fatal(err)
	}
	if ref != nil {
		return ref
	}
	if s.recorded, err = r.readRecorded(s.sources); err != nil {
		b.t.Fatal(err)
	}
	return nil
}

func (b *buildEnv) compileOwnText(s snapshot) releaseUnit {
	b.t.Helper()
	u, ref, err := b.a.compileRelease(b.t.Context(), b.job, s, publishClients{meta: b.held, reader: b.held, encrypter: b.held})
	if err != nil || ref != nil {
		b.t.Fatalf("compileRelease: %v %v", ref, err)
	}
	return u
}

// commitOwnText commits u as a release of a version that holds the own text own.
func (b *buildEnv) commitOwnText(own string, verdict []byte, u releaseUnit) string {
	b.t.Helper()
	tx, err := b.db.BeginTx(b.t.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	rel, ref, err := b.a.commitRelease(b.t.Context(), tx, b.job, ownTextOrigin{draftOrigin{b.job}, own, b.ibr, verdict}, u)
	if err != nil || ref != nil {
		b.t.Fatalf("commitRelease: %v %v", ref, err)
	}
	if err := tx.Commit(); err != nil {
		b.t.Fatal(err)
	}
	return rel
}

// The typed CA-key reference of an own text is pinned and recorded as that of an import base is
// (compilation §5.1): the signer's path of the cluster, at the version of its first-key act.
func TestReleaseOnOwnTextWithTheCAKey(t *testing.T) {
	c := newCAKeyEnv(t)
	src := c.src
	src.refs = maps.Clone(src.refs)
	src.refs[ingest.CAKeyName] = ingest.Reference{Kind: provider.KindCAKey}
	own := c.storeOwnText(src)

	s, ref, err := c.a.readSnapshot(t.Context(), c.job)
	if err != nil || ref != nil {
		t.Fatalf("readSnapshot: %v %v", ref, err)
	}
	s.machines[0].text = own
	if ref := c.readOwnText(&s); ref != nil {
		t.Fatalf("read: %v", ref)
	}
	u := c.compileOwnText(s)
	if !slices.ContainsFunc(u.machines[0].reproduction, func(d unitDependency) bool { return d.source == own && d.object == c.path }) {
		t.Fatal("the own text does not reproduce the CA key")
	}
	rel := c.commitOwnText(own, nil, u)
	var got string
	if err := c.db.QueryRow(`SELECT coalesce(string_agg(kind || ' ' || object || ' ' || version, ',' ORDER BY kind), '')
		FROM dependency WHERE release = $1 AND reference = $2`, rel, ingest.CAKeyName).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := c.records(c.act.Version); got != want {
		t.Fatalf("CA-key dependencies %q, want %q", got, want)
	}

	// Without the cluster's first-key act the own text is refused.
	dropFirstKeyActs(t, c.db, c.cluster)
	if ref := c.readOwnText(&s); ref == nil || ref.status != 503 || ref.code != "dependency-unavailable" {
		t.Fatalf("got %v", ref)
	}
}

// A machine given an own text is compiled on it, and its release still records the import base. The
// commit takes from the release's origin what the machine is composed of, what is written beside it
// and its content-equal record (persistence-api.md §3.8).
func TestReleaseOnOwnText(t *testing.T) {
	b := newBuildEnv(t)
	text := generatedConfig(t, "1.37.1")
	changed := strings.Replace(text, "    type: controlplane\n", "    type: controlplane\n    sysctls:\n        net.bw-own: \"1\"\n", 1)
	if changed == text {
		t.Fatal("the generated configuration has no type line to add to")
	}
	own := b.ownText(changed)

	s, ref, err := b.a.readSnapshot(t.Context(), b.job)
	if err != nil || ref != nil {
		t.Fatalf("readSnapshot: %v %v", ref, err)
	}
	s.machines[0].text = own
	if ref := b.readOwnText(&s); ref != nil {
		t.Fatalf("read: %v", ref)
	}
	u := b.compileOwnText(s)
	m := u.machines[0]
	sourced := func(source string) bool {
		return slices.ContainsFunc(m.reproduction, func(d unitDependency) bool { return d.source == source })
	}
	if m.importBase != b.ibr || m.redacted == nil || !strings.Contains(*m.redacted, "net.bw-own") || !sourced(own) || sourced(b.ibr) {
		t.Fatalf("import base %s, compiled on the own text: %t, on the import base: %t", m.importBase, sourced(own), sourced(b.ibr))
	}
	// A machine with nothing selected is form only on its import base. On its own text it is not: the
	// composition is then compared with a text that is not the import.
	alone := s
	alone.machines = slices.Clone(s.machines)
	alone.machines[0].fragments = nil
	formOnly := func(text string) bool {
		alone.machines[0].text = text
		if ref := b.readOwnText(&alone); ref != nil {
			t.Fatalf("read: %v", ref)
		}
		return b.compileOwnText(alone).machines[0].formOnly
	}
	if !formOnly("") || formOnly(own) {
		t.Fatalf("form only with nothing selected: on the import base %t, on the own text %t", formOnly(""), formOnly(own))
	}

	verdict := make([]byte, 32)
	verdict[0] = 7
	rel := b.commitOwnText(own, verdict, u)
	var base string
	var equal []byte
	if err := b.db.QueryRow(`SELECT import_base_revision, content_equal_applied FROM release_machine WHERE release = $1`, rel).
		Scan(&base, &equal); err != nil {
		t.Fatal(err)
	}
	if base != b.ibr || !slices.Equal(equal, verdict) {
		t.Fatalf("release_machine: import base %s, content-equal %x", base, equal)
	}
}

// An own text is read in the place of its machine's import base, which is then not read.
func TestReadOwnTextSource(t *testing.T) {
	b := newBuildEnv(t)
	own := b.ownText("machine:\n    sysctls:\n        net.bw-own: \"1\"\n")

	tx, err := b.db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	r := snapshotReader{ctx: t.Context(), tx: tx, j: b.job}
	machines := []snapshotMachine{{machine: b.machine, importBase: b.ibr, text: own}}
	sources, err := r.readSources(machines)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := sources[own]
	if !ok || len(sources) != 1 || !strings.Contains(got.document, "net.bw-own") {
		t.Fatalf("%d sources read, the own text among them: %t", len(sources), ok)
	}
	// A refusal of the stored text names the machine whose own text it is.
	refused := sourceRefusal(snapshot{machines: machines, sources: sources}, own, &ingest.Refusal{}, pinned{})
	if refused.extra["machine"] != b.machine {
		t.Fatalf("refusal names %v", refused.extra)
	}
}

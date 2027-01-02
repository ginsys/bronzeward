package api

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// ownText stores text ingested as an own text of the cluster, as its writer does.
func (b *buildEnv) ownText(text string) string {
	b.t.Helper()
	src := b.ingested(text)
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
			VALUES ($1, $2, $3, $4, $5, nullif($6, ''), $7)`, own, b.cluster, name, string(r.Kind), r.Version, r.Encoding, src.gens[name])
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
	tx, err := b.db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	r := snapshotReader{ctx: t.Context(), tx: tx, j: b.job}
	if s.sources, err = r.readSources(s.machines); err != nil {
		t.Fatal(err)
	}
	if s.recorded, err = r.readRecorded(s.sources); err != nil {
		t.Fatal(err)
	}
	u, ref, err := b.a.compileRelease(t.Context(), b.job, s, publishClients{meta: b.held, reader: b.held, encrypter: b.held})
	if err != nil || ref != nil {
		t.Fatalf("compileRelease: %v %v", ref, err)
	}
	m := u.machines[0]
	sourced := func(source string) bool {
		return slices.ContainsFunc(m.reproduction, func(d unitDependency) bool { return d.source == source })
	}
	if m.importBase != b.ibr || m.redacted == nil || !strings.Contains(*m.redacted, "net.bw-own") || !sourced(own) || sourced(b.ibr) {
		t.Fatalf("import base %s, compiled on the own text: %t, on the import base: %t", m.importBase, sourced(own), sourced(b.ibr))
	}

	verdict := make([]byte, 32)
	verdict[0] = 7
	var rel string
	ctxTx, err := b.db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctxTx.Rollback() }()
	rel, ref, err = b.a.commitRelease(t.Context(), ctxTx, b.job, ownTextOrigin{draftOrigin{b.job}, own, b.ibr, verdict}, u)
	if err != nil || ref != nil {
		t.Fatalf("commitRelease: %v %v", ref, err)
	}
	if err := ctxTx.Commit(); err != nil {
		t.Fatal(err)
	}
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

// An own text is read with its references, and with the hostname record of its machine's import base:
// it was not imported itself.
func TestReadOwnTextSource(t *testing.T) {
	b := newBuildEnv(t)
	own := b.ownText("machine:\n    sysctls:\n        net.bw-own: \"1\"\n")
	base := id.New(id.ImportBase)
	src := b.ingested(generatedConfig(t, "1.37.1"))
	b.store(`INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
		baseline_digest_key, configuration_digest, created_at, author, filled_hostname, filled_hostname_equal)
		VALUES ($1, $2, $3, $4, '\x01', $5, 'transit/baseline-digest:1', $5, now(), (SELECT min(id) FROM principal), 'bw-a', true)`,
		"import_base_reference", src, base, b.machine, src.document, src.embedded, make([]byte, 32))

	tx, err := b.db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	r := snapshotReader{ctx: t.Context(), tx: tx, j: b.job}
	sources, err := r.readSources([]snapshotMachine{{machine: b.machine, importBase: base, text: own}})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := sources[own]
	if !ok || len(sources) != 1 {
		t.Fatalf("%d sources read, the own text among them: %t", len(sources), ok)
	}
	if want := (compile.ImportedHostname{Name: "bw-a", Equal: true}); got.filled != want || !strings.Contains(got.document, "net.bw-own") {
		t.Fatalf("own text read with hostname record %+v", got.filled)
	}
	// A refusal of the stored text names the machine whose own text it is.
	machines := []snapshotMachine{{machine: b.machine, importBase: base, text: own}}
	refused := sourceRefusal(snapshot{machines: machines, sources: sources}, own, &ingest.Refusal{}, pinned{})
	if refused.extra["machine"] != b.machine {
		t.Fatalf("refusal names %v", refused.extra)
	}
}

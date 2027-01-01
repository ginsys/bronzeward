package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// check-library reads the server's own configuration and ends with an error unless every stored
// configuration was checked and none refused: a script that updates only on success is held back.
func TestRunCheckLibrary(t *testing.T) {
	db, dsn, human, cluster, machine := sweepFixtureDSN(t)
	dir := t.TempDir()
	noProvider := "listen: 127.0.0.1:0\ndatabase:\n  dsn: " + dsn + "\nauth:\n  oidc:\n    issuer: https://idp.test\n    audience: bronzeward\n" +
		"execution: {maxTransportDeadline: 5m}\n"
	body := noProvider + "provider:\n  address: http://127.0.0.1:1\n" +
		"  keys: {baseline: bw-baseline, staging: bw-staging, digest: bw-digest, artifact: bw-artifact}\n"
	for _, f := range []string{"ingestionTokenFile", "compilerTokenFile", "metadataTokenFile", "executorTokenFile"} {
		writeFile(t, filepath.Join(dir, f), "synthetic-"+f+"\n", 0o600)
		body += "  " + f + ": " + filepath.Join(dir, f) + "\n"
	}
	cfg, bare := filepath.Join(dir, "bronzeward.yaml"), filepath.Join(dir, "bare.yaml")
	writeFile(t, cfg, body+"ingestion: {instance: a, heartbeat: 5s, lease: 15s, absoluteExpiry: 10m, sweep: 15s}\n", 0o600)
	writeFile(t, bare, noProvider, 0o600)

	if err := runCheckLibrary([]string{"-config", cfg, "extra"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("an argument: %v", err)
	}
	if err := runCheckLibrary([]string{"-config", bare}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "names no provider") {
		t.Fatalf("no provider: %v", err)
	}
	var out bytes.Buffer
	if err := runCheckLibrary([]string{"-config", cfg}, &out, io.Discard); err != nil || !strings.HasSuffix(out.String(), "\n0 checked, 0 refused, 0 not checked, 0 to know before the update\n") {
		t.Fatalf("nothing imported: %v\n%s", err, out.String())
	}

	draft, base := id.New(id.Draft), id.New(id.ImportBase)
	mustDB(t, db, `INSERT INTO draft (id, cluster, title, state, revision, etag_token, created_at)
		VALUES ($1, $2, 'import', 'open', 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, draft, cluster)
	mustDB(t, db, `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
		baseline_digest_key, configuration_digest, created_at, author) VALUES ($1, $2, 'machine: {}', '[]', '\x01', $3, 'transit/baseline-digest:1', $3, now(), $4)`,
		base, machine, bytes.Repeat([]byte{1}, 32), human)
	mustDB(t, db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision) VALUES ($1, $2, 'import-base', $3, $4)`,
		draft, cluster, machine, base)
	out.Reset()
	err := runCheckLibrary([]string{"-config", cfg}, &out, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "1 refused, 0 not checked") {
		t.Fatalf("a refused configuration: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "\nrefused: ") || !strings.Contains(out.String(), machine) {
		t.Fatalf("the machine is not named:\n%s", out.String())
	}

	// A secret at a provider that does not answer: nothing is refused, and the command fails too.
	base = id.New(id.ImportBase)
	mustDB(t, db, `DO $$ BEGIN
		INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest, baseline_digest_key, configuration_digest, created_at, author)
			SELECT '`+base+`', machine, E'machine:\n  env:\n    BW_X: !bwref registry/x\n', embedded, baseline_ciphertext, baseline_digest, baseline_digest_key, configuration_digest, now(), author FROM import_base_revision;
		INSERT INTO import_base_reference (revision, name, kind, version, generation)
			VALUES ('`+base+`', 'registry/x', 'string', 1, 'gen/`+cluster+`/`+id.New(id.Ingestion)+`/value');
		UPDATE draft_entry SET import_base_revision = '`+base+`'; END $$`)
	out.Reset()
	if err := runCheckLibrary([]string{"-config", cfg}, &out, io.Discard); err == nil || !strings.Contains(err.Error(), "0 refused, 1 not checked") ||
		!strings.Contains(out.String(), `"reason":"unreachable"`) {
		t.Fatalf("an unreadable secret: %v\n%s", err, out.String())
	}
}

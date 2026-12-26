package main

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/migrate"
)

func configFile(t *testing.T, dsn string) string {
	t.Helper()
	return configFileAt(t, dsn, "127.0.0.1:0")
}

// configFileAt is configFile listening on listen.
func configFileAt(t *testing.T, dsn, listen string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bronzeward.yaml")
	body := "listen: " + listen + "\ndatabase:\n  dsn: " + dsn + "\nauth:\n  oidc:\n    issuer: https://idp.test\n    audience: bronzeward\n" +
		"execution: {maxTransportDeadline: 5m}\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestServeRefusesAnUnmigratedDatabase(t *testing.T) {
	_, dsn := dbtest.Empty(t)
	errc := make(chan error, 1)
	go func() { errc <- serve([]string{"-config", configFile(t, dsn)}) }()
	select {
	case err := <-errc:
		if err == nil || !strings.Contains(err.Error(), "run bronzeward migrate") {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve started on a database without a schema")
	}
}

// serve reads each identity's token file at startup and refuses to start, naming the field, when
// one cannot be read: ingestion's, publication's compiler and metadata identities' (compilation
// §1) and the executor's (persistence-api §3.3). The tokens are synthetic.
func TestServeReadsEachTokenFile(t *testing.T) {
	_, dsn, _, _, _ := sweepFixtureDSN(t)
	for _, missing := range []string{"ingestionTokenFile", "compilerTokenFile", "metadataTokenFile", "executorTokenFile"} {
		t.Run(missing, func(t *testing.T) {
			dir := t.TempDir()
			body := "listen: 127.0.0.1:0\ndatabase:\n  dsn: " + dsn + "\nauth:\n  oidc:\n    issuer: https://idp.test\n    audience: bronzeward\n" +
				"execution: {maxTransportDeadline: 5m}\nprovider:\n  address: http://127.0.0.1:1\n" +
				"  keys: {baseline: bw-baseline, staging: bw-staging, digest: bw-digest, artifact: bw-artifact}\n" +
				"ingestion: {instance: a, heartbeat: 5s, lease: 15s, absoluteExpiry: 10m, sweep: 15s}\n"
			for _, f := range []string{"ingestionTokenFile", "compilerTokenFile", "metadataTokenFile", "executorTokenFile"} {
				if f != missing {
					writeFile(t, filepath.Join(dir, f), "synthetic-"+f+"\n", 0o600)
				}
			}
			body = strings.Replace(body, "  keys:", "  ingestionTokenFile: "+filepath.Join(dir, "ingestionTokenFile")+
				"\n  compilerTokenFile: "+filepath.Join(dir, "compilerTokenFile")+
				"\n  metadataTokenFile: "+filepath.Join(dir, "metadataTokenFile")+
				"\n  executorTokenFile: "+filepath.Join(dir, "executorTokenFile")+"\n  keys:", 1)
			cfg := filepath.Join(dir, "bronzeward.yaml")
			writeFile(t, cfg, body, 0o600)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			err := serveContext(ctx, []string{"-config", cfg}, io.Discard)
			if err == nil || !strings.Contains(err.Error(), "provider."+missing) {
				t.Fatalf("serve: %v; want a refusal naming provider.%s", err, missing)
			}
		})
	}
}

// newerMigration records a migration this binary does not know, as a newer binary's migrate would.
func newerMigration(t *testing.T, x interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}) int {
	t.Helper()
	ms, err := migrate.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	next := len(ms) + 1
	if _, err := x.ExecContext(context.Background(),
		"INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES ($1, 'newer', $2, now())",
		next, strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	return next
}

// On a newer schema that admits it, migrate changes nothing and says which version it found
// (§11 rule 9 item 1); above the floor it refuses.
func TestMigrateCommandOnANewerSchema(t *testing.T) {
	db, dsn := dbtest.Empty(t)
	cfg := configFile(t, dsn)
	if err := runMigrate([]string{"-config", cfg}, io.Discard); err != nil {
		t.Fatal(err)
	}
	next := newerMigration(t, db)
	var out bytes.Buffer
	if err := runMigrate([]string{"-config", cfg}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "applied []\nthe schema is at version " + strconv.Itoa(next) + " and admits this binary"; !strings.HasPrefix(out.String(), want) {
		t.Fatalf("migrate on a newer schema printed %q", out.String())
	}
	if _, err := db.Exec("UPDATE schema_floor SET floor = $1", next); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err := runMigrate([]string{"-config", cfg}, &out)
	if err == nil || !strings.Contains(err.Error(), "floor") || out.Len() != 0 {
		t.Fatalf("migrate below the floor: %v, printed %q", err, out.String())
	}
}

// The command prints the configuration's error as it is, so that error must hold no value of the file.
func TestMigrateCommandHidesAMisplacedConnectionString(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("listen: 127.0.0.1:0\ndatabase: postgres://bw:synthetic@db.example/bw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runMigrate([]string{"-config", path}, &out)
	if err == nil || !strings.Contains(err.Error(), "line 2: cannot unmarshal !!str into config.Database") || strings.Contains(err.Error(), "postg") || out.Len() != 0 {
		t.Fatalf("migrate: %v, printed %q", err, out.String())
	}
}

func TestMigrateCommandTwice(t *testing.T) {
	_, dsn := dbtest.Empty(t)
	cfg := configFile(t, dsn)
	var first, second bytes.Buffer
	if err := runMigrate([]string{"-config", cfg}, &first); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first.String(), "installation epoch ep_") {
		t.Fatalf("first run printed %q", first.String())
	}
	if err := runMigrate([]string{"-config", cfg}, &second); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(second.String(), "applied []") || strings.Contains(second.String(), "installation epoch") {
		t.Fatalf("second run printed %q", second.String())
	}
}

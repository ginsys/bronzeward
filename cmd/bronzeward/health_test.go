package main

// The probes' listener as serve starts it (persistence-api.md §9.5).

import (
	"database/sql"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/database"
)

// withHealth is the configuration file cfg with a health listener on a port of the kernel's choice.
func withHealth(t *testing.T, cfg string) string {
	t.Helper()
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, cfg, string(b)+"health: {listen: 127.0.0.1:0}\n", 0o600)
	return cfg
}

// healthBase is the URL of the health listener serve reports.
func healthBase(t *testing.T, out *addrWriter) string {
	t.Helper()
	var base string
	waitFor(t, "the health line", func() bool {
		_, rest, ok := strings.Cut(out.String(), "health on ")
		addr, _, whole := strings.Cut(rest, "\n")
		base = "http://" + addr
		return ok && whole
	})
	return base
}

// answers is the status of one request, 0 where none was answered.
func answers(method, url string) int {
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return 0
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

// want waits for url to answer status.
func want(t *testing.T, url string, status int) {
	t.Helper()
	got := 0
	for deadline := time.Now().Add(20 * time.Second); got != status; time.Sleep(50 * time.Millisecond) {
		if got = answers(http.MethodGet, url); got != status && time.Now().After(deadline) {
			t.Fatalf("GET %s: %d, want %d", url, got, status)
		}
	}
}

// holdSchemaFloor locks the table the readiness check reads until release is called.
func holdSchemaFloor(t *testing.T, db *sql.DB) (release func()) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.Exec(`LOCK TABLE schema_floor IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := tx.Rollback(); err != nil {
			t.Error(err)
		}
	}
}

// waitForLock waits until a session of db's database waits for a lock.
func waitForLock(t *testing.T, db *sql.DB) {
	t.Helper()
	waitFor(t, "a waiting query", func() bool {
		var n int
		err := db.QueryRow(`SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n)
		return err == nil && n > 0
	})
}

// The database refusing every connection, or holding a schema this binary does not serve, makes the
// server unready and leaves it alive. The health listener has no route of the API, and the API
// listener no /readyz.
func TestServeHealth(t *testing.T) {
	db, dsn, _, _, _ := sweepFixtureDSN(t)
	db.SetMaxIdleConns(0) // the test ends every session of this database, its own with them
	out, stop, ended := startServe(t, withHealth(t, configFile(t, dsn)))
	defer func() {
		stop()
		<-ended
	}()
	var api string
	select {
	case api = <-out.addr:
	case err := <-ended:
		t.Fatalf("serve ended: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve reported no address")
	}
	health := healthBase(t, out)
	want(t, health+"/readyz", http.StatusNoContent)
	want(t, health+"/livez", http.StatusNoContent)
	for _, path := range []string{"/api/v1", "/api/v1/server", "/api/v1/clusters", "/api/v1/recovery"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if got := answers(method, health+path); got != http.StatusNotFound {
				t.Errorf("%s %s on the health listener: %d", method, path, got)
			}
		}
	}
	if got := answers(http.MethodGet, "http://"+api+"/readyz"); got == http.StatusNoContent || got == 0 {
		t.Errorf("/readyz on the API listener: %d", got)
	}

	admin, err := database.Open(t.Context(), os.Getenv("BW_TEST_PG_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(u.Path, "/")
	allow := func(v string) {
		t.Helper()
		mustDB(t, admin, "ALTER DATABASE "+name+" ALLOW_CONNECTIONS "+v)
	}
	allow("false")
	defer allow("true") // the database is dropped with a new connection
	mustDB(t, admin, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1`, name)
	want(t, health+"/readyz", http.StatusServiceUnavailable)
	want(t, health+"/livez", http.StatusNoContent)
	allow("true")
	want(t, health+"/readyz", http.StatusNoContent)

	// A query the database holds is given up, and liveness does not wait for it.
	release := holdSchemaFloor(t, db)
	held := make(chan int, 1)
	go func() { held <- answers(http.MethodGet, health+"/readyz") }()
	waitForLock(t, db)
	if got := answers(http.MethodGet, health+"/livez"); got != http.StatusNoContent || len(held) != 0 {
		t.Errorf("/livez while /readyz is held: %d, /readyz answered first: %t", got, len(held) != 0)
	}
	if got := <-held; got != http.StatusServiceUnavailable {
		t.Errorf("/readyz while the database holds its query: %d", got)
	}
	release()
	want(t, health+"/readyz", http.StatusNoContent)

	// A later release's update raises the floor above this binary (§11 rule 9).
	mustDB(t, db, `INSERT INTO schema_floor (floor) VALUES (1000) ON CONFLICT (singleton) DO UPDATE SET floor = excluded.floor`)
	want(t, health+"/readyz", http.StatusServiceUnavailable)
	want(t, health+"/livez", http.StatusNoContent)
}

// From the signal on, while the API server still drains, the server is alive and not ready.
func TestServeHealthWhileStopping(t *testing.T) {
	db, dsn, _, _, _ := sweepFixtureDSN(t)
	out, stop, ended := startServe(t, withHealth(t, configFile(t, dsn)))
	defer func() {
		stop()
		<-ended
	}()
	var api string
	select {
	case api = <-out.addr:
	case err := <-ended:
		t.Fatalf("serve ended: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve reported no address")
	}
	health := healthBase(t, out)
	want(t, health+"/readyz", http.StatusNoContent)
	// A request whose head has not ended holds the API server's shutdown open.
	conn, err := net.Dial("tcp", api)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET /livez HTTP/1.1\r\n"); err != nil {
		t.Fatal(err)
	}
	want(t, "http://"+api+"/livez", http.StatusNoContent) // accepted after it, so it is accepted too
	// A probe whose database check is under way at the signal answers unready too.
	release := holdSchemaFloor(t, db)
	during := make(chan int, 1)
	go func() { during <- answers(http.MethodGet, health+"/readyz") }()
	waitForLock(t, db)
	stop()
	release()
	if got := <-during; got != http.StatusServiceUnavailable {
		t.Errorf("/readyz checking the database at the signal: %d", got)
	}
	want(t, health+"/readyz", http.StatusServiceUnavailable)
	want(t, health+"/livez", http.StatusNoContent)
}

// A recovery start must be reachable to take its entry, so it is ready before it.
func TestServeHealthDuringARecoveryStart(t *testing.T) {
	_, dsn, _, _, _ := sweepFixtureDSN(t)
	out, stop, ended := startServe(t, withHealth(t, configFile(t, dsn)), "-recovery-start")
	defer func() {
		stop()
		<-ended
	}()
	want(t, healthBase(t, out)+"/readyz", http.StatusNoContent)
}

// Without a health block there is no second listener.
func TestServeWithoutAHealthListener(t *testing.T) {
	_, dsn, _, _, _ := sweepFixtureDSN(t)
	out, stop, ended := startServe(t, configFile(t, dsn))
	defer func() {
		stop()
		<-ended
	}()
	select {
	case addr := <-out.addr:
		want(t, "http://"+addr+"/livez", http.StatusNoContent)
	case err := <-ended:
		t.Fatalf("serve ended: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve reported no address")
	}
	if strings.Contains(out.String(), "health on ") {
		t.Errorf("serve reported %q", out.String())
	}
}

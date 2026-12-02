package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
)

// The two races owed to the scoped roles (ginsys/bronzeward#1346, comment of 2 December 2026): both
// need a grant of clusters, which nothing could write before POST /grants took one, and a way to
// hold a request between two checks. Each holds it on a row the request's transaction must lock, as
// the existing race tests do (env.raced, waitForLockWaits), so the server carries no hook for them.

// §10.6 "The library", T2: the first check of a publication runs before its transaction, and a
// library entry committed between that check and the draft's lock must still be refused for a
// publisher of the draft's cluster. The test holds the draft's row, so the request passes the first
// check and waits for the lock, then commits the entry and releases it. The control is the same
// request with no entry: accepted.
func TestPublicationChecksTheLibraryAgainUnderTheDraftLock(t *testing.T) {
	for _, c := range []struct {
		name  string
		entry bool
	}{{"the control: no library entry", false}, {"an entry written after the first check", true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDraftEnv(t)
			h := d.publisher(options{onPublish: func() {}})
			// Publisher on the draft's cluster only: the mapping gives h-viewer viewer, so the library
			// rule's installation-wide publisher is exactly what is missing.
			d.grant("h-viewer", auth.Publisher, d.cluster)
			who := d.principalOf("h-viewer")
			frv, _ := d.sharedRows("shared", false, 0)

			tx, err := d.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			mustExec(t, tx, `SELECT 1 FROM draft WHERE id = $1 FOR UPDATE`, d.draft)
			if c.entry {
				mustExec(t, tx, `INSERT INTO draft_source_entry (draft, cluster, kind, name, scope, fragment_revision, base)
					VALUES ($1, $2, 'fragment', 'shared', 'library', $3, NULL)`, d.draft, d.cluster, frv)
			}
			answered := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				answered <- d.do(h, call{method: "POST", path: prefix + "/drafts/" + d.draft + "/publications", token: d.human("h-viewer"),
					key: d.key(), ifMatch: d.etag, body: "{}"})
			}()
			waitForLockWaits(t, d.db, 1)
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			rec := <-answered
			ops := count(t, d.db, `SELECT count(*) FROM operation WHERE kind = 'publish'`)
			acts := count(t, d.db, `SELECT count(*) FROM act WHERE principal = $1 AND action = 'draft.publish'`, who)
			if !c.entry {
				if decode[operationBody](t, rec, http.StatusAccepted); ops != 1 || acts != 1 {
					t.Fatalf("the control: %d operations, %d acts", ops, acts)
				}
				return
			}
			doc := roleRefusal(t, rec)
			if doc == nil {
				t.Fatalf("a publisher of the cluster published a draft that holds a library entry: %d %s", rec.Code, rec.Body)
			}
			if fmt.Sprint(doc["roles"]) != "[publisher warden admin]" {
				t.Errorf("the refusal names roles %v; want the publisher floor", doc["roles"])
			}
			if ops != 0 || acts != 0 {
				t.Fatalf("%d operations and %d acts after the refusal", ops, acts)
			}
		})
	}
}

// §10.6 "One lock covers a principal's grants", for a grant of clusters: each transaction that holds
// its actor's principal reads the actor's grants again, judged on the cluster the route first judged.
// h-viewer's role on A comes from a stored grant of A alone, which is revoked while the request
// waits for the principal's lock: the request is refused and writes no act. The control, the same
// request with no revocation, succeeds and records the lowest role that admits it.
func TestScopedGrantReadAgain(t *testing.T) {
	type send func() *httptest.ResponseRecorder
	type actor struct {
		s              *scopedEnv
		grant          string
		control, raced send
	}
	// plans makes two proposed plans of cluster A, which a robot creates.
	plans := func(s *scopedEnv) [2]string {
		var ids [2]string
		for i, k := range []string{"k-scoped-race-plan-a-01234", "k-scoped-race-plan-b-01234"} {
			ids[i] = decode[planBody](t, s.plan(s.robot, k, applyBody(s.target.rel, s.machine, "")), http.StatusCreated).ID
		}
		return ids
	}
	const a, b = "k-scoped-race-control-01", "k-scoped-race-raced-0123"
	for _, c := range []struct {
		name, role string
		build      func(t *testing.T) actor
	}{
		{"an approval on A", "warden", func(t *testing.T) actor {
			s := newScopedEnv(t)
			ids := plans(s)
			g, token := s.grant("h-viewer", auth.Warden, s.cluster), s.human("h-viewer")
			return actor{s, g, func() *httptest.ResponseRecorder { return s.approve(token, a, ids[0]) },
				func() *httptest.ResponseRecorder { return s.approve(token, b, ids[1]) }}
		}},
		{"a cancellation on A", "warden", func(t *testing.T) actor {
			s := newScopedEnv(t)
			ids := plans(s)
			g, token := s.grant("h-viewer", auth.Warden, s.cluster), s.human("h-viewer")
			cancel := func(k, plan string) send {
				return func() *httptest.ResponseRecorder { return s.cancel(token, k, plan, `{"reason":"superseded"}`) }
			}
			return actor{s, g, cancel(a, ids[0]), cancel(b, ids[1])}
		}},
		{"a rule's writing on A", "warden", func(t *testing.T) actor {
			s := newScopedEnv(t)
			g, token := s.grant("h-viewer", auth.Warden, s.cluster), s.human("h-viewer")
			body := `{"cluster":"` + s.cluster + `","operation":"adopt","content":["` + s.fragmentRevision(s.cluster, "base", "cluster") +
				`"],"allWorkers":true,"expiresInSeconds":3600,"reason":"routine"}`
			write := func(k string) send {
				return func() *httptest.ResponseRecorder {
					return s.do(s.api, call{method: "POST", path: prefix + "/approval-rules", token: token, key: k, body: body})
				}
			}
			return actor{s, g, write(a), write(b)}
		}},
		{"a hide of a copy of A", "warden", func(t *testing.T) actor {
			s := newScopedEnv(t)
			g, token := s.grant("h-viewer", auth.Warden, s.cluster), s.human("h-viewer")
			hide := func(k, rev string) send {
				return func() *httptest.ResponseRecorder { return s.do(s.api, hideCall(token, k, rev, "found a value")) }
			}
			return actor{s, g, hide(a, s.applied.ibr), hide(b, s.target.ibr)}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			x := c.build(t)
			who := x.s.principalOf("h-viewer")
			if rec := x.control(); rec.Code/100 != 2 {
				t.Fatalf("control: %d %s", rec.Code, rec.Body)
			}
			var role string
			if err := x.s.db.QueryRow(`SELECT role FROM act WHERE principal = $1 AND via = 'api' ORDER BY seq DESC LIMIT 1`,
				who).Scan(&role); err != nil || role != c.role {
				t.Fatalf("the control's act records %q, %v; want %s", role, err, c.role)
			}
			acts := func() int {
				return count(t, x.s.db, `SELECT count(*) FROM act WHERE principal = $1 AND via = 'api'`, who)
			}
			before := acts()
			wantProblem(t, x.s.raced("h-viewer", x.grant, x.raced), http.StatusForbidden, "forbidden")
			if n := acts(); n != before {
				t.Fatalf("%d acts after the refusal", n-before)
			}
		})
	}
}

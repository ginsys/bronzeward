package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// A grant's revocation (persistence-api.md §10.6 "Routes", T5i, "A revoked grant ends the
// subject's rules").

// grantRevocationSeen is a grant's revocation as a client reads it.
type grantRevocationSeen struct {
	Grant     string    `json:"grant"`
	RevokedBy string    `json:"revokedBy"`
	Role      string    `json:"role"`
	Reason    string    `json:"reason"`
	Act       string    `json:"act"`
	Epoch     string    `json:"epoch"`
	At        time.Time `json:"at"`
}

// revokeGrantCall is tok's revocation of grant g under key.
func revokeGrantCall(tok, key, g string) call {
	return call{method: "POST", path: prefix + "/grants/" + g + "/revocations", token: tok, key: key,
		body: `{"reason":"no longer needed"}`}
}

func TestGrantRevocation(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	admin := e.human("h-recovery")
	old := e.grant("h-viewer", auth.Author)
	newEpoch(t, e.db)
	g := e.grant("h-viewer", auth.Publisher)
	if b, raw := e.identity(e.human("h-viewer")); !slices.Equal(b.Roles, publisherRoles) {
		t.Fatalf("before: %s", raw)
	}
	rec := e.do(e.api, revokeGrantCall(admin, "k-grant-revoke-012345", g))
	b := decode[grantRevocationSeen](t, rec, http.StatusCreated)
	by, subject := e.principalOf("h-recovery"), e.principalOf("h-viewer")
	if b.Grant != g || b.RevokedBy != by || b.Role != "admin" || b.Reason != "no longer needed" || b.Epoch != epoch(t, e.db) ||
		b.At.IsZero() || id.MustHave(b.Act, id.Act) != nil {
		t.Fatalf("answered %+v", b)
	}
	if n := count(t, e.db, `SELECT count(*) FROM role_grant_end r JOIN act a ON a.id = r.act WHERE r.role_grant = $1
			AND r.revoked_by = $2 AND r.role = 'admin' AND a.id = $3 AND a.action = 'grant.revoke' AND a.role = 'admin'
			AND a.principal = $2 AND a.subjects = $4`, g, by, b.Act, []string{g, subject}); n != 1 {
		t.Fatal("no end with its act")
	}
	read := decode[grantSeen](t, e.get(e.api, admin, "/grants/"+g), http.StatusOK)
	if read.State != "revoked" || read.End == nil || read.End.Act != b.Act || !read.End.At.Equal(b.At) {
		t.Fatalf("read %+v", read)
	}
	// The role is gone at the next request.
	if b, raw := e.identity(e.human("h-viewer")); !slices.Equal(b.Roles, viewerRoles) {
		t.Fatalf("after: %s", raw)
	}
	replay := e.do(e.api, revokeGrantCall(admin, "k-grant-revoke-012345", g))
	if r := decode[grantRevocationSeen](t, replay, http.StatusCreated); r != b || replay.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay %+v", r)
	}
	for name, grant := range map[string]string{"a revoked grant": g, "an earlier epoch's grant": old} {
		doc := wantProblem(t, e.do(e.api, revokeGrantCall(admin, "k-grant-again-"+grant, grant)), http.StatusConflict, "conflict")
		if doc["grant"] != grant {
			t.Errorf("%s: %v", name, doc)
		}
	}
	for _, missing := range []string{id.New(id.Grant), "grt_nothing", id.New(id.Machine)} {
		wantProblem(t, e.do(e.api, revokeGrantCall(admin, "k-grant-missing-01234"+missing[:3]+missing[len(missing)-4:], missing)),
			http.StatusNotFound, "not-found")
	}
	live := e.grant("h-viewer", auth.Viewer)
	for _, who := range []string{"h-viewer", "h-approver"} {
		wantProblem(t, e.do(e.api, revokeGrantCall(e.human(who), "k-grant-norole-012345", live)), http.StatusForbidden, "forbidden")
	}
	// A token issued in this epoch: the environment's own ended with the entry.
	service, err := auth.NewStore(e.db, e.cfg).Issue(t.Context(), "grants-service", []auth.Role{auth.Publisher}, nil,
		auth.DefaultExpiry, "h-all", "h-all")
	if err != nil {
		t.Fatal(err)
	}
	if doc := wantProblem(t, e.do(e.api, revokeGrantCall(service.Token, "k-grant-robot-0123456", live)), http.StatusForbidden,
		"forbidden"); doc["humanOnly"] != true {
		t.Errorf("a service: %v", doc)
	}
	blank := revokeGrantCall(admin, "k-grant-blank-0123456", live)
	blank.body = `{"reason":" "}`
	wantProblem(t, e.do(e.api, blank), http.StatusBadRequest, "invalid-request")
	if n := count(t, e.db, `SELECT count(*) FROM act WHERE action = 'grant.revoke' AND via = 'api'`); n != 1 {
		t.Fatalf("%d revocation acts", n)
	}

	// A subject only listed, or revoked, has grants that read subject-revoked: each can be revoked,
	// so that removing the listing brings nothing back.
	listed, gone := e.grant("h-author", auth.Admin), e.grant("h-importer", auth.Admin)
	mustExec(t, e.db, `UPDATE principal SET revoked = true WHERE id = $1`, e.principalOf("h-importer"))
	cfg := e.cfg
	cfg.DeniedSubjects = []config.DeniedSubject{{Iss: e.iss.URL, Sub: "h-author"}}
	denied := newAPI(e.db, auth.NewVerifier(cfg, e.db, auth.Discover(cfg.OIDC)), cfg, deps{}, options{logf: e.logf})
	for i, grant := range []string{listed, gone} {
		decode[grantRevocationSeen](t, e.do(denied, revokeGrantCall(admin, fmt.Sprintf("k-grant-subject-%07d", i), grant)),
			http.StatusCreated)
	}
	if b, raw := e.identity(e.human("h-author")); !slices.Equal(b.Roles, authorRoles) {
		t.Fatalf("unlisted again: %s", raw)
	}
}

// The ends a revoked grant gives its subject's rules. The mapping makes h-approver a warden
// throughout, so no end here is a lost role's.
func TestGrantRevocationEndsRules(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	admin := r.human("h-recovery")
	n := 0
	revokeIt := func(g string) grantRevocationSeen {
		t.Helper()
		n++
		return decode[grantRevocationSeen](t, r.do(r.api, revokeGrantCall(admin, fmt.Sprintf("k-grant-rules-%08d", n), g)),
			http.StatusCreated)
	}
	ruleEnds := func() int { return count(t, r.db, `SELECT count(*) FROM approval_rule_end`) }

	earlier := r.rule("h-approver", nil)
	newEpoch(t, r.db)
	expired, byHand := r.rule("h-approver", nil), r.rule("h-approver", nil)
	mustExec(t, r.db, `ALTER TABLE approval_rule DISABLE TRIGGER immutable_rows`)
	mustExec(t, r.db, `UPDATE approval_rule SET at = clock_timestamp() - interval '2 hours',
		expires_at = clock_timestamp() - interval '1 millisecond' WHERE id = $1`, expired.ID)
	mustExec(t, r.db, `ALTER TABLE approval_rule ENABLE TRIGGER immutable_rows`)
	decode[ruleRevocationBody](t, r.revokeRule(r.api, r.human("h-approver"), r.key(), byHand.ID), http.StatusCreated)
	others := r.rule("h-all", nil)
	rule := r.rule("h-approver", nil)

	// Neither a publisher grant nor a warden grant of another cluster ends a rule.
	revokeIt(r.grant("h-approver", auth.Publisher))
	revokeIt(r.grant("h-approver", auth.Warden, id.New(id.Cluster)))
	if got := ruleEnds(); got != 1 {
		t.Fatalf("%d ends", got)
	}

	// A warden grant ends the rules though the mapping, and a second grant, still give warden.
	second := r.grant("h-approver", auth.Warden)
	g := r.grant("h-approver", auth.Warden)
	end := revokeIt(g)
	if got := ruleEnds(); got != 2 {
		t.Fatalf("%d ends", got)
	}
	if k := count(t, r.db, `SELECT count(*) FROM approval_rule_end e JOIN approval_rule a ON a.id = e.rule
			WHERE e.rule = $1 AND e.cause = 'author-grant-revoked' AND e.role_grant = $2 AND e.revoked_by IS NULL
				AND e.role IS NULL AND e.reason IS NULL AND e.act IS NULL AND e.epoch = a.epoch AND e.at >= $3`,
		rule.ID, g, end.At); k != 1 {
		t.Fatal("no end naming the grant")
	}
	read := r.read(r.api, r.human("h-viewer"), rule.ID)
	if read.State != "revoked" || read.End == nil || read.End.Cause != "author-grant-revoked" || read.End.Grant == nil ||
		*read.End.Grant != g || read.End.RevokedBy != nil || read.End.Role != nil || read.End.Reason != nil || read.End.Act != nil {
		t.Fatalf("the rule reads %+v with end %+v", read, read.End)
	}
	if hand := r.read(r.api, r.human("h-viewer"), byHand.ID); hand.End == nil || hand.End.Cause != "revocation" || hand.End.Grant != nil {
		t.Fatalf("a rule revoked by hand: %+v", hand.End)
	}
	for name, kept := range map[string]struct{ id, state string }{
		"the earlier epoch's": {earlier.ID, "earlier-epoch"}, "the expired": {expired.ID, "expired"},
		"another author's": {others.ID, "active"},
	} {
		if s := r.state(kept.id); s != kept.state {
			t.Errorf("%s rule reads %s; want %s", name, s, kept.state)
		}
	}
	// A rule written afterwards stands: the author is a warden still.
	if s := r.state(r.rule("h-approver", nil).ID); s != "active" {
		t.Fatalf("a rule written after the revocation reads %s", s)
	}
	// So does the second grant's revocation end it, and an admin grant's every later one.
	revokeIt(second)
	if got := ruleEnds(); got != 3 {
		t.Fatalf("%d ends", got)
	}
	third := r.rule("h-approver", nil)
	revokeIt(r.grant("h-approver", auth.Admin))
	if s := r.state(third.ID); s != "revoked" {
		t.Fatalf("after an admin grant's end: %s", s)
	}
	// A grant of the rule's cluster covers it.
	fourth := r.rule("h-approver", nil)
	revokeIt(r.grant("h-approver", auth.Warden, r.cluster))
	if s := r.state(fourth.ID); s != "revoked" {
		t.Fatalf("after the grant of its cluster: %s", s)
	}
}

// §10.6 "Two admins revoking each other": both take the two principal rows in id order, so one
// waits for the other and no deadlock is retried; the second reads its own grant ended and is
// refused.
func TestGrantRevocationOfEachOther(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	var mu sync.Mutex
	var lines []string
	api := e.build(options{logf: func(f string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, fmt.Sprintf(f, args...))
	}})
	// Neither token maps to admin: each is an admin by its stored grant alone.
	mine, theirs := e.grant("h-viewer", auth.Admin), e.grant("h-author", auth.Admin)
	a, b := e.human("h-viewer"), e.human("h-author")
	lower := min(e.principalOf("h-viewer"), e.principalOf("h-author"))
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `SELECT 1 FROM principal WHERE id = $1 FOR UPDATE`, lower)
	answered := make(chan *httptest.ResponseRecorder, 2)
	go func() { answered <- e.do(api, revokeGrantCall(a, "k-grant-each-a-012345", theirs)) }()
	go func() { answered <- e.do(api, revokeGrantCall(b, "k-grant-each-b-012345", mine)) }()
	waitForLockWaits(t, e.db, 2)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	first, second := <-answered, <-answered
	if first.Code > second.Code {
		first, second = second, first
	}
	if first.Code != http.StatusCreated {
		t.Fatalf("%d %s and %d %s", first.Code, first.Body, second.Code, second.Body)
	}
	wantProblem(t, second, http.StatusForbidden, "forbidden")
	if n := count(t, e.db, `SELECT count(*) FROM role_grant_end`); n != 1 {
		t.Fatalf("%d ends", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "deadlock") }) {
		t.Fatalf("a deadlock was retried: %v", lines)
	}
}

// An admin may revoke the one grant that makes them an admin.
func TestGrantRevocationOfOwn(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	own := e.grant("h-viewer", auth.Admin)
	token := e.human("h-viewer")
	decode[grantRevocationSeen](t, e.do(e.api, revokeGrantCall(token, "k-grant-own-012345678", own)), http.StatusCreated)
	wantProblem(t, e.do(e.api, grantCall(token, "k-grant-after-own-012",
		e.grantFor("h-viewer", `"role":"admin","installation":true,"reason":"back"`))), http.StatusForbidden, "forbidden")
}

// §10.6 "Recovery mode and restore": before entry a recovery start serves none of the grant routes,
// and the server's tool writes to the database itself, so its admin can make the entry. The entry
// ends that grant like any other; the tool run again writes one of the new epoch, with which grants
// are written and revoked in recovery mode.
func TestGrantAdminAndRecovery(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	var entered atomic.Int32
	rec := recoveryStart(t, e, &entered)
	// h-viewer's token maps to viewer alone: no mapping and no grant gives it admin.
	token := e.human("h-viewer")
	restored := e.grant("h-publisher", auth.Viewer)
	for _, c := range []call{
		grantCall(e.human("h-recovery"), "k-grant-preentry-0123",
			e.grantFor("h-author", `"role":"viewer","installation":true,"reason":"r"`)),
		revokeGrantCall(e.human("h-recovery"), "k-grant-preentry-4567", restored),
		{method: "GET", path: prefix + "/grants", token: e.human("h-recovery")},
		{method: "GET", path: prefix + "/grants/" + restored, token: e.human("h-recovery")},
	} {
		wantProblem(t, e.do(rec, c), http.StatusConflict, "recovery-mode-active")
	}
	tool := auth.NewStore(e.db, e.cfg)
	first, err := tool.GrantAdmin(t.Context(), "h-viewer", "make the entry", "h-all")
	if err != nil {
		t.Fatal(err)
	}
	decode[entryBody](t, e.do(rec, call{method: "POST", path: path(entryPattern), token: token,
		key: "k-grant-entry-0123456", body: entryBodyText}), http.StatusCreated)
	mapped := e.human("h-recovery")
	if g := decode[grantSeen](t, e.get(rec, mapped, "/grants/"+first.ID), http.StatusOK); g.State != "earlier-epoch" ||
		g.GrantedRole != nil {
		t.Fatalf("after the entry: %+v", g)
	}
	if b, raw := e.identity(token); !slices.Equal(b.Roles, viewerRoles) {
		t.Fatalf("after the entry: %s", raw)
	}
	if _, err := tool.GrantAdmin(t.Context(), "h-viewer", "account for the scopes", "h-all"); err != nil {
		t.Fatal(err)
	}
	// In recovery mode, under the recovery start, writing and revocation are both accepted.
	g := decode[grantSeen](t, e.do(rec, grantCall(token, "k-grant-inrecovery-01",
		e.grantFor("h-author", `"role":"publisher","installation":true,"reason":"publishes the repair"`))), http.StatusCreated)
	decode[grantRevocationSeen](t, e.do(rec, revokeGrantCall(token, "k-grant-inrecovery-23", g.ID)), http.StatusCreated)
}

// §10.6 "One lock covers a principal's grants" against a rule's writing by the subject, in both
// orders. The act-order lock, every transaction's last, holds the first request in its transaction
// with the subject's principal locked. A rule that committed first is ended; one that waited for
// the revocation is refused, its author's warden coming from the revoked grant alone.
func TestGrantRevocationRacesRuleWriting(t *testing.T) {
	t.Parallel()
	for name, ruleFirst := range map[string]bool{"the rule first": true, "the revocation first": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRuleEnv(t)
			g := r.grant("h-viewer", auth.Warden)
			author, admin := r.human("h-viewer"), r.human("h-recovery")
			hold, err := r.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = hold.Rollback() }()
			if err := auth.LockActOrder(t.Context(), hold); err != nil {
				t.Fatal(err)
			}
			written, revoked := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
			body, key := r.body(nil), r.key()
			write := func() { written <- r.write(r.api, author, key, body) }
			revocation := func() { revoked <- r.do(r.api, revokeGrantCall(admin, "k-grant-race-rule-012", g)) }
			if !ruleFirst {
				write, revocation = revocation, write
			}
			go write()
			waitForLockWaits(t, r.db, 1)
			go revocation()
			waitForLockWaits(t, r.db, 2)
			if err := hold.Rollback(); err != nil {
				t.Fatal(err)
			}
			decode[grantRevocationSeen](t, <-revoked, http.StatusCreated)
			rec := <-written
			if !ruleFirst {
				wantProblem(t, rec, http.StatusForbidden, "forbidden")
				if n := count(t, r.db, `SELECT count(*) FROM approval_rule`); n != 0 {
					t.Fatalf("%d rules", n)
				}
				return
			}
			rule := decode[ruleSeen](t, rec, http.StatusCreated)
			if r.ends(rule.ID, "author-grant-revoked") != 1 {
				t.Fatal("the rule written first was not ended")
			}
		})
	}
}

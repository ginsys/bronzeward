package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// ruleSeen is a standing approval rule as a client reads it (persistence-api.md §10.3.3), decoded
// by member name.
type ruleSeen struct {
	ID         string          `json:"id"`
	Cluster    string          `json:"cluster"`
	Operation  string          `json:"operation"`
	Content    []string        `json:"content"`
	AllWorkers bool            `json:"allWorkers"`
	Machines   []string        `json:"machines"`
	Reason     string          `json:"reason"`
	Author     string          `json:"author"`
	Role       string          `json:"role"`
	Epoch      string          `json:"epoch"`
	Act        string          `json:"act"`
	State      string          `json:"state"`
	Window     *ruleWindowSeen `json:"window"`
	At         time.Time
	ExpiresAt  time.Time
	End        *struct {
		Cause     string    `json:"cause"`
		At        time.Time `json:"at"`
		RevokedBy *string   `json:"revokedBy"`
		Role      *string   `json:"role"`
		Reason    *string   `json:"reason"`
		Act       *string   `json:"act"`
		Grant     *string   `json:"grant"`
	} `json:"end"`
}

// ruleEnv is a cluster with one machine, a cluster fragment revision and a library one.
type ruleEnv struct {
	*draftEnv
	frv, library string
	keys         atomic.Int64
}

func newRuleEnv(t *testing.T) *ruleEnv {
	t.Helper()
	d := newDraftEnv(t)
	r := &ruleEnv{draftEnv: d, frv: d.fragmentRevision(d.cluster, "base", "cluster")}
	r.library, _ = d.sharedRows("shared", false, 0)
	return r
}

func (r *ruleEnv) key() string { return "k-rule-0123456789-" + strconv.FormatInt(r.keys.Add(1), 10) }

// body is a rule body that names every worker; extra replaces members, a nil value removing one.
func (r *ruleEnv) body(extra map[string]string) string {
	m := map[string]string{"cluster": `"` + r.cluster + `"`, "operation": `"adopt"`, "content": `["` + r.frv + `"]`,
		"allWorkers": `true`, "expiresInSeconds": `3600`, "reason": `"routine"`}
	for k, v := range extra {
		if v == "" {
			delete(m, k)
			continue
		}
		m[k] = v
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	slices.Sort(names)
	parts := make([]string, len(names))
	for i, k := range names {
		parts[i] = `"` + k + `":` + m[k]
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func (r *ruleEnv) write(h http.Handler, token, k, body string) *httptest.ResponseRecorder {
	return r.do(h, call{method: "POST", path: prefix + "/approval-rules", token: token, key: k, body: body})
}

// rule writes a rule as the human name and returns it.
func (r *ruleEnv) rule(name string, extra map[string]string) ruleSeen {
	r.t.Helper()
	return decode[ruleSeen](r.t, r.write(r.api, r.human(name), r.key(), r.body(extra)), http.StatusCreated)
}

func (r *ruleEnv) revokeRule(h http.Handler, token, k, rule string) *httptest.ResponseRecorder {
	return r.do(h, call{method: "POST", path: prefix + "/approval-rules/" + rule + "/revocations", token: token, key: k,
		body: `{"reason":"no longer wanted"}`})
}

func (r *ruleEnv) read(h http.Handler, token, rule string) ruleSeen {
	r.t.Helper()
	return decode[ruleSeen](r.t, r.do(h, call{method: "GET", path: prefix + "/approval-rules/" + rule, token: token}), http.StatusOK)
}

// state is rule's state as a viewer reads it.
func (r *ruleEnv) state(rule string) string {
	r.t.Helper()
	return r.read(r.api, r.human("h-viewer"), rule).State
}

// mapped is an API over the same database whose role mapping edit changed. It is built on the
// test's goroutine, before any request runs concurrently.
func (r *ruleEnv) mapped(o options, edit func(*config.Roles)) *API {
	cfg := r.cfg
	edit(&r.cfg.Roles)
	a := r.build(o)
	r.cfg = cfg
	return a
}

// demoteApprovers maps the wardens' group to viewer alone.
func demoteApprovers(m *config.Roles) {
	m.Warden, m.Viewer = wholeInstallation("bw-nobody"), wholeInstallation("bw-viewers", "bw-approvers")
}

// roleless is an API where a token of a warden authenticates without the role, as a viewer
// (§10.3.3 "A lost role").
func (r *ruleEnv) roleless(o options) *API { return r.mapped(o, demoteApprovers) }

// ends counts the recorded ends of rule with cause.
func (r *ruleEnv) ends(rule, cause string) int {
	r.t.Helper()
	return count(r.t, r.db, `SELECT count(*) FROM approval_rule_end WHERE rule = $1 AND cause = $2`, rule, cause)
}

func TestApprovalRuleWriteAndRead(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	k := r.key()
	body := r.body(map[string]string{"operation": `"apply-config"`, "content": `["` + r.frv + `","` + r.library + `"]`,
		"allWorkers": "", "machines": `["` + r.machine + `"]`})
	rec := r.write(r.api, r.human("h-approver"), k, body)
	got := decode[ruleSeen](t, rec, http.StatusCreated)
	if id.MustHave(got.ID, "rul") != nil || rec.Header().Get("Location") != prefix+"/approval-rules/"+got.ID {
		t.Fatalf("identifier %q, Location %q", got.ID, rec.Header().Get("Location"))
	}
	author := r.principalOf("h-approver")
	if got.Cluster != r.cluster || got.Operation != "apply-config" || !slices.Equal(got.Content, []string{r.frv, r.library}) ||
		got.AllWorkers || !slices.Equal(got.Machines, []string{r.machine}) || got.Reason != "routine" || got.Author != author ||
		got.Role != "warden" || got.Epoch != epoch(t, r.db) || got.State != "active" || got.End != nil ||
		got.ExpiresAt.Sub(got.At) != time.Hour {
		t.Fatalf("%s", rec.Body)
	}
	for _, member := range []string{`"end":null`, `"allWorkers":false`} {
		if !strings.Contains(rec.Body.String(), member) {
			t.Errorf("the answer lacks %s: %s", member, rec.Body)
		}
	}
	if n := count(t, r.db, `SELECT count(*) FROM act WHERE id = $1 AND principal = $2 AND role = 'warden'
		AND action = 'approval-rule.write' AND subjects = ARRAY[$3]`, got.Act, author, got.ID); n != 1 {
		t.Fatalf("%d acts for the writing", n)
	}
	// A repeat under the same key answers the same rule and writes none.
	again := r.write(r.api, r.human("h-approver"), k, body)
	if again.Code != http.StatusCreated || again.Body.String() != rec.Body.String() {
		t.Fatalf("replay: %d %s", again.Code, again.Body)
	}
	if n := count(t, r.db, `SELECT count(*) FROM approval_rule`); n != 1 {
		t.Fatalf("%d rules after a replay", n)
	}
	all := r.rule("h-all", nil)
	if !all.AllWorkers || all.Machines != nil {
		t.Fatalf("an all-workers rule: %+v", all)
	}
	read := r.read(r.api, r.human("h-viewer"), got.ID)
	if read.ID != got.ID || read.State != "active" || read.ExpiresAt != got.ExpiresAt {
		t.Fatalf("read %+v", read)
	}
	wantProblem(t, r.do(r.api, call{method: "GET", path: prefix + "/approval-rules/" + id.New("rul"), token: r.human("h-viewer")}),
		http.StatusNotFound, "not-found")
}

func TestApprovalRuleWriteRefusals(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	other := r.createCluster(r.api, r.human("h-importer"), "k-cluster-other-0123456")
	foreign := r.fragmentRevision(other, "other", "cluster")
	rec := r.do(r.api, machineCall(r.human("h-importer"), "k-machine-other-0123456", other, "1b5a6c1e-2f3d-4e5f-8a9b-0c1d2e3f4a5b"))
	foreignMachine := decode[machineBody](t, rec, http.StatusCreated).ID
	many := func(n int, p id.Prefix) string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = `"` + id.New(p) + `"`
		}
		return "[" + strings.Join(ids, ",") + "]"
	}
	machines := func(list string) map[string]string { return map[string]string{"allWorkers": "", "machines": list} }
	for name, extra := range map[string]map[string]string{
		"a revision of another cluster": {"content": `["` + foreign + `"]`},
		"an unknown revision":           {"content": many(1, id.FragmentRevision)},
		"an unknown profile revision":   {"content": many(1, id.ProfileRevision)},
		"a content item of no revision": {"content": `["` + r.machine + `"]`},
		"a repeated revision":           {"content": `["` + r.frv + `","` + r.frv + `"]`},
		"no content":                    {"content": `[]`},
		"content absent":                {"content": ""},
		"257 content items":             {"content": many(257, id.FragmentRevision)},
		"a machine of another cluster":  machines(`["` + foreignMachine + `"]`),
		"an unknown machine":            machines(many(1, id.Machine)),
		"a repeated machine":            machines(`["` + r.machine + `","` + r.machine + `"]`),
		"no machine":                    machines(`[]`),
		"257 machines":                  machines(many(257, id.Machine)),
		"both selectors":                {"machines": `["` + r.machine + `"]`},
		"false beside machines":         {"allWorkers": `false`, "machines": `["` + r.machine + `"]`},
		"neither selector":              {"allWorkers": ""},
		"allWorkers false alone":        {"allWorkers": `false`},
		"no expiry":                     {"expiresInSeconds": ""},
		"an expiry of 0":                {"expiresInSeconds": `0`},
		"an expiry past 30 days":        {"expiresInSeconds": `2592001`},
		"a blank reason":                {"reason": `"  "`},
		"a reason of 1025 octets":       {"reason": `"` + strings.Repeat("a", 1025) + `"`},
		"no operation":                  {"operation": ""},
		"another operation":             {"operation": `"upgrade"`},
		"no cluster":                    {"cluster": ""},
	} {
		got, _ := problem(t, r.write(r.api, r.human("h-approver"), r.key(), r.body(extra)))
		if got != "validation-failed" {
			t.Errorf("%s: %s", name, got)
		}
	}
	wantProblem(t, r.write(r.api, r.human("h-approver"), r.key(), r.body(map[string]string{"cluster": `"` + id.New(id.Cluster) + `"`})),
		http.StatusNotFound, "not-found")
	for name, tok := range map[string]string{"automation": r.robot, "h-author": r.human("h-author"), "h-publisher": r.human("h-publisher")} {
		wantProblem(t, r.write(r.api, tok, r.key(), r.body(nil)), http.StatusForbidden, "forbidden")
		if t.Failed() {
			t.Fatalf("refused as %s", name)
		}
	}
	if n := count(t, r.db, `SELECT count(*) FROM approval_rule`); n != 0 {
		t.Fatalf("%d rules written by refused requests", n)
	}
	// The limits themselves are accepted.
	r.rule("h-approver", map[string]string{"expiresInSeconds": `1`, "reason": `"` + strings.Repeat("a", 1024) + `"`})
	r.rule("h-approver", map[string]string{"expiresInSeconds": `2592000`})
}

func TestApprovalRuleRevocationAndStates(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	revoker := r.principalOf("h-all")
	revoked := r.rule("h-approver", map[string]string{"expiresInSeconds": `1`})
	expired := r.rule("h-approver", map[string]string{"expiresInSeconds": `1`})
	active := r.rule("h-approver", nil)
	time.Sleep(1100 * time.Millisecond)
	if s := r.state(expired.ID); s != "expired" {
		t.Fatalf("an expired rule reads %s", s)
	}
	// An expired rule is still revocable, and revoked comes first.
	k := r.key()
	rec := r.revokeRule(r.api, r.human("h-all"), k, revoked.ID)
	b := decode[struct {
		Rule, RevokedBy, Role, Reason, Act, Epoch string
		At                                        time.Time
	}](t, rec, http.StatusCreated)
	if b.Rule != revoked.ID || b.RevokedBy != revoker || b.Role != "warden" || b.Reason != "no longer wanted" || b.Epoch != epoch(t, r.db) {
		t.Fatalf("%s", rec.Body)
	}
	got := r.read(r.api, r.human("h-viewer"), revoked.ID)
	if got.State != "revoked" || got.End == nil || got.End.Cause != "revocation" || *got.End.RevokedBy != revoker ||
		*got.End.Role != "warden" || *got.End.Reason != "no longer wanted" || *got.End.Act != b.Act || !got.End.At.Equal(b.At) {
		t.Fatalf("%+v %+v", got, got.End)
	}
	if n := count(t, r.db, `SELECT count(*) FROM act WHERE id = $1 AND principal = $2 AND action = 'approval-rule.revoke'
		AND subjects = ARRAY[$3]`, b.Act, revoker, revoked.ID); n != 1 {
		t.Fatalf("%d acts for the revocation", n)
	}
	if again := r.revokeRule(r.api, r.human("h-all"), k, revoked.ID); again.Code != http.StatusCreated || again.Body.String() != rec.Body.String() {
		t.Fatalf("replay: %d %s", again.Code, again.Body)
	}
	wantProblem(t, r.revokeRule(r.api, r.human("h-approver"), r.key(), revoked.ID), http.StatusConflict, "conflict")
	wantProblem(t, r.revokeRule(r.api, r.human("h-approver"), r.key(), id.New("rul")), http.StatusNotFound, "not-found")
	wantProblem(t, r.revokeRule(r.api, r.robot, r.key(), active.ID), http.StatusForbidden, "forbidden")
	wantProblem(t, r.revokeRule(r.api, r.human("h-publisher"), r.key(), active.ID), http.StatusForbidden, "forbidden")
	wantProblem(t, r.do(r.api, call{method: "POST", path: prefix + "/approval-rules/" + active.ID + "/revocations",
		token: r.human("h-approver"), key: r.key(), body: `{"reason":" "}`}), http.StatusBadRequest, "invalid-request")

	// An earlier epoch comes before expiry, and the rule is still revocable.
	newEpoch(t, r.db)
	for _, rule := range []string{expired.ID, active.ID} {
		if s := r.state(rule); s != "earlier-epoch" {
			t.Fatalf("a rule of an earlier epoch reads %s", s)
		}
	}
	fresh := r.rule("h-approver", nil)
	list := func(query string) []string {
		out := decode[listPage[ruleSeen]](t, r.do(r.api, call{method: "GET", path: prefix + "/approval-rules" + query,
			token: r.human("h-viewer")}), http.StatusOK)
		ids := []string{}
		for _, it := range out.Items {
			ids = append(ids, it.ID)
		}
		return ids
	}
	sorted := func(ids ...string) []string { slices.Sort(ids); return ids }
	for query, want := range map[string][]string{
		"":                                   sorted(revoked.ID, expired.ID, active.ID, fresh.ID),
		"?state=active":                      {fresh.ID},
		"?state=revoked":                     {revoked.ID},
		"?state=earlier-epoch":               sorted(expired.ID, active.ID),
		"?state=expired":                     {},
		"?cluster=" + r.cluster:              sorted(revoked.ID, expired.ID, active.ID, fresh.ID),
		"?cluster=" + id.New(id.Cluster):     {},
		"?state=active&cluster=" + r.cluster: {fresh.ID},
	} {
		if got := list(query); !slices.Equal(got, want) {
			t.Errorf("%q: %v; want %v", query, got, want)
		}
	}
	first := decode[listPage[ruleSeen]](t, r.do(r.api, call{method: "GET", path: prefix + "/approval-rules?limit=3",
		token: r.human("h-viewer")}), http.StatusOK)
	if len(first.Items) != 3 || first.Next == "" || len(list("?limit=3&cursor="+first.Next)) != 1 {
		t.Fatalf("paging: %d items, next %q", len(first.Items), first.Next)
	}
	for _, query := range []string{"?state=gone", "?cluster=x", "?machine=" + r.machine} {
		wantProblem(t, r.do(r.api, call{method: "GET", path: prefix + "/approval-rules" + query, token: r.human("h-viewer")}),
			http.StatusBadRequest, "invalid-request")
	}
	decode[struct{}](t, r.revokeRule(r.api, r.human("h-all"), r.key(), active.ID), http.StatusCreated)
	if s := r.state(active.ID); s != "revoked" {
		t.Fatalf("a revoked rule of an earlier epoch reads %s", s)
	}
}

// An author whose identity is revoked, or listed in deniedSubjects, has rules that read revoked
// with no recorded end.
func TestApprovalRuleAuthorRevokedOrDenied(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	byRevoked := r.rule("h-approver", nil)
	byDenied := r.rule("h-all", nil)
	revocationOf(t, revoke(r.env, r.human("h-recovery"), r.key(), `{"identity":"`+byRevoked.Author+`","reason":"left"}`))
	r.cfg.DeniedSubjects = []config.DeniedSubject{{Iss: r.iss.URL, Sub: "h-all"}}
	r.api = r.build(options{})
	for _, rule := range []string{byRevoked.ID, byDenied.ID} {
		got := r.read(r.api, r.human("h-viewer"), rule)
		if got.State != "revoked" || got.End != nil {
			t.Errorf("%s reads %s, end %+v", rule, got.State, got.End)
		}
	}
	out := decode[listPage[ruleSeen]](t, r.do(r.api, call{method: "GET", path: prefix + "/approval-rules?state=revoked",
		token: r.human("h-viewer")}), http.StatusOK)
	if len(out.Items) != 2 {
		t.Fatalf("%d rules read revoked; want 2", len(out.Items))
	}
	// Either may still be revoked by hand, by a warden who is neither.
	third := r.mapped(options{}, func(m *config.Roles) { m.Warden = wholeInstallation("bw-approvers", "bw-recovery") })
	decode[struct{}](t, r.revokeRule(third, r.human("h-recovery"), r.key(), byDenied.ID), http.StatusCreated)
}

// §10.3.3 "A lost role": a request of the author without warden ends the author's active rules of
// the current epoch, a read or a refused request included; nothing else does.
func TestApprovalRuleLostRole(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	var taken atomic.Int64
	lost := r.roleless(options{beforeLostRole: func() error { taken.Add(1); return nil }})
	other := r.rule("h-all", nil)
	acts := func() int { return count(t, r.db, `SELECT count(*) FROM act`) }
	wantProblem(t, r.do(lost, call{method: "GET", path: prefix + "/nowhere", token: r.human("h-viewer")}), http.StatusNotFound, "not-found")
	r.read(lost, r.human("h-viewer"), other.ID)
	r.read(lost, r.human("h-approver"), other.ID) // a warden with a row to come and no rule
	r.read(lost, r.robot, other.ID)
	if n := taken.Load(); n != 0 {
		t.Fatalf("%d locking transactions for callers with no rule", n)
	}
	for name, request := range map[string]func() *httptest.ResponseRecorder{
		"a read": func() *httptest.ResponseRecorder {
			return r.do(lost, call{method: "GET", path: prefix + "/acts", token: r.human("h-approver")})
		},
		"a refused write": func() *httptest.ResponseRecorder {
			return r.write(lost, r.human("h-approver"), r.key(), r.body(nil))
		},
		"an unknown path": func() *httptest.ResponseRecorder {
			return r.do(lost, call{method: "GET", path: prefix + "/nowhere", token: r.human("h-approver")})
		},
		"a request with no idempotency key": func() *httptest.ResponseRecorder {
			return r.do(lost, call{method: "POST", path: prefix + "/drafts", token: r.human("h-approver"), body: `{}`})
		},
	} {
		first, second := r.rule("h-approver", nil), r.rule("h-approver", nil)
		r.read(r.api, r.human("h-approver"), first.ID) // with the role: no end
		if s := r.state(first.ID); s != "active" {
			t.Fatalf("%s: before it, %s", name, s)
		}
		before, n := acts(), taken.Load()
		rec := request()
		if rec.Code == http.StatusServiceUnavailable {
			t.Fatalf("%s: %s", name, rec.Body)
		}
		if taken.Load() != n+1 || acts() != before {
			t.Fatalf("%s: %d locking transactions, %d new acts", name, taken.Load()-n, acts()-before)
		}
		for _, rule := range []ruleSeen{first, second} {
			got := r.read(r.api, r.human("h-viewer"), rule.ID)
			if got.State != "revoked" || got.End == nil || got.End.Cause != "author-role-lost" || got.End.RevokedBy != nil ||
				got.End.Role != nil || got.End.Reason != nil || got.End.Act != nil || got.End.At.Before(rule.At) {
				t.Fatalf("%s: %s reads %s %+v", name, rule.ID, got.State, got.End)
			}
		}
		wantProblem(t, r.revokeRule(r.api, r.human("h-all"), r.key(), first.ID), http.StatusConflict, "conflict")
		request()
		if taken.Load() != n+1 {
			t.Fatalf("%s: a second request took a locking transaction with nothing to end", name)
		}
	}
	if s := r.state(other.ID); s != "active" {
		t.Fatalf("another author's rule reads %s", s)
	}
}

// §10.3.3 and §10.3.4: the role is lost when the effective roles lack warden. A token granted only
// admin keeps its rules, since admin includes warden; one granted only publisher ends them.
func TestApprovalRuleLostRoleUnderTheLadder(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	rule := r.rule("h-approver", nil)
	granted := func(only func(*config.Roles)) {
		t.Helper()
		a := r.mapped(options{}, only)
		if rec := r.do(a, call{method: "GET", path: prefix + "/acts", token: r.human("h-approver")}); rec.Code != http.StatusOK {
			t.Fatalf("the author's read: %d %s", rec.Code, rec.Body)
		}
	}
	granted(func(m *config.Roles) {
		m.Warden, m.Admin = wholeInstallation("bw-nobody"), wholeInstallation("bw-approvers")
	})
	if s := r.state(rule.ID); s != "active" {
		t.Fatalf("after a request granted only admin, the rule reads %s; want active", s)
	}
	granted(func(m *config.Roles) {
		m.Warden, m.Publisher = wholeInstallation("bw-nobody"), wholeInstallation("bw-publishers", "bw-approvers")
	})
	if n := r.ends(rule.ID, "author-role-lost"); n != 1 {
		t.Fatalf("after a request granted only publisher: %d ends; want 1", n)
	}
}

// An expired rule and one of an earlier epoch are not active, so the lost role records no end.
func TestApprovalRuleLostRoleLeavesInactive(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	var taken atomic.Int64
	lost := r.roleless(options{beforeLostRole: func() error { taken.Add(1); return nil }})
	expired := r.rule("h-approver", map[string]string{"expiresInSeconds": `1`})
	time.Sleep(1100 * time.Millisecond)
	r.read(lost, r.human("h-approver"), expired.ID)
	old := r.rule("h-approver", nil)
	newEpoch(t, r.db)
	r.read(lost, r.human("h-approver"), old.ID)
	if n := count(t, r.db, `SELECT count(*) FROM approval_rule_end`); n != 0 || taken.Load() != 0 {
		t.Fatalf("%d ends, %d locking transactions", n, taken.Load())
	}
}

// A lost role that cannot be recorded refuses the request (503), and the next request records it.
func TestApprovalRuleLostRoleFails(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	rule := r.rule("h-approver", nil)
	failing := r.roleless(options{beforeLostRole: func() error { return errors.New("synthetic failure") }})
	wantProblem(t, r.do(failing, call{method: "GET", path: prefix + "/acts", token: r.human("h-approver")}),
		http.StatusServiceUnavailable, "dependency-unavailable")
	if s := r.state(rule.ID); s != "active" {
		t.Fatalf("after a failed record, %s", s)
	}
	r.read(r.roleless(options{}), r.human("h-approver"), rule.ID)
	if r.ends(rule.ID, "author-role-lost") != 1 {
		t.Fatal("the next request recorded no end")
	}
}

// hold sends request through an API whose transaction waits before its COMMIT and returns once it
// is there, failing the test if the request answers first. The returned function lets it commit and
// returns its answer.
func (r *ruleEnv) hold(request func(h http.Handler) *httptest.ResponseRecorder) (commit func() *httptest.ResponseRecorder) {
	r.t.Helper()
	reached, gate := make(chan struct{}), make(chan struct{})
	open := sync.OnceFunc(func() { close(gate) })
	r.t.Cleanup(open) // a test that fails while it is held lets it end
	a := r.build(options{beforeCommit: func(int) error {
		close(reached)
		<-gate
		return nil
	}})
	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() { answered <- request(a) }()
	select {
	case <-reached:
	case rec := <-answered:
		r.t.Fatalf("answered before its COMMIT: %d %s", rec.Code, rec.Body)
	}
	return func() *httptest.ResponseRecorder {
		open()
		return <-answered
	}
}

// §10.3.3 "Locks and checks": the lost role locks the author's principal FOR UPDATE, so a rule
// being written under that principal's share lock commits first and is ended.
func TestApprovalRuleLostRoleWaitsForARuleBeingWritten(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	committed := r.rule("h-approver", nil)
	token, lost, body := r.human("h-approver"), r.roleless(options{}), r.body(nil)
	commit := r.hold(func(h http.Handler) *httptest.ResponseRecorder {
		return r.write(h, token, "k-rule-held-0123456789", body)
	})
	read := make(chan *httptest.ResponseRecorder, 1)
	go func() { read <- r.do(lost, call{method: "GET", path: prefix + "/acts", token: token}) }()
	waitForLockWaits(t, r.db, 1)
	late := decode[ruleSeen](t, commit(), http.StatusCreated)
	if rec := <-read; rec.Code != http.StatusOK {
		t.Fatalf("the read: %d %s", rec.Code, rec.Body)
	}
	for _, rule := range []string{committed.ID, late.ID} {
		if r.ends(rule, "author-role-lost") != 1 {
			t.Errorf("%s has no lost-role end", rule)
		}
	}
}

// A transaction of the author writes its act after the act-order lock, and the act's reference to
// the author's principal must not wait on the lost role (§5 rule 5): the lost role may be waiting
// for a rule held by a revocation that itself waits for the act-order lock.
func TestApprovalRuleLostRoleLetsTheAuthorsActIn(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	rule := r.rule("h-all", nil)
	holder, err := r.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback() }()
	mustExec(t, holder, `SELECT 1 FROM approval_rule WHERE id = $1 FOR UPDATE`, rule.ID) // as a revocation holds it
	token, lost := r.human("h-all"), r.roleless(options{})
	read := make(chan *httptest.ResponseRecorder, 1)
	go func() { read <- r.do(lost, call{method: "GET", path: prefix + "/acts", token: token}) }()
	waitForLockWaits(t, r.db, 1)
	created := make(chan *httptest.ResponseRecorder, 1)
	go func() { created <- r.do(r.api, clusterCall(token, "k-cluster-lost-0123456")) }()
	select {
	case rec := <-created:
		if rec.Code != http.StatusCreated {
			t.Fatalf("the author's act: %d %s", rec.Code, rec.Body)
		}
	case <-time.After(10 * time.Second):
		_ = holder.Rollback()
		t.Fatal("the author's act waited on the lost role")
	}
	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	if rec := <-read; rec.Code != http.StatusOK {
		t.Fatalf("the read: %d %s", rec.Code, rec.Body)
	}
	if r.ends(rule.ID, "author-role-lost") != 1 {
		t.Fatal("the rule has no lost-role end")
	}
}

// The author with no committed rule: the read that finds nothing takes no lock, so a rule being
// written then stands until the author's next request without the role.
func TestApprovalRuleWrittenAfterTheLostRoleRead(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	r.principalOf("h-approver")
	token, lost, body := r.human("h-approver"), r.roleless(options{}), r.body(nil)
	commit := r.hold(func(h http.Handler) *httptest.ResponseRecorder {
		return r.write(h, token, "k-rule-held-0123456789", body)
	})
	if rec := r.do(lost, call{method: "GET", path: prefix + "/acts", token: token}); rec.Code != http.StatusOK {
		t.Fatalf("the read: %d %s", rec.Code, rec.Body)
	}
	late := decode[ruleSeen](t, commit(), http.StatusCreated)
	if s := r.state(late.ID); s != "active" {
		t.Fatalf("the rule written after the read reads %s", s)
	}
	r.read(lost, token, late.ID)
	if r.ends(late.ID, "author-role-lost") != 1 {
		t.Fatal("the next request did not end it")
	}
}

// The lost role locks the author's rules FOR UPDATE, so it waits for a revocation holding one and
// records no second end.
func TestApprovalRuleLostRoleWaitsForARevocation(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	rule := r.rule("h-approver", nil)
	by, author, lost := r.human("h-all"), r.human("h-approver"), r.roleless(options{})
	commit := r.hold(func(h http.Handler) *httptest.ResponseRecorder {
		return r.revokeRule(h, by, "k-rule-held-0123456789", rule.ID)
	})
	read := make(chan *httptest.ResponseRecorder, 1)
	go func() { read <- r.do(lost, call{method: "GET", path: prefix + "/acts", token: author}) }()
	waitForLockWaits(t, r.db, 1)
	decode[struct{}](t, commit(), http.StatusCreated)
	if rec := <-read; rec.Code != http.StatusOK {
		t.Fatalf("the read: %d %s", rec.Code, rec.Body)
	}
	if r.ends(rule.ID, "revocation") != 1 || r.ends(rule.ID, "author-role-lost") != 0 {
		t.Fatal("the revocation is not the one end")
	}
}

// A revocation locks the rule FOR UPDATE and reads its end afterwards, so a second one waits and is
// refused.
func TestApprovalRuleSecondRevocationWaits(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	rule := r.rule("h-approver", nil)
	a, b := r.human("h-all"), r.human("h-approver")
	commit := r.hold(func(h http.Handler) *httptest.ResponseRecorder {
		return r.revokeRule(h, a, "k-rule-held-0123456789", rule.ID)
	})
	two := make(chan *httptest.ResponseRecorder, 1)
	go func() { two <- r.revokeRule(r.api, b, "k-rule-next-0123456789", rule.ID) }()
	waitForLockWaits(t, r.db, 1)
	decode[struct{}](t, commit(), http.StatusCreated)
	wantProblem(t, <-two, http.StatusConflict, "conflict")
}

// §12.2: a recovery start refuses writing a rule before its entry and after it, as an approval; a
// revocation is served after it. Before the entry a lost role records nothing.
func TestApprovalRuleRecoveryStart(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	rule := r.rule("h-approver", nil)
	var entered atomic.Int32
	rec := recoveryStart(t, r.env, &entered)
	wantProblem(t, r.write(rec, r.human("h-approver"), r.key(), r.body(nil)), http.StatusConflict, "recovery-mode-active")
	cfg := r.cfg
	demoteApprovers(&r.cfg.Roles)
	demoted := recoveryStart(t, r.env, &entered)
	r.cfg = cfg
	wantProblem(t, r.do(demoted, call{method: "GET", path: prefix + "/acts", token: r.human("h-approver")}),
		http.StatusConflict, "recovery-mode-active")
	if n := count(t, r.db, `SELECT count(*) FROM approval_rule_end`); n != 0 {
		t.Fatalf("%d ends recorded before the entry", n)
	}
	if e := r.do(rec, call{method: "POST", path: prefix + "/recovery/entries", token: r.human("h-recovery"), key: r.key(),
		body: entryBodyText}); e.Code != http.StatusCreated {
		t.Fatalf("entry: %d %s", e.Code, e.Body)
	}
	wantProblem(t, r.write(rec, r.human("h-approver"), r.key(), r.body(nil)), http.StatusConflict, "recovery-mode-active")
	decode[struct{}](t, r.revokeRule(rec, r.human("h-approver"), r.key(), rule.ID), http.StatusCreated)
}

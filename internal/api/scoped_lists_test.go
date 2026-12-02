package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// Lists and other clusters' names (persistence-api.md §10.6 "Reads and lists", "Other clusters'
// names"). A list holds only the rows of the clusters its reader may read, each page filled from
// them. The person is h-viewer minted without the group that maps to viewer, so every row seen or
// withheld is the grants'. The expected rows of each list are read from the tables by a statement of
// the test's own, never from the handler.

// twoClusters is two clusters of one database, each with machines, drafts, releases, operations,
// assignments, a cluster fragment and profile, a plan, an approval rule and an ingestion, and the
// library's shared fragment and profile.
type twoClusters struct{ a, b *planEnv }

func newTwoClusters(t *testing.T) *twoClusters {
	t.Helper()
	const worker, control = "machine:\n  type: worker\n  token: <redacted:schema>\n", "machine:\n  type: controlplane\n  token: <redacted:schema>\n"
	a := newPlanEnv(t)
	b := newPlanEnvOn(newDraftEnvOn(a.env, "b-"), "b-", worker, control)
	for _, p := range []*planEnv{a, b} {
		tag := p.cluster[3:9]
		apply := applyBody(p.target.rel, p.machine, "")
		plan := decode[planBody](t, p.plan(p.robot, "k-lists-plan-"+tag+"-0123456789", apply), http.StatusCreated)
		decode[approvalBody](t, p.approve(p.human("h-approver"), "k-lists-approve-"+tag+"-012345", plan.ID), http.StatusCreated)
		p.commitAs(t, plan.ID) // the plan's operation, which the operations list holds and its machine filter reads
		frv := p.fragmentRevision(p.cluster, "base", "cluster")
		decode[ruleSeen](t, p.do(p.api, call{method: "POST", path: prefix + "/approval-rules", token: p.human("h-approver"),
			key: "k-lists-rule-" + tag + "-0123456789", body: `{"cluster":"` + p.cluster + `","operation":"adopt","content":["` + frv +
				`"],"allWorkers":true,"expiresInSeconds":3600,"reason":"routine"}`}), http.StatusCreated)
		claim := id.New(id.Ingestion)
		mustExec(t, p.db, `INSERT INTO staging_claim (id, mode, state, owner, owner_gen, owner_epoch, lease_until, expires_at,
			principal, idempotency_key, cluster, machine, kind, created_at)
			SELECT $1, 'transient', 'held', 'run/1/start', 1, epoch, now() + interval '1 minute', now() + interval '1 hour',
			$2, $3, $4, $5, 'import', now() FROM installation_state`, claim, p.principalOf("h-importer"),
			"k-lists-claim-"+tag+"-0123", p.cluster, p.machine)
		// An import's claim has exactly one ingest operation (it is what the ingestion reads).
		mustExec(t, p.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch, lease_until, draft,
				draft_revision, ingestion, created_by, created_by_kind, created_role, created_at)
			SELECT $1, 'ingest', 'running', epoch, 'run/1/ingest', 1, epoch, now() + interval '1 minute', $2, 1, $3, $4, 'human',
				'warden', now() FROM installation_state`, id.New(id.Operation), p.draft, claim, p.principalOf("h-importer"))
		p.profileHead("reads", 1)
	}
	sfrv, sprv := id.New(id.FragmentRevision), id.New(id.ProfileRevision)
	mustExec(t, a.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, NULL, 'shared-lists', 'override', 'machine: {}', $2, '[]', now())`, sfrv, a.seed)
	mustExec(t, a.db, `INSERT INTO fragment (id, cluster, scope, name, layer, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, NULL, 'library', 'shared-lists', 'override', $2, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, id.New(id.Fragment), sfrv)
	mustExec(t, a.db, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, NULL, 'shared-lists', $2, now())`,
		sprv, a.seed)
	mustExec(t, a.db, `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, NULL, 'library', 'shared-lists', $2, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, id.New(id.Profile), sprv)
	return &twoClusters{a, b}
}

// listCases are the lists and, for each, the statement that reads the identifiers of one cluster's
// rows ($1), and the one that reads the rows of no cluster, for the lists that hold shared heads.
var listCases = []struct{ path, ofCluster, shared string }{
	{"/clusters", `SELECT id FROM cluster WHERE id = $1`, ""},
	{"/machines", `SELECT id FROM machine WHERE cluster = $1`, ""},
	{"/drafts", `SELECT id FROM draft WHERE cluster = $1`, ""},
	{"/ingestions", `SELECT id FROM staging_claim WHERE cluster = $1`, ""},
	{"/releases", `SELECT id FROM release WHERE cluster = $1`, ""},
	{"/plans", `SELECT id FROM plan WHERE cluster = $1`, ""},
	{"/operations", `SELECT o.id FROM operation o WHERE coalesce(o.cluster, (SELECT d.cluster FROM draft d WHERE d.id = o.draft)) = $1`, ""},
	{"/approval-rules", `SELECT id FROM approval_rule WHERE cluster = $1`, ""},
	{"/assignments", `SELECT id FROM assignment WHERE cluster = $1`, ""},
	{"/fragments", `SELECT id FROM fragment WHERE cluster = $1`, `SELECT id FROM fragment WHERE cluster IS NULL`},
	{"/profiles", `SELECT id FROM profile WHERE cluster = $1`, `SELECT id FROM profile WHERE cluster IS NULL`},
}

// idsOf reads the identifiers a statement of the test names, sorted.
func (tc *twoClusters) idsOf(query string, args ...any) []string {
	tc.a.t.Helper()
	rows, err := tc.a.db.Query(query, args...)
	if err != nil {
		tc.a.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			tc.a.t.Fatal(err)
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// expected is the rows of the clusters on a list, and the shared ones where the list holds them.
func (tc *twoClusters) expected(i int, clusters ...string) []string {
	c := listCases[i]
	var out []string
	for _, cl := range clusters {
		out = append(out, tc.idsOf(c.ofCluster, cl)...)
	}
	if c.shared != "" {
		out = append(out, tc.idsOf(c.shared)...)
	}
	slices.Sort(out)
	return out
}

// collect reads every item of a list one to a page with token, by the member key of each item, and
// returns them sorted with the number of pages. A page that holds no item before the last is a
// defect of the list, and the caller checks the count.
func (tc *twoClusters) collect(t *testing.T, token, path, key string) (got []string, pages int) {
	t.Helper()
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	cursor := ""
	for range 100 {
		rec := tc.a.do(tc.a.api, call{method: "GET", path: prefix + path + sep + "limit=1" + cursor, token: token})
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
		}
		var page struct {
			Items []map[string]any `json:"items"`
			Next  string           `json:"next"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		pages++
		for _, it := range page.Items {
			got = append(got, it[key].(string))
		}
		if page.Next == "" {
			slices.Sort(got)
			return got, pages
		}
		if len(page.Items) != 1 {
			t.Fatalf("GET %s: a page with a next cursor holds %d items, not 1", path, len(page.Items))
		}
		cursor = "&cursor=" + page.Next
	}
	t.Fatalf("GET %s: the pages do not end", path)
	return nil, 0
}

func (tc *twoClusters) roleless() string {
	tok, err := tc.a.iss.MintWithoutGroup("h-viewer", "bw-viewers", time.Now())
	if err != nil {
		tc.a.t.Fatal(err)
	}
	return tok
}

// §10.6 "Reads and lists": a list holds only the items its reader may read, each page filled from
// those. A person with a role on A reads A's rows and, for the lists that hold them, the shared
// ones, a page at a time with none empty; a person on both reads both; an installation-wide viewer
// reads all; a person with no role is refused.
func TestScopedListsHoldReadableRows(t *testing.T) {
	tc := newTwoClusters(t)
	token, viewer := tc.roleless(), tc.a.human("h-viewer")
	for i, c := range listCases {
		wantA, wantB := tc.expected(i, tc.a.cluster), tc.expected(i, tc.b.cluster)
		onlyB := slices.DeleteFunc(slices.Clone(wantB), func(x string) bool { return slices.Contains(wantA, x) })
		if len(wantA) == 0 || len(onlyB) == 0 {
			t.Fatalf("%s: the environment holds %d rows of A and %d of B only; the test proves nothing", c.path, len(wantA), len(onlyB))
		}
		if rec := tc.a.do(tc.a.api, call{method: "GET", path: prefix + c.path, token: token}); roleRefusal(t, rec) == nil {
			t.Errorf("GET %s as a person with no role: %d %s; want the role refusal", c.path, rec.Code, rec.Body)
		}
		g := tc.a.grant("h-viewer", auth.Viewer, tc.a.cluster)
		got, pages := tc.collect(t, token, c.path, "id")
		if !slices.Equal(got, wantA) || pages != len(wantA) {
			t.Errorf("GET %s as a role on A: %v in %d pages; want %v, one to a page", c.path, got, pages, wantA)
		}
		g2 := tc.a.grant("h-viewer", auth.Viewer, tc.b.cluster)
		both := tc.expected(i, tc.a.cluster, tc.b.cluster)
		slices.Sort(both)
		both = slices.Compact(both)
		if got, pages := tc.collect(t, token, c.path, "id"); !slices.Equal(got, both) || pages != len(both) {
			t.Errorf("GET %s as a role on A and on B: %v in %d pages; want %v", c.path, got, pages, both)
		}
		tc.a.endGrant(g)
		tc.a.endGrant(g2)
		if got, _ := tc.collect(t, viewer, c.path, "id"); !slices.Equal(got, both) {
			t.Errorf("GET %s as an installation-wide viewer: %v; want %v", c.path, got, both)
		}
	}
}

// §10.6 "Reads and lists": a filter that names a cluster or a machine the reader may not read gives
// an empty page, and the same filter gives its rows to a reader that may read them.
func TestScopedListsFilterOnAnotherCluster(t *testing.T) {
	tc := newTwoClusters(t)
	token, viewer := tc.roleless(), tc.a.human("h-viewer")
	tc.a.grant("h-viewer", auth.Viewer, tc.a.cluster)
	for _, path := range []string{"/machines?cluster=" + tc.b.cluster, "/approval-rules?cluster=" + tc.b.cluster,
		"/operations?machine=" + tc.b.machine, "/plans?machine=" + tc.b.machine, "/ingestions?machine=" + tc.b.machine} {
		if got, pages := tc.collect(t, token, path, "id"); len(got) != 0 || pages != 1 {
			t.Errorf("GET %s as a role on A: %v in %d pages; want an empty page", path, got, pages)
		}
		if got, _ := tc.collect(t, viewer, path, "id"); len(got) == 0 {
			t.Errorf("GET %s as an installation-wide viewer holds nothing: the filter proves nothing", path)
		}
	}
}

// §10.6 "Other clusters' names": an adoption read and a draft's impact leave out each cluster the
// reader may not read, and say nothing of it. A adopts the shared fragment at its older revision and
// B at its newer; A's draft edits the shared fragment, so its impact names B as unchanged.
func TestScopedAdoptionsAndImpactOmitUnreadableClusters(t *testing.T) {
	f := newImpactFleet(t)
	p := f.next(f.a)
	p.share("fragment", "ntp", p.sharedRevision("ntp"), 2, 1)
	token, err := f.iss.MintWithoutGroup("h-viewer", "bw-viewers", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	read := func(path, key string) []string {
		var got []string
		cursor := ""
		for range 20 {
			rec := f.do(f.api, call{method: "GET", path: prefix + path + cursor, token: token})
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
			}
			var page struct {
				Items []map[string]any `json:"items"`
				Next  string           `json:"next"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			for _, it := range page.Items {
				if key == "otherClusters" {
					for _, o := range it[key].([]any) {
						got = append(got, o.(map[string]any)["cluster"].(string))
					}
				} else {
					got = append(got, it[key].(string))
				}
			}
			if page.Next == "" {
				slices.Sort(got)
				return got
			}
			cursor = "&cursor=" + page.Next
			if !strings.Contains(path, "?") {
				cursor = "?" + cursor[1:]
			}
		}
		t.Fatalf("GET %s: the pages do not end", path)
		return nil
	}
	adoptions := "/fragments/" + f.ntp.head + "/adoptions"
	impact := "/drafts/" + p.draft + "/impact"
	both := []string{f.a.cluster, f.b.cluster}
	slices.Sort(both)

	ga := f.grant("h-viewer", auth.Viewer, f.a.cluster)
	if got := read(adoptions+"?limit=1", "cluster"); !slices.Equal(got, []string{f.a.cluster}) {
		t.Errorf("adoptions as a role on A: %v; want only A", got)
	}
	if got := read(impact, "otherClusters"); len(got) != 0 {
		t.Errorf("impact as a role on A names %v; want no other cluster", got)
	}
	gb := f.grant("h-viewer", auth.Viewer, f.b.cluster)
	if got := read(adoptions+"?limit=1", "cluster"); !slices.Equal(got, both) {
		t.Errorf("adoptions as a role on A and on B: %v; want %v", got, both)
	}
	if got := read(impact, "otherClusters"); !slices.Equal(got, []string{f.b.cluster}) {
		t.Errorf("impact as a role on A and on B names %v; want B", got)
	}
	f.endGrant(ga)
	f.endGrant(gb)
	f.wantImpact(p.draft, reachedItem{"fragment", "ntp", "library", []reached{{f.a.machine, "assignment", "gains"}}, f.onB()})
}

// §10.6 "Other clusters' names": the refusal of a duplicate machine identity key names the machine
// only to a caller that may read its cluster.
func TestScopedDuplicateMachineKeyNamesReadableMachines(t *testing.T) {
	tc := newTwoClusters(t)
	token := tc.roleless()
	dup := func(key string) map[string]any {
		return wantProblem(t, tc.a.do(tc.a.api, machineCall(token, key, tc.a.cluster, "1b5a6c1e-2f3d-4e5f-8a9b-0c1d2e3f4a5b")),
			http.StatusConflict, "conflict")
	}
	tc.a.grant("h-viewer", auth.Warden, tc.a.cluster)
	if doc := dup("k-dup-a-only-0123456789"); doc["machine"] != nil {
		t.Errorf("a warden of A is told the machine of B: %v", doc)
	}
	tc.a.grant("h-viewer", auth.Viewer, tc.b.cluster)
	if doc := dup("k-dup-both-0123456789"); doc["machine"] != tc.b.machine {
		t.Errorf("a warden of A that reads B is told %v; want %s", doc["machine"], tc.b.machine)
	}
}

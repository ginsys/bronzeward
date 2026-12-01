package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// The grant routes (persistence-api.md §10.6 "Routes").

// grantSeen is a grant as a client reads it.
type grantSeen struct {
	ID           string    `json:"id"`
	Principal    string    `json:"principal"`
	Role         string    `json:"role"`
	Installation bool      `json:"installation"`
	Clusters     []string  `json:"clusters"`
	Reason       string    `json:"reason"`
	GrantedBy    string    `json:"grantedBy"`
	GrantedRole  *string   `json:"grantedRole"`
	Epoch        string    `json:"epoch"`
	At           time.Time `json:"at"`
	Act          string    `json:"act"`
	State        string    `json:"state"`
	End          *struct {
		RevokedBy string    `json:"revokedBy"`
		Role      string    `json:"role"`
		Reason    string    `json:"reason"`
		Act       string    `json:"act"`
		Epoch     string    `json:"epoch"`
		At        time.Time `json:"at"`
	} `json:"end"`
}

type grantPage struct {
	Items []grantSeen `json:"items"`
	Next  string      `json:"next"`
}

func (e *env) get(a *API, token, p string) *httptest.ResponseRecorder {
	return e.do(a, call{method: "GET", path: prefix + p, token: token})
}

// §10.6 "Records" and "Reading grants": a grant reads the first of revoked, subject-revoked,
// earlier-epoch and active that holds, the list takes the filters principal and state and is paged,
// and reading needs viewer installation-wide, a service's included.
func TestGrantReads(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	// Written in the epoch that newEpoch ends.
	oldRevoked, oldSubject := e.grant("h-viewer", auth.Author), e.grant("h-importer", auth.Author)
	old := e.grant("h-publisher", auth.Viewer)
	e.endGrant(oldRevoked)
	newEpoch(t, e.db)
	cl := id.New(id.Cluster)
	active := e.grant("h-viewer", auth.Warden, cl)
	listed := e.grant("h-author", auth.Admin)
	mustExec(t, e.db, `UPDATE principal SET revoked = true WHERE id = $1`, e.principalOf("h-importer"))
	cfg := e.cfg
	cfg.DeniedSubjects = []config.DeniedSubject{{Iss: e.iss.URL, Sub: "h-author"}}
	denied := newAPI(e.db, auth.NewVerifier(cfg, e.db, auth.Discover(cfg.OIDC)), cfg, deps{}, options{logf: e.logf})
	viewer := e.human("h-viewer")

	want := map[string]string{
		oldRevoked: "revoked", oldSubject: "subject-revoked", old: "earlier-epoch", active: "active", listed: "subject-revoked",
	}
	all := decode[grantPage](t, e.get(denied, viewer, "/grants"), http.StatusOK)
	got := map[string]string{}
	for _, g := range all.Items {
		got[g.ID] = g.State
	}
	if len(got) != len(want) {
		t.Fatalf("listed %v", got)
	}
	for g, state := range want {
		if got[g] != state {
			t.Errorf("%s reads %q; want %q", g, got[g], state)
		}
		one := decode[grantSeen](t, e.get(denied, viewer, "/grants/"+g), http.StatusOK)
		if one.State != state {
			t.Errorf("item %s reads %q; want %q", g, one.State, state)
		}
	}
	// Without the listing, h-author's grant is active again.
	if g := decode[grantSeen](t, e.get(e.api, viewer, "/grants/"+listed), http.StatusOK); g.State != "active" {
		t.Errorf("unlisted: %q", g.State)
	}

	scoped := decode[grantSeen](t, e.get(e.api, viewer, "/grants/"+active), http.StatusOK)
	if scoped.Principal != e.principalOf("h-viewer") || scoped.Role != "warden" || scoped.Installation ||
		!slices.Equal(scoped.Clusters, []string{cl}) || scoped.Reason != "synthetic" || scoped.GrantedBy != e.principalOf("h-recovery") ||
		scoped.GrantedRole == nil || *scoped.GrantedRole != "admin" || scoped.Epoch != epoch(t, e.db) || scoped.At.IsZero() ||
		id.MustHave(scoped.Act, id.Act) != nil || scoped.End != nil {
		t.Fatalf("grant %+v", scoped)
	}
	ended := decode[grantSeen](t, e.get(e.api, viewer, "/grants/"+oldRevoked), http.StatusOK)
	if ended.End == nil || ended.End.RevokedBy != e.principalOf("h-recovery") || ended.End.Role != "admin" ||
		ended.End.Reason != "synthetic" || ended.End.At.IsZero() || id.MustHave(ended.End.Act, id.Act) != nil ||
		!ended.Installation || ended.Clusters != nil {
		t.Fatalf("ended grant %+v with end %+v", ended, ended.End)
	}

	only := func(query string, ids ...string) {
		t.Helper()
		var seen []string
		for _, g := range decode[grantPage](t, e.get(e.api, viewer, "/grants?"+query), http.StatusOK).Items {
			seen = append(seen, g.ID)
		}
		slices.Sort(ids)
		if !slices.Equal(seen, ids) {
			t.Errorf("%s: listed %v; want %v", query, seen, ids)
		}
	}
	only("principal="+e.principalOf("h-viewer"), oldRevoked, active)
	only("state=earlier-epoch", old)
	only("state=revoked&principal="+e.principalOf("h-viewer"), oldRevoked)
	only("state=active", active, listed)

	// Pages are filled from the matching grants, in identifier order.
	first := decode[grantPage](t, e.get(e.api, viewer, "/grants?state=active&limit=1"), http.StatusOK)
	if len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("first page %+v", first)
	}
	second := decode[grantPage](t, e.get(e.api, viewer, "/grants?state=active&limit=1&cursor="+first.Next), http.StatusOK)
	if len(second.Items) != 1 || second.Next != "" || second.Items[0].ID <= first.Items[0].ID {
		t.Fatalf("second page %+v", second)
	}

	for _, query := range []string{"state=ended", "principal=nobody", "principal=" + id.New(id.Machine), "cluster=" + cl} {
		wantProblem(t, e.get(e.api, viewer, "/grants?"+query), http.StatusBadRequest, "invalid-request")
	}
	for _, missing := range []string{id.New(id.Grant), "grt_nothing", id.New(id.Machine)} {
		wantProblem(t, e.get(e.api, viewer, "/grants/"+missing), http.StatusNotFound, "not-found")
	}
	roleless, err := e.iss.MintWithoutGroup("h-publisher", "bw-publishers", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, e.get(e.api, roleless, "/grants"), http.StatusForbidden, "forbidden")
}

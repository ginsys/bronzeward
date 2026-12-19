package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// deletionRead is GET /cluster-deletions<tail>: "" for the list, "/<id>" for one record.
func (e *env) deletionRead(token, tail string) *httptest.ResponseRecorder {
	return e.do(e.api, call{method: "GET", path: prefix + "/cluster-deletions" + tail, token: token})
}

// PA §3.6, ginsys/bronzeward#1419: a past deletion reads as its 201 answered it, through the 201's
// own Location and in the list: the cluster's and the machines' names, the counts, the places left
// in the provider, who, when. The control is the 201 itself, which the reads must equal byte for byte.
func TestClusterDeletionReads(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	// Every machine but one is named: the record keeps both a name and its absence.
	mustExec(t, ce.db, `UPDATE machine SET name = 'node-' || substr(id, 5, 8) WHERE cluster = $1 AND id <> $2`, ce.cluster, ce.machine)
	admin, viewer := ce.human("h-recovery"), ce.human("h-viewer")
	created := ce.deletion(admin, "k-delete-0123456789ab", ce.cluster)
	made := decode[clusterDeletionBody](t, created, http.StatusCreated)
	named, unnamed := 0, 0
	for _, m := range made.Machines {
		switch {
		case m.Name == nil && m.ID == ce.machine:
			unnamed++
		case m.Name != nil && *m.Name == "node-"+m.ID[4:12]:
			named++
		}
	}
	if named != len(made.Machines)-1 || unnamed != 1 || len(made.Left) != 3 || len(made.Records) == 0 {
		t.Fatalf("control: the 201 is %+v", made)
	}

	one := ce.do(ce.api, call{method: "GET", path: created.Header().Get("Location"), token: viewer})
	if one.Code != http.StatusOK || one.Body.String() != created.Body.String() || one.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("the Location reads %d %q, Cache-Control %q; want the 201's body %q", one.Code, one.Body, one.Header().Get("Cache-Control"), created.Body)
	}
	list := decode[listPage[clusterDeletionBody]](t, ce.deletionRead(viewer, ""), http.StatusOK)
	if !reflect.DeepEqual(list.Items, []clusterDeletionBody{made}) || list.Next != "" {
		t.Errorf("the list is %+v, next %q; want the one record %+v", list.Items, list.Next, made)
	}
}

// PA §3.6: the list is paged in recording order, as GET /acts is: a reader that follows the cursor never
// passes a deletion that commits later, which an identifier order cannot promise. A cursor that names no
// deletion, or one of another kind, is refused. A cluster with no machine reads machines as [], never null.
func TestClusterDeletionReadsPage(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	admin, viewer := e.human("h-recovery"), e.human("h-viewer")
	var ids []string
	for i := range 3 {
		cluster := e.createCluster(e.api, admin, fmt.Sprintf("k-cluster-%d-0123456789", i))
		made := decode[clusterDeletionBody](t, e.deletion(admin, fmt.Sprintf("k-delete-%d-0123456789", i), cluster), http.StatusCreated)
		ids = append(ids, made.ID)
	}
	idsOf := func(p listPage[clusterDeletionBody]) []string {
		out := []string{}
		for _, it := range p.Items {
			out = append(out, it.ID)
		}
		return out
	}
	// The identifiers are random: a list in identifier order matches recording order in one run of six, so
	// this fails the defect most runs and never fails a list in recording order.
	first := decode[listPage[clusterDeletionBody]](t, e.deletionRead(viewer, "?limit=2"), http.StatusOK)
	if !reflect.DeepEqual(idsOf(first), ids[:2]) || first.Next == "" {
		t.Fatalf("first page %v, next %q; want %v and a cursor", idsOf(first), first.Next, ids[:2])
	}
	second := decode[listPage[clusterDeletionBody]](t, e.deletionRead(viewer, "?limit=2&cursor="+url.QueryEscape(first.Next)), http.StatusOK)
	if !reflect.DeepEqual(idsOf(second), ids[2:]) || second.Next != "" {
		t.Errorf("second page %v, next %q; want %v and no cursor", idsOf(second), second.Next, ids[2:])
	}
	if raw := e.deletionRead(viewer, "").Body.String(); strings.Contains(raw, `"machines":null`) || !strings.Contains(raw, `"machines":[]`) {
		t.Errorf("a cluster with no machine reads %s; want machines as []", raw)
	}
	for _, c := range []string{"garbage", makeCursor(epoch(t, e.db), id.New(id.ClusterDeletion)), makeCursor(epoch(t, e.db), id.New(id.Act))} {
		wantProblem(t, e.deletionRead(viewer, "?cursor="+url.QueryEscape(c)), http.StatusBadRequest, "cursor-invalid")
	}
	for _, q := range []string{"?limit=0", "?limit=501", "?cluster=" + id.New(id.Cluster)} {
		wantProblem(t, e.deletionRead(viewer, q), http.StatusBadRequest, "invalid-request")
	}
}

// PA §3.6: an unknown or malformed identifier is 404, and an item read takes no query.
func TestClusterDeletionReadsRefuse(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	viewer := e.human("h-viewer")
	for _, tail := range []string{"/" + id.New(id.ClusterDeletion), "/not-an-identifier", "/" + id.New(id.Cluster)} {
		wantProblem(t, e.deletionRead(viewer, tail), http.StatusNotFound, "not-found")
	}
	wantProblem(t, e.deletionRead(viewer, "/"+id.New(id.ClusterDeletion)+"?limit=1"), http.StatusBadRequest, "invalid-request")
}

// PA §3.6 test 8 for the reads: every role from viewer up reads, and so does a service; a request with no
// credential is refused. The refusal of a role on a cluster only is TestScopedReadsInstallationWide's.
func TestClusterDeletionReadRoles(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	made := decode[clusterDeletionBody](t, p.deletion(p.human("h-recovery"), "k-delete-0123456789ab", p.cluster), http.StatusCreated)
	svc, err := auth.NewStore(p.db, p.cfg).Issue(t.Context(), "reader", []auth.Role{auth.Viewer}, nil, auth.DefaultExpiry, "h-all", "h-all")
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"viewer": p.human("h-viewer"), "author": p.human("h-author"),
		"publisher": p.human("h-publisher"), "warden": p.human("h-approver"), "admin": p.human("h-recovery"), "a service": svc.Token} {
		for _, tail := range []string{"", "/" + made.ID} {
			if rec := p.deletionRead(token, tail); rec.Code != http.StatusOK {
				t.Errorf("%s reads /cluster-deletions%s: %d %s", name, tail, rec.Code, rec.Body)
			}
		}
	}
	wantProblem(t, p.do(p.api, call{method: "GET", path: prefix + "/cluster-deletions"}), http.StatusUnauthorized, "unauthenticated")
}

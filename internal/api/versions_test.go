package api

import (
	"net/http"
	"slices"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// versions reads the cluster's version list with the query q.
func (d *draftEnv) versions(cluster, q string) listPage[versionBody] {
	d.t.Helper()
	return decode[listPage[versionBody]](d.t, d.get("/clusters/"+cluster+"/versions"+q), http.StatusOK)
}

// numbered is each listed version as its release and number, in the list's order.
func numbered(items []versionBody) (releases []string, numbers []int) {
	for _, v := range items {
		releases, numbers = append(releases, v.Release), append(numbers, v.Number)
	}
	return releases, numbers
}

// PA §3.8 "A version": every release of a cluster is a version, numbered from 1 in the order of the
// publication times, and listed newest first. Two releases of one time, which the seed writes, keep
// one order, and the page cursor follows that order and not the identifiers.
func TestVersionList(t *testing.T) {
	t.Parallel()
	d := newDraftEnv(t)
	var seeded []string
	for i, title := range []string{"", "second", "third"} {
		draft := d.draft
		if i > 0 {
			rec := d.do(d.api, call{method: "POST", path: prefix + "/drafts", token: d.human("h-author"), key: "k-draft-" + title + "-0123456789",
				body: `{"cluster":"` + d.cluster + `","title":"` + title + `"}`})
			draft = decode[draftBody](t, rec, http.StatusCreated).ID
		}
		seeded = append(seeded, d.release(draft, 1, releaseProvenance).rel)
	}
	slices.Sort(seeded) // one time for all three: the identifiers order them

	// An earlier release of another cluster moves no number of this one.
	other := newDraftEnvOn(d.env, "2")
	elsewhere := other.release(other.draft, 1, releaseProvenance).rel
	mustExec(t, d.db, `ALTER TABLE release DISABLE TRIGGER immutable_rows`)
	mustExec(t, d.db, `UPDATE release SET published_at = '2026-09-01T09:00:00Z' WHERE id = $1`, elsewhere)
	mustExec(t, d.db, `ALTER TABLE release ENABLE TRIGGER immutable_rows`)

	list := d.versions(d.cluster, "")
	releases, numbers := numbered(list.Items)
	if want := []string{seeded[2], seeded[1], seeded[0]}; !slices.Equal(releases, want) || !slices.Equal(numbers, []int{3, 2, 1}) || list.Next != "" {
		t.Fatalf("releases of one time: %v %v %q; want %v as 3, 2, 1", releases, numbers, list.Next, want)
	}

	// The identifier that sorts first is now the newest by time: a cursor that compared identifiers
	// would list it twice or never.
	mustExec(t, d.db, `ALTER TABLE release DISABLE TRIGGER immutable_rows`)
	mustExec(t, d.db, `UPDATE release SET published_at = '2026-09-27T09:00:00Z' WHERE id = $1`, seeded[0])
	mustExec(t, d.db, `ALTER TABLE release ENABLE TRIGGER immutable_rows`)
	want := []string{seeded[0], seeded[2], seeded[1]}
	var walked []string
	var walkedNumbers []int
	for q := "?limit=1"; ; {
		page := d.versions(d.cluster, q)
		r, n := numbered(page.Items)
		walked, walkedNumbers = append(walked, r...), append(walkedNumbers, n...)
		if page.Next == "" || len(walked) > 3 {
			break
		}
		q = "?limit=1&cursor=" + page.Next
	}
	if !slices.Equal(walked, want) || !slices.Equal(walkedNumbers, []int{3, 2, 1}) {
		t.Fatalf("paged: %v %v; want %v as 3, 2, 1", walked, walkedNumbers, want)
	}

	first := d.versions(d.cluster, "").Items[0]
	if first.PublishedBy != (createdBy{Principal: d.seed, Role: "publisher"}) || first.MadeBy != "publication" ||
		first.PublishedAt.Format("2006-01-02T15:04:05Z07:00") != "2026-09-27T09:00:00Z" {
		t.Fatalf("version %+v", first)
	}
	// Any role on the cluster reads it, a service included.
	for _, token := range []string{d.human("h-author"), d.robot} {
		decode[listPage[versionBody]](t, d.do(d.api, call{method: "GET", path: prefix + "/clusters/" + d.cluster + "/versions", token: token}), http.StatusOK)
	}
	for q, status := range map[string]int{
		"/clusters/" + id.New(id.Cluster) + "/versions":   http.StatusNotFound,
		"/clusters/" + d.draft + "/versions":              http.StatusNotFound,
		"/clusters/" + d.cluster + "/versions?nonesuch=1": http.StatusBadRequest,
	} {
		if rec := d.get(q); rec.Code != status {
			t.Fatalf("%s: %d %s; want %d", q, rec.Code, rec.Body, status)
		}
	}
}

// PA §3.8 "The two numbers of a machine", row by row.
func TestMachineVersionNumbers(t *testing.T) {
	t.Parallel()
	e := newContentEqualEnv(t)
	want := func(why string, should, runs int, imported bool) {
		t.Helper()
		m := decode[machineBody](t, e.do(e.api, call{method: "GET", path: prefix + "/machines/" + e.machine, token: e.robot}), http.StatusOK)
		number := func(p *int) int {
			if p == nil {
				return 0 // nothing
			}
			return *p
		}
		if number(m.ShouldRunVersion) != should || number(m.RunsVersion) != runs || m.RunsAsImported != imported {
			t.Fatalf("%s: should run %d, runs %d, as imported %t; want %d, %d, %t", why, number(m.ShouldRunVersion), number(m.RunsVersion),
				m.RunsAsImported, should, runs, imported)
		}
		list := decode[listPage[machineBody]](t, e.do(e.api, call{method: "GET", path: prefix + "/machines?limit=500", token: e.robot}), http.StatusOK)
		i := slices.IndexFunc(list.Items, func(x machineBody) bool { return x.ID == e.machine })
		if i < 0 || number(list.Items[i].ShouldRunVersion) != should || number(list.Items[i].RunsVersion) != runs || list.Items[i].RunsAsImported != imported {
			t.Fatalf("%s: the list disagrees with the resource: %+v", why, list.Items)
		}
	}
	first := e.first()
	want("no Applied: nothing runs", 1, 0, false)
	e.applied(e.machine, first)
	want("not pending: runs what it should", 1, 1, false)
	e.second("same", nil, of(e.machine, requoted(t)))
	want("not pending, equal in content: runs what it should", 2, 2, false)
	e.second("other", nil, of(e.machine, edited(t, contentEqualHostname, "synthetic-other")))
	want("pending with an applied release: runs its number", 3, 1, false)
	mustExec(t, e.db, `UPDATE machine_state SET applied_source = 'adoption' WHERE machine = $1`, e.machine)
	want("pending after an adoption: as imported", 3, 0, true)
}

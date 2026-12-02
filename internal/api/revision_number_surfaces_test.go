package api

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
)

// The number of a revision reaches every body that names the revision, so a client never reads each
// revision one by one to say "revision 3" (PA §3.1, "A revision's number", API revision 33): a head
// as `revisionNumber`, a release's source and a draft's entry as `number`, and a revision list is
// ordered by it.

// numberOf is a body's integer member, or -1 where it is null or absent.
func numberOf(b map[string]any, member string) int {
	n, ok := b[member].(float64)
	if !ok {
		return -1
	}
	return int(n)
}

// PA §9.2: a head names its revision by `revision` and carries that revision's number as
// `revisionNumber`, null once the head is removed, in the item and in the list.
func TestHeadsCarryRevisionNumber(t *testing.T) {
	d := newDraftEnv(t)
	d.fragmentRevision(d.cluster, "registries", "override")
	frv := d.fragmentRevision(d.cluster, "registries", "override")
	frg := d.fragmentHead("registries", "override", frv, 2)
	gone := d.fragmentHead("gone", "site", nil, 3)
	prf := d.profileHead("workers", 1, frv)
	asr := *d.ok(d.put("/assignments/"+d.machine, `{"profiles":["workers"]}`, d.etag, d.key())).Revision
	mustExec(t, d.db, `INSERT INTO assignment (id, cluster, machine, head_revision_id, head_revision, etag_token, created_at)
		VALUES ('asg_aaaaaaaaaaaaaaaaaaaaaaaaaa', $1, $2, $3, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, d.cluster, d.machine, asr)

	for path, kind := range map[string]string{"/fragments/" + frg: "fragment", "/profiles/" + prf: "profile",
		"/assignments/asg_aaaaaaaaaaaaaaaaaaaaaaaaaa": "assignment"} {
		b := decode[map[string]any](t, d.get(path), http.StatusOK)
		rev, _ := b["revision"].(string)
		if want := d.revisionNumber("/" + kind + "-revisions/" + rev); numberOf(b, "revisionNumber") != want {
			t.Errorf("GET %s: revisionNumber %v; want %d, the number of %s", path, b["revisionNumber"], want, rev)
		}
	}
	if b := decode[map[string]any](t, d.get("/fragments/"+gone), http.StatusOK); b["revisionNumber"] != nil || b["revision"] != nil {
		t.Errorf("a removed head: revision %v, revisionNumber %v; want both null", b["revision"], b["revisionNumber"])
	}
	for _, it := range decode[listPage[map[string]any]](t, d.get("/fragments"), http.StatusOK).Items {
		if _, ok := it["revisionNumber"]; !ok {
			t.Errorf("a fragment in the list has no revisionNumber member: %v", it)
		}
		if it["id"] == frg && numberOf(it, "revisionNumber") != 2 {
			t.Errorf("the fragment in the list: revisionNumber %v; want 2", it["revisionNumber"])
		}
	}
}

// numbersInOrder is the numbers of a revision list as served, over every page of limit.
func (d *draftEnv) numbersInOrder(path string, limit int) []int {
	d.t.Helper()
	var out []int
	cursor := ""
	for range 20 {
		q := path + "?limit=" + strconv.Itoa(limit)
		if cursor != "" {
			q += "&cursor=" + url.QueryEscape(cursor)
		}
		page := decode[listPage[map[string]any]](d.t, d.get(q), http.StatusOK)
		for _, it := range page.Items {
			out = append(out, numberOf(it, "number"))
		}
		if page.Next == "" {
			return out
		}
		cursor = page.Next
	}
	d.t.Fatalf("GET %s: more than 20 pages", path)
	return nil
}

// PA §9.2: a head's revisions come in the order of their numbers, oldest first, and a cursor
// continues that order. The identifiers are random, so an order by identifier says nothing of
// which revision is newer.
func TestRevisionListIsOrderedByNumber(t *testing.T) {
	d := newDraftEnv(t)
	var last string
	for range 7 {
		last = d.fragmentRevision(d.cluster, "registries", "override")
	}
	frg := d.fragmentHead("registries", "override", last, 7)
	want := []int{1, 2, 3, 4, 5, 6, 7}
	for _, limit := range []int{2, 3, 5} {
		if got := d.numbersInOrder("/fragments/"+frg+"/revisions", limit); !slices.Equal(got, want) {
			t.Errorf("limit %d: numbers %v; want %v", limit, got, want)
		}
	}
}

// A cursor names the last revision listed, and the list continues after that revision's number in
// its own series. A cursor that names a revision of another series continues from nowhere: the list
// starts from its first revision, so a reader learns nothing of that other revision, not even that it exists.
func TestRevisionCursorOfAnotherSeriesStartsFromTheFirst(t *testing.T) {
	d := newDraftEnv(t)
	other := d.fragmentRevision(d.cluster, "beta", "override")
	for range 2 {
		other = d.fragmentRevision(d.cluster, "beta", "override") // number 3 of beta
	}
	var last string
	for range 2 {
		last = d.fragmentRevision(d.cluster, "alpha", "override") // numbers 1 and 2 of alpha
	}
	frg := d.fragmentHead("alpha", "override", last, 2)

	prfOwn := d.profileHead("own", 1)
	prfOther := d.profileHead("elsewhere", 1)
	var otherPrv string
	if err := d.db.QueryRow(`SELECT head_revision_id FROM profile WHERE id = $1`, prfOther).Scan(&otherPrv); err != nil {
		t.Fatal(err)
	}

	d2 := newDraftEnvOn(d.env, "2")
	var elsewhere string
	for range 3 {
		elsewhere = *d2.ok(d2.put("/assignments/"+d2.machine, `{}`, d2.etag, d.key())).Revision // number 3 of the other machine
	}
	var own string
	for range 2 {
		own = *d.ok(d.put("/assignments/"+d.machine, `{}`, d.etag, d.key())).Revision // numbers 1 and 2
	}
	mustExec(t, d.db, `INSERT INTO assignment (id, cluster, machine, head_revision_id, head_revision, etag_token, created_at)
		VALUES ('asg_aaaaaaaaaaaaaaaaaaaaaaaaaa', $1, $2, $3, 2, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, d.cluster, d.machine, own)

	at := epoch(t, d.db)
	for _, c := range []struct {
		path, foreign string
		want          []int
	}{
		{"/fragments/" + frg + "/revisions", other, []int{1, 2}},
		{"/profiles/" + prfOwn + "/revisions", otherPrv, []int{1}},
		{"/assignments/asg_aaaaaaaaaaaaaaaaaaaaaaaaaa/revisions", elsewhere, []int{1, 2}},
	} {
		page := decode[listPage[map[string]any]](t, d.get(c.path+"?cursor="+url.QueryEscape(makeCursor(at, c.foreign))), http.StatusOK)
		var got []int
		for _, it := range page.Items {
			got = append(got, numberOf(it, "number"))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("GET %s with the cursor of another series' revision: numbers %v; want %v", c.path, got, c.want)
		}
	}
}

// PA §9.3: a draft's source entry carries the number of the revision it proposes: in the answer of
// the write that stored it, in the draft's read, and in a detachment's copy; a removal has none.
func TestDraftEntriesCarryRevisionNumber(t *testing.T) {
	d := newDraftEnv(t)
	frv := d.fragmentRevision(d.cluster, "registries", "override")
	d.fragmentHead("registries", "override", frv, 1)
	one := d.ok(d.put("/profiles/storage", `{"fragments":["`+frv+`"]}`, d.etag, d.key()))
	two := d.ok(d.put("/profiles/storage", `{"fragments":["`+frv+`"]}`, d.etag, d.key()))
	if one.Number == nil || *one.Number != 1 || two.Number == nil || *two.Number != 2 {
		t.Fatalf("the write answers carry numbers %v and %v; want 1 and 2", one.Number, two.Number)
	}
	draft := decode[map[string]any](t, d.get("/drafts/"+d.draft), http.StatusOK)
	var seen int
	for _, e := range draft["entries"].([]any) {
		m := e.(map[string]any)
		if m["kind"] == "profile" && m["name"] == "storage" {
			seen++
			if numberOf(m, "number") != 2 || m["revision"] != *two.Revision {
				t.Errorf("the draft's entry: revision %v, number %v; want %s, 2", m["revision"], m["number"], *two.Revision)
			}
		}
	}
	if seen != 1 {
		t.Fatalf("%d entries of profile storage in the draft; want 1", seen)
	}
	removed := d.ok(d.del("/profiles/storage", d.etag, d.key()))
	if removed.Revision != nil || removed.Number != nil {
		t.Errorf("a removal's entry: revision %v, number %v; want both null", removed.Revision, removed.Number)
	}
}

// PA §3.1.1: the detachment's copy answers the number it took in the cluster's series.
func TestDetachmentCopyCarriesRevisionNumber(t *testing.T) {
	d := newDraftEnv(t)
	p := &publishEnv{draftEnv: d}
	f := p.sharedFragment("ntp")
	p.adopt("fragment", "ntp", f.head, f.newer, 4)
	rec := d.detaches("fragments", "ntp", d.etag, d.key())
	own := decode[map[string]any](t, rec, http.StatusOK)["copy"].(map[string]any)
	if numberOf(own, "number") != 1 {
		t.Errorf("the copy: number %v; want 1, the first of the cluster's series", own["number"])
	}
}

// PA §9.2: a release's source carries the number of the revision it left the head at, null where
// the revision is null.
func TestReleaseSourcesCarryRevisionNumber(t *testing.T) {
	p := newPublishEnv(t)
	f := p.sharedFragment("ntp")
	p.adopt("fragment", "ntp", f.head, f.older, 4)
	p.adoptionEntry("fragment", "ntp", f.newer, 4)
	p.selectToo(nil, "cluster/ntp")
	rel := p.publishedEntries()
	b := decode[map[string]any](t, p.get("/releases/"+rel), http.StatusOK)
	var withRevision int
	for _, s := range b["sources"].([]any) {
		m := s.(map[string]any)
		rev, _ := m["revision"].(string)
		if rev == "" {
			if m["number"] != nil {
				t.Errorf("source %v: number %v with no revision; want null", m["head"], m["number"])
			}
			continue
		}
		withRevision++
		if want := p.revisionNumber("/" + m["kind"].(string) + "-revisions/" + rev); numberOf(m, "number") != want {
			t.Errorf("source %v %v: number %v; want %d", m["kind"], m["head"], m["number"], want)
		}
	}
	if withRevision == 0 {
		t.Fatal("the release has no source with a revision")
	}
}

package api

import (
	"net/http"
	"slices"
	"testing"
)

// A revision's number (PA §3.1, "A revision's number"): the six revision answers carry it, it
// counts every stored revision of the series, a removal stores none and a name that comes back
// continues its series, a detachment's copy takes the cluster's next number, and a head's
// headRevision is another count.

// revisionNumber is a revision answer's number, read from the body as served.
func (d *draftEnv) revisionNumber(path string) int {
	d.t.Helper()
	b := decode[map[string]any](d.t, d.get(path), http.StatusOK)
	n, ok := b["number"].(float64)
	if !ok {
		d.t.Fatalf("GET %s: no number in %v", path, b)
	}
	return int(n)
}

// numbersOf is the numbers of a revision list, in the list's order.
func (d *draftEnv) numbersOf(path string) []int {
	d.t.Helper()
	var out []int
	for _, item := range decode[listPage[map[string]any]](d.t, d.get(path), http.StatusOK).Items {
		n, ok := item["number"].(float64)
		if !ok {
			d.t.Fatalf("GET %s: no number in %v", path, item)
		}
		out = append(out, int(n))
	}
	slices.Sort(out)
	return out
}

// PA §9.2: each of the six revision answers carries the revision's number, and the list of a head
// shows every revision of its name, published or not, each with its own.
func TestRevisionAnswersCarryNumber(t *testing.T) {
	d := newDraftEnv(t)
	old := d.fragmentRevision(d.cluster, "registries", "override")
	frv := d.fragmentRevision(d.cluster, "registries", "override")
	frg := d.fragmentHead("registries", "override", frv, 2)
	prf := d.profileHead("workers", 1, frv)
	pr1 := *decode[profileBody](t, d.get("/profiles/"+prf), http.StatusOK).Revision
	asr1 := *d.ok(d.put("/assignments/"+d.machine, `{"profiles":["workers"]}`, d.etag, d.key())).Revision
	asr2 := *d.ok(d.put("/assignments/"+d.machine, `{"profiles":["workers"]}`, d.etag, d.key())).Revision
	mustExec(t, d.db, `INSERT INTO assignment (id, cluster, machine, head_revision_id, head_revision, etag_token, created_at)
		VALUES ('asg_aaaaaaaaaaaaaaaaaaaaaaaaaa', $1, $2, $3, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, d.cluster, d.machine, asr1)

	for path, want := range map[string]int{"/fragment-revisions/" + old: 1, "/fragment-revisions/" + frv: 2,
		"/profile-revisions/" + pr1: 1, "/assignment-revisions/" + asr1: 1, "/assignment-revisions/" + asr2: 2} {
		if got := d.revisionNumber(path); got != want {
			t.Errorf("GET %s: number %d; want %d", path, got, want)
		}
	}
	for path, want := range map[string][]int{"/fragments/" + frg + "/revisions": {1, 2}, "/profiles/" + prf + "/revisions": {1},
		"/assignments/asg_aaaaaaaaaaaaaaaaaaaaaaaaaa/revisions": {1, 2}} {
		if got := d.numbersOf(path); !slices.Equal(got, want) {
			t.Errorf("GET %s: numbers %v; want %v", path, got, want)
		}
	}
}

// A revision's number is not its head's headRevision, which counts publications: a name saved
// twice before its next publication reads number 2 and 3 and the head still reads 1.
func TestRevisionNumberIsNotHeadRevision(t *testing.T) {
	d := newDraftEnv(t)
	frv := d.fragmentRevision(d.cluster, "registries", "override")
	d.fragmentHead("registries", "override", frv, 1)
	prf := d.profileHead("workers", 1, frv)
	head := decode[profileBody](t, d.get("/profiles/"+prf), http.StatusOK)
	base := `"baseRevision":"` + *head.Revision + `"`
	first := *d.ok(d.put("/profiles/workers", `{"fragments":["`+frv+`"],`+base+`}`, d.etag, d.key())).Revision
	second := *d.ok(d.put("/profiles/workers", `{"fragments":["`+frv+`"]}`, d.etag, d.key())).Revision
	if a, b := d.revisionNumber("/profile-revisions/"+first), d.revisionNumber("/profile-revisions/"+second); a != 2 || b != 3 {
		t.Errorf("numbers %d and %d; want 2 and 3", a, b)
	}
	if h := decode[profileBody](t, d.get("/profiles/"+prf), http.StatusOK); h.HeadRevision != 1 || *h.Revision != *head.Revision {
		t.Errorf("head %+v; want headRevision 1 at the first revision", h)
	}
	if got := d.numbersOf("/profiles/" + prf + "/revisions"); !slices.Equal(got, []int{1, 2, 3}) {
		t.Errorf("revisions %v; want 1, 2, 3", got)
	}
}

// A removal stores no revision and no number is reused: after a draft removes a name, the next
// save takes the number after the last, and so does a name a publication removed (its head is
// kept) when it is written again.
func TestRevisionNumberAfterRemoval(t *testing.T) {
	d := newDraftEnv(t)
	frv := d.fragmentRevision(d.cluster, "registries", "override")
	d.fragmentHead("registries", "override", frv, 1)
	one := *d.ok(d.put("/profiles/storage", `{"fragments":["`+frv+`"]}`, d.etag, d.key())).Revision
	d.ok(d.del("/profiles/storage", d.etag, d.key()))
	if n := count(t, d.db, `SELECT count(*) FROM profile_revision WHERE name = 'storage'`); n != 1 {
		t.Fatalf("%d revisions after a removal; want the one the removal left", n)
	}
	two := *d.ok(d.put("/profiles/storage", `{"fragments":["`+frv+`"]}`, d.etag, d.key())).Revision
	if a, b := d.revisionNumber("/profile-revisions/"+one), d.revisionNumber("/profile-revisions/"+two); a != 1 || b != 2 {
		t.Errorf("numbers %d and %d; want 1 and 2", a, b)
	}
	// A name a publication removed keeps its head, and so its series.
	d.profileHead("gone", 1, frv)
	mustExec(t, d.db, `UPDATE profile SET head_revision_id = NULL, head_revision = 2 WHERE name = 'gone'`)
	back := *d.ok(d.put("/profiles/gone", `{"fragments":["`+frv+`"]}`, d.etag, d.key())).Revision
	if got := d.revisionNumber("/profile-revisions/" + back); got != 2 {
		t.Errorf("a removed name written again: number %d; want 2", got)
	}
}

// PA §3.1.1: a detachment's copy is a new revision of the cluster's series, so it takes the cluster
// name's next number and not the number of the shared revision it copies, and the shared revision
// keeps its own.
func TestRevisionNumberOfDetachmentCopy(t *testing.T) {
	d := newDraftEnv(t)
	p := &publishEnv{draftEnv: d}
	f := p.sharedFragment("ntp")
	p.adopt("fragment", "ntp", f.head, f.newer, 4)
	if got := d.revisionNumber("/fragment-revisions/" + f.newer); got != 2 {
		t.Fatalf("the shared revision's number %d; want 2", got)
	}
	rec := d.detaches("fragments", "ntp", d.etag, d.key())
	own := decode[map[string]any](t, rec, http.StatusOK)["copy"].(map[string]any)
	copied, _ := own["revision"].(string)
	if got := d.revisionNumber("/fragment-revisions/" + copied); got != 1 {
		t.Errorf("the copy's number %d; want 1, the first of the cluster's series", got)
	}
	if got := d.revisionNumber("/fragment-revisions/" + f.newer); got != 2 {
		t.Errorf("the shared revision's number %d after its copy; want 2", got)
	}
}

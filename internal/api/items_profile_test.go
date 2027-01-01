package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// Attach and detach of a profile as a change that waits (persistence-api.md §3.7). A libItem stands
// for a profile here too: its head and one revision.

// sharedProfile is a published shared profile of name that pins the given revisions, adopted by the
// cluster.
func (e *itemEnv) sharedProfile(name string, pins ...string) libItem {
	e.t.Helper()
	head, prv := e.adoptedSharedProfile(name, pins...)
	return libItem{head, prv}
}

// ownRevision is a revision of the cluster's own profile name that pins the given fragment revisions.
func (e *publishEnv) ownRevision(name string, pins ...string) string {
	e.t.Helper()
	prv := id.New(id.ProfileRevision)
	tx, err := e.db.Begin()
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(e.t, tx, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, $3, $4, now())`,
		prv, e.cluster, name, e.seed)
	for i, frv := range pins {
		mustExec(e.t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision, library)
			SELECT $1, $2, $3, id, cluster IS NULL FROM fragment_revision WHERE id = $4`, prv, e.cluster, i, frv)
	}
	if err := tx.Commit(); err != nil {
		e.t.Fatal(err)
	}
	return prv
}

// ownProfile is a profile of the cluster's own at a head that holds one revision.
func (e *publishEnv) ownProfile(name string, pins ...string) libItem {
	e.t.Helper()
	i := libItem{head: id.New(id.Profile), revision: e.ownRevision(name, pins...)}
	mustExec(e.t, e.db, `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, 'cluster', $3, $4, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, i.head, e.cluster, name, i.revision)
	return i
}

// moveHead gives the head of the kind another revision, nil for a removed one.
func (e *itemEnv) moveHead(kind, head string, revision any) {
	e.t.Helper()
	mustExec(e.t, e.db, `UPDATE `+kind+` SET head_revision_id = $2, head_revision = head_revision + 1 WHERE id = $1`, head, revision)
}

func attachesProfile(place string, p libItem, base ...float64) string {
	return changeAt(place, map[string]any{"act": "attach", "profile": p.head, "revision": p.revision}, base...)
}

func detachesProfile(place string, p libItem, base ...float64) string {
	return changeAt(place, map[string]any{"act": "detach", "profile": p.head}, base...)
}

// blockedOf is the message of the row's blocked entry of the kind, "" for none.
func blockedOf(b comparisonBody, row any, kind string) string {
	i := slices.IndexFunc(b.Blocked, func(x comparisonBlocked) bool { return x.Change == row && x.Kind == kind })
	if i < 0 {
		return ""
	}
	return b.Blocked[i].Message
}

// §3.7: a profile's attach and detach are stored as a fragment's are.
func TestProfileWriteListUndo(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	base := e.sharedProfile("base", e.item(true, "ntp", "cluster", labels("ntp", "l1")).revision)
	made := e.stored(attachesProfile("all", base))
	want := map[string]any{"place": "all", "act": "attach", "profile": base.head, "itemRevision": base.revision,
		"itemName": "base", "itemRevisionNumber": 1.0}
	for k, v := range want {
		if made[k] != v {
			t.Errorf("row %s is %v; want %v (%v)", k, made[k], v, made)
		}
	}
	if _, ok := made["fragment"]; ok {
		t.Errorf("a profile's row names a fragment: %v", made)
	}
	list := func() []map[string]any {
		return decode[listPage[map[string]any]](t, e.do(e.api, call{method: "GET",
			path: prefix + "/clusters/" + e.cluster + "/changes", token: author}), http.StatusOK).Items
	}
	if got := list(); len(got) != 1 || got[0]["itemName"] != "base" || got[0]["itemRevisionNumber"] != 1.0 {
		t.Fatalf("list %v", got)
	}
	code, gone, raw := e.post(author, detachesProfile("all", base, made["revision"].(float64)), "")
	if code != http.StatusOK || gone["id"] != made["id"] || gone["act"] != "detach" || gone["profile"] != base.head {
		t.Fatalf("%d %s", code, raw)
	}
	if _, ok := gone["itemRevision"]; ok {
		t.Errorf("a detach names a revision: %v", gone)
	}
	rec := e.do(e.api, call{method: "DELETE", key: "k-undo-profile-00001", token: author,
		path: prefix + "/clusters/" + e.cluster + "/changes/" + gone["id"].(string) + "?baseRevision=2"})
	if rec.Code != http.StatusNoContent || len(list()) != 0 {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body)
	}
}

// §3.7 "Refusals of a write" for a profile, each beside an accepted write.
func TestProfileRefusals(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	own := e.ownProfile("own", ntp.revision)
	older := own.revision
	own.revision = e.ownRevision("own", ntp.revision)
	e.moveHead("profile", own.head, own.revision)
	dropped := e.ownProfile("dropped", ntp.revision)
	e.moveHead("profile", dropped.head, nil)
	removed := e.sharedProfile("removed", ntp.revision)
	e.moveHead("profile", removed.head, nil)
	shared := e.sharedProfile("base", ntp.revision)
	beside := e.ownProfile("base", ntp.revision)

	e.refused("a viewer", e.human("h-viewer"), attachesProfile("all", own), 403, "")
	e.refused("another name's revision", author, attachesProfile("all", libItem{own.head, shared.revision}), 404, "")
	e.refused("an older own revision", author, attachesProfile("all", libItem{own.head, older}), 422, "revision-not-current")
	e.refused("a removed own head", author, attachesProfile("all", dropped), 422, "revision-not-current")
	e.refused("a removed shared head", author, attachesProfile("all", removed), 422, "library-removed")
	e.refused("a base where no row is", author, attachesProfile("all", shared, 7), 409, "stale-base")

	// The controls: a removed item can be detached, and the current revisions attached.
	e.stored(detachesProfile("worker", removed))
	e.stored(attachesProfile("all", own))
	row := e.stored(attachesProfile("all", shared))
	e.refused("the row not seen", author, attachesProfile("all", shared), 409, "stale-base")
	for _, place := range []string{"all", "worker", "controlplane", e.machine} {
		if over := e.refused("own beside shared at "+place, e.human("h-importer"), attachesProfile(place, beside), 409,
			"overlaps"); over["change"] != row["id"] {
			t.Errorf("overlaps at %s: %v", place, over)
		}
	}
	// A fragment and a profile of one name are two names.
	e.stored(attach("all", e.item(true, "own", "cluster", labels("own", "f1"))))
}

// §3.7: a profile of the cluster's own that pins one of the cluster's own fragments at a revision
// that the fragment's head does not hold is not attached. A library pin is not judged.
func TestProfileOwnPins(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	refused := func(name string, p libItem, fragment string) {
		t.Helper()
		got := e.refused(name, author, attachesProfile("all", p), 422, "revision-not-current")
		if detail, _ := got["detail"].(string); got["path"] != "revision" || !strings.Contains(detail, fragment) {
			t.Errorf("%s: %v", name, got)
		}
	}
	ntp := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	moved := e.ownProfile("moved", ntp.revision)
	newer := e.revision(false, "ntp", "cluster", labels("ntp", "o2"))
	e.moveHead("fragment", ntp.head, newer)
	refused("a moved pin", moved, "ntp")

	logs := e.item(false, "logs", "cluster", labels("logs", "g1"))
	gone := e.ownProfile("gone", logs.revision)
	e.moveHead("fragment", logs.head, nil)
	refused("a removed head", gone, "logs")

	// The controls: the profile saved with the newer version, and a library pin that the library has
	// moved past and the cluster never adopted.
	moved.revision = e.ownRevision("moved", newer)
	e.moveHead("profile", moved.head, moved.revision)
	row := e.stored(attachesProfile("all", moved))["id"]
	lib := e.item(true, "time", "cluster", labels("time", "t1"))
	held := e.ownProfile("held", lib.revision)
	e.moveHead("fragment", lib.head, e.revision(true, "time", "cluster", labels("time", "t2")))
	e.stored(attachesProfile("all", held))

	// A pin that moves after the write: the row stands as one that does not fit, and is not applied.
	e.moveHead("fragment", ntp.head, e.revision(false, "ntp", "cluster", labels("ntp", "o3")))
	b := e.waiting()
	if got := blockedOf(b, row, blockedDoesNotFit); !strings.HasPrefix(got, "profile moved: ") {
		t.Errorf("blocked %+v", b.Blocked)
	}
	if got := b.line("", nodeLabel("ntp")); strings.Contains(got, "o2") {
		t.Errorf("the refused row is applied: %q", got)
	}
}

// §3.7 "What each act does": an attached profile brings all its fragments.
func TestProfileComparison(t *testing.T) {
	e := newItemEnv(t)
	base := e.sharedProfile("base", e.item(true, "ntp", "cluster", labels("ntp", "l1")).revision,
		e.item(true, "logs", "site", labels("logs", "g1")).revision)
	made := e.stored(attachesProfile("all", base))
	b := e.waiting()
	for name, value := range map[string]string{"ntp": "l1", "logs": "g1"} {
		want := "none => place " + value + "; from all waiting WITH A REVISION " + value + " | true 1"
		if got := b.line("", nodeLabel(name)); got != want {
			t.Errorf("%s: %s; want %s (%v)", name, got, want, b.changed())
		}
		i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel(name) })
		if i < 0 || !slices.Equal(b.Settings[i].Changes, []string{made["id"].(string)}) {
			t.Errorf("%s: %+v", name, b.Settings)
		}
	}
	if b.Blocked == nil || len(b.Blocked) != 0 || b.Compared == nil || !*b.Compared {
		t.Errorf("compared %v blocked %+v", b.Compared, b.Blocked)
	}
	e.empty()
	e.stored(attachesProfile("controlplane", base))
	if got := e.waiting().line("", nodeLabel("ntp")); got != "" {
		t.Errorf("a control planes' row reaches a worker: %s", got)
	}
}

// A detached profile takes all of its versions away, but one that the machine holds from another
// source. A newer revision attached takes the place of the stored one.
func TestProfileTakesAway(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	logs := e.item(true, "logs", "site", labels("logs", "g1"))
	base := e.sharedProfile("base", ntp.revision, logs.revision)
	extra := e.sharedProfile("extra", ntp.revision)
	check := func(label, want string, bodies ...string) {
		t.Helper()
		if got := e.labelWith(label, bodies...); got != want {
			t.Errorf("%s with %v: %q; want %q", label, bodies, got, want)
		}
	}
	e.assign([]string{"base"})
	check("ntp", "l1 -", detachesProfile("all", base))
	check("logs", "g1 -", detachesProfile("worker", base))
	check("ntp", "l1 l1", detachesProfile("controlplane", base))
	// A fragment's detach leaves what the profile brings.
	check("ntp", "l1 l1", detaches("all", ntp))

	newer := libItem{base.head, e.sharedProfileRevision("base", e.revision(true, "ntp", "cluster", labels("ntp", "l2")))}
	e.moveHead("profile", base.head, newer.revision)
	check("ntp", "l1 l2", attachesProfile("all", newer))
	check("logs", "g1 -", attachesProfile("all", newer))

	e.assign([]string{"base", "extra"})
	check("ntp", "l1 l1", detachesProfile("all", base))
	check("logs", "g1 -", detachesProfile("all", base))
	check("ntp", "l1 -", detachesProfile("all", base), detachesProfile("all", extra))

	e.adopt("fragment", "ntp", ntp.head, ntp.revision, 1)
	e.assign([]string{"base"}, "cluster/ntp")
	check("ntp", "l1 l1", detachesProfile("all", base))
	check("logs", "g1 -", detachesProfile("all", base))
	// It goes only with both of its sources.
	check("ntp", "l1 -", detachesProfile("all", base), detaches("all", ntp))
	check("ntp", "l1 -", detaches("all", ntp), detachesProfile("all", base))
}

// §3.7 test 9: a profile of three layers detached at the workers goes whole from a worker, and a
// control plane keeps all of it.
func TestProfileThreeLayers(t *testing.T) {
	e := newItemEnv(t)
	base := e.sharedProfile("base", e.item(true, "ntp", "cluster", labels("ntp", "l1")).revision,
		e.item(true, "logs", "site", labels("logs", "g1")).revision,
		e.item(true, "disks", "role", labels("disks", "d1")).revision)
	e.assign([]string{"base"})
	for role, gone := range map[string]bool{"worker": true, "controlplane": false} {
		e.role(role)
		for name, value := range map[string]string{"ntp": "l1", "logs": "g1", "disks": "d1"} {
			want := value + " " + value
			if gone {
				want = value + " -"
			}
			if got := e.labelWith(name, detachesProfile("worker", base)); got != want {
				t.Errorf("%s of a %s: %q; want %q", name, role, got, want)
			}
		}
	}
}

// A version that loses one of its two sources stands where the other one composes it, and today's
// order decides from there.
func TestProfileSourceLeft(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("k", "n1"))
	other := e.item(true, "other", "cluster", labels("k", "o1"))
	base := e.sharedProfile("base", ntp.revision)
	e.adopt("fragment", "ntp", ntp.head, ntp.revision, 1)
	e.adopt("fragment", "other", other.head, other.revision, 1)
	e.assign([]string{"base"}, "cluster/other", "cluster/ntp")
	// The profile composes ntp before other: without it, ntp comes after.
	if got := e.labelWith("k", detachesProfile("all", base)); got != "o1 n1" {
		t.Errorf("without the profile: %q", got)
	}
	if got := e.labelWith("k", detaches("all", ntp)); got != "" && got != "o1 o1" {
		t.Errorf("without the assignment's own: %q", got)
	}

	// The row that moves a version in the order is one of the setting's changes.
	e.empty()
	row := e.stored(detachesProfile("all", base))["id"].(string)
	b := e.waiting()
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("k") })
	if i < 0 || !slices.Contains(b.Settings[i].Changes, row) {
		t.Errorf("changes of k without %s: %+v", row, b.Settings)
	}
}

// The comparison with a waiting attach of a profile gives what a machine that is assigned the profile
// has, at each setting that the imported text does not give: there a newly attached item and an
// assigned one differ, because the attached one does not win over that text (§3.7, "A setting that
// today's order still decides"). The rows give one answer in every order of writing.
func TestProfileAsAssigned(t *testing.T) {
	e := newItemEnv(t)
	const imported = "/machine/env/BW_OWN" // of newItemEnv's imported text alone: "mine"
	base := e.sharedProfile("base", e.item(true, "ntp", "cluster", labels("ntp", "l1")).revision,
		e.item(true, "logs", "site", labels("logs", "g1")).revision,
		e.item(true, "env", "cluster", "version: v1alpha1\nmachine:\n  env:\n    BW_OWN: profile\n").revision)
	old := e.sharedProfile("old", e.item(true, "disks", "cluster", labels("disks", "d1")).revision)
	names := []string{"ntp", "logs", "disks"}
	answers := func(bodies ...string) (out []string) {
		t.Helper()
		for _, name := range names {
			out = append(out, e.labelWith(name, bodies...))
		}
		return out
	}
	e.assign([]string{"old"})
	rows := []string{attachesProfile("all", base), detachesProfile("worker", old)}
	got := answers(rows...)
	if other := answers(rows[1], rows[0]); !slices.Equal(got, other) {
		t.Errorf("in the other order %v; want %v", other, got)
	}
	if got := e.waiting().line("", imported); !strings.HasPrefix(got, "place mine") || !strings.Contains(got, "=> place mine") {
		t.Errorf("the imported text's own setting: %q", got)
	}
	e.empty()
	e.assign([]string{"base"})
	assigned := e.read(e.human("h-importer"))
	for j, name := range names {
		want := assigned.line("", nodeLabel(name))
		_, would, _ := strings.Cut(got[j], " ")
		if want == "" {
			want = "-"
		} else {
			_, want, _ = strings.Cut(want, " ")
		}
		if would != want {
			t.Errorf("%s: attached %q; assigned %q", name, got[j], want)
		}
	}
}

// Two rows that bring two versions of a name are both taken and both blocked, each naming what
// brings the other.
func TestProfileTwoVersions(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l2"))
	first := e.revision(true, "ntp", "cluster", labels("ntp", "l1"))
	early, later := e.sharedProfile("early", first), e.sharedProfile("later", ntp.revision)
	rows := []any{e.stored(attachesProfile("all", early))["id"], e.stored(attachesProfile("all", later))["id"]}
	b := e.waiting()
	for i, other := range []string{"later", "early"} {
		if got := blockedOf(b, rows[i], blockedPlace); !strings.Contains(got, "ntp") || !strings.Contains(got, other) {
			t.Errorf("row %d: %q (%+v)", i, got, b.Blocked)
		}
	}

	// The block lists the settings of that fragment alone.
	e.empty()
	logs := e.item(true, "logs", "cluster", labels("logs", "g1"))
	both := e.stored(attachesProfile("all", e.sharedProfile("both", first, logs.revision)))["id"]
	e.stored(attachesProfile("all", later))
	b = e.waiting()
	n := slices.IndexFunc(b.Blocked, func(x comparisonBlocked) bool { return x.Change == both && x.Kind == blockedPlace })
	if n < 0 || len(b.Blocked[n].Settings) != 1 || b.Blocked[n].Settings[0].Pointer != nodeLabel("ntp") {
		t.Errorf("beside another profile: %+v", b.Blocked)
	}

	// So is one beside a version that the machine's assignment names by itself.
	e.empty()
	e.adopt("fragment", "ntp", ntp.head, ntp.revision, 1)
	e.assign(nil, "cluster/ntp")
	row := e.stored(attachesProfile("all", early))["id"]
	b = e.waiting()
	if got := blockedOf(b, row, blockedPlace); !strings.Contains(got, "ntp") || !strings.Contains(got, "early") {
		t.Errorf("beside the assignment's own: %q (%+v)", got, b.Blocked)
	}
}

// A fragment is attached or not beside the profile rows that wait, as it is beside the stored ones.
func TestProfileRowsAndFragmentAttach(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l2"))
	pinned := e.revision(true, "ntp", "cluster", labels("ntp", "l1"))
	base := e.sharedProfile("base", pinned)
	old := libItem{ntp.head, pinned}
	comes := func(name, body string) {
		t.Helper()
		p := e.refused(name, author, body, 409, "comes-with-profile")
		if profile, _ := p["profile"].(map[string]any); profile["name"] != "base" || profile["id"] != base.head {
			t.Errorf("%s names %v", name, p["profile"])
		}
	}

	// A profile that only waits brings its version.
	e.stored(attachesProfile("all", base))
	comes("beside a waiting attach", attach("worker", ntp))
	e.stored(attach("worker", old))

	// A waiting detach of a stored profile lets another version in; its undo blocks the row.
	e.empty()
	e.assign([]string{"base"})
	comes("beside the stored profile", attach("all", ntp))
	detached := e.stored(detachesProfile("all", base))
	row := e.stored(attach("all", ntp))["id"]
	if b := e.waiting(); len(b.Blocked) != 0 {
		t.Errorf("blocked %+v", b.Blocked)
	}
	rec := e.do(e.api, call{method: "DELETE", key: "k-undo-profile-00002", token: author, path: fmt.Sprintf(
		"%s/clusters/%s/changes/%s?baseRevision=%.0f", prefix, e.cluster, detached["id"], detached["revision"])})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body)
	}
	b := e.waiting()
	if got := blockedOf(b, row, blockedPlace); !strings.Contains(got, "ntp") || !strings.Contains(got, "base") {
		t.Errorf("after the undo: %+v", b.Blocked)
	}

	// A waiting attach of a newer revision of the stored profile takes its place.
	e.empty()
	newer := libItem{base.head, e.sharedProfileRevision("base", ntp.revision)}
	e.moveHead("profile", base.head, newer.revision)
	e.stored(attachesProfile("all", newer))
	e.stored(attach("all", ntp))
}

// The references of a fragment that an attached profile pins count, whoever owns the revision.
func TestProfileReferences(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	own := e.referencing("creds", "pw", "seen", "sentinel-plain")
	shared := e.revision(true, "shared-creds", "cluster", labels("tok", "not-a-real-secret"),
		ingest.Path{Pointer: []string{"machine", "nodeLabels", "tok"}})
	e.head(true, "shared-creds", "cluster", shared)
	for label, profile := range map[string]libItem{"pw": e.ownProfile("vault", own.revision), "tok": e.sharedProfile("shared-vault", shared)} {
		e.empty()
		typed := set("all", "", nodeLabel(label), "v")
		e.stored(typed)
		e.empty()
		e.stored(attachesProfile("all", profile))
		refusal := e.refused("a value over the reference of "+label, author, typed, 422, "secret-not-here")
		body, _ := e.compare(e.robot)
		for _, text := range []string{body, strings.Join([]string{refusal["detail"].(string)}, "")} {
			if strings.Contains(text, "sentinel-plain") || strings.Contains(text, "not-a-real-secret") {
				t.Errorf("a value of an attached text is told: %s", text)
			}
		}
		e.stored(set("all", "", "/machine/env/BW_Y", "v"))
	}
}

// The texts that a profile's row attaches are counted before one of them is read.
func TestProfileBoundBeforeRead(t *testing.T) {
	e := newItemEnv(t)
	broken := e.item(false, "broken", "cluster", labels("broken", "b1"))
	big := e.item(false, "big", "cluster", labels("big", "g1"))
	e.stored(attachesProfile("all", e.ownProfile("base", broken.revision, big.revision)))
	overwrite(t, e.buildEnv, "fragment_revision", broken.revision, "\t: [")
	overwrite(t, e.buildEnv, "fragment_revision", big.revision, "# "+strings.Repeat("x", maxComparedText)+"\n")
	raw, b := e.compare(e.human("h-importer"))
	if b.Compared == nil || *b.Compared || b.Reason != unreadLarge || b.Unreadable != unreadableChanges ||
		len(b.Settings) != 0 || len(b.Changes) != 1 {
		t.Errorf("%.600s", raw)
	}
}

// A write of a profile row and a save or a taking out of the profile wait for one another, in both
// orders.
func TestProfileAttachAndTakingOut(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	type answer struct {
		code int
		raw  string
	}
	write := func(body string) <-chan answer {
		out := make(chan answer, 1)
		go func() {
			code, _, raw := e.post(author, body, "")
			out <- answer{code, raw}
		}()
		return out
	}
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))

	gone := e.sharedProfile("gone", ntp.revision)
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	mustExec(t, tx, `UPDATE profile SET head_revision_id = NULL, head_revision = 2 WHERE id = $1`, gone.head)
	attached := write(attachesProfile("all", gone))
	waitForLockWaits(t, e.db, 1)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if a := <-attached; a.code != http.StatusUnprocessableEntity || !strings.Contains(a.raw, "library-removed") {
		t.Errorf("an attach behind a taking out: %d %s", a.code, a.raw)
	}

	// The write first: it is stopped at its row, by an uncommitted row of the same target.
	kept := e.sharedProfile("kept", ntp.revision)
	if tx, err = e.db.Begin(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	mustExec(t, tx, `INSERT INTO waiting_change (id, cluster, act, place, profile, text, author, at, revision)
		VALUES ($1, $2, 'detach', 'all', $3, '', $4, now(), 1000000)`,
		id.New(id.Change), e.cluster, kept.head, e.principalOf("h-author"))
	attached = write(attachesProfile("all", kept))
	waitForLockWaits(t, e.db, 1)
	taken := make(chan error, 1)
	go func() {
		_, err := e.db.Exec(`UPDATE profile SET head_revision_id = NULL, head_revision = 2 WHERE id = $1`, kept.head)
		taken <- err
	}()
	waitForLockWaits(t, e.db, 2)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if a := <-attached; a.code != http.StatusCreated {
		t.Errorf("the write before a taking out: %d %s", a.code, a.raw)
	}
	if err := <-taken; err != nil {
		t.Errorf("the taking out behind a write: %v", err)
	}
}

// §3.7: a secret that a waiting attach of a profile brings for a card counts for the card's write.
func TestProfileCardBehindAWaitingAttach(t *testing.T) {
	imported := importedText(t, comparisonImport(t, "mine"), yamlDoc("LinkConfig", "name: eth0\nmtu: 9000\n"))
	e := &itemEnv{comparisonEnv: newComparisonEnv(t, imported, comparisonFragment(), "")}
	e.api = e.buildWith(deps{ing: &fakeIngester{latest: 1}}, options{})
	frv := e.revision(false, "uplink", "cluster", "version: v1alpha1\nmachine:\n  network:\n    interfaces:\n"+
		"      - interface: eth0\n        addresses: [not-a-real-secret]\n",
		ingest.Path{Pointer: []string{"machine", "network", "interfaces", "0", "addresses", "0"}})
	e.head(false, "uplink", "cluster", frv)
	author := e.human("h-author")
	e.stored(attachesProfile(e.machine, e.ownProfile("net", frv)))
	e.refused("a card over the reference of an attached profile", author,
		cardBody(e.machine, "eth0", list("192.0.2.10/24"), nil, false), 422, "secret-not-here")
	e.stored(cardBody(e.machine, "eth1", list("192.0.2.11/24"), nil, false))
}

// §3.7: a waiting attach of a profile that the write would no longer take counts for a fragment
// write no more than for the comparison.
func TestProfileStaleRowBesideFragment(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	own := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	e.stored(attachesProfile("all", e.ownProfile("net", own.revision)))
	newer := libItem{own.head, e.revision(false, "ntp", "cluster", labels("ntp", "o2"))}
	e.moveHead("fragment", own.head, newer.revision)
	e.stored(attach("all", newer))

	// And the stored profile that such a row would have replaced is still judged.
	e.empty()
	logs := e.item(false, "logs", "cluster", labels("logs", "g1"))
	base := e.ownProfile("base", e.item(false, "time", "cluster", labels("time", "t1")).revision)
	e.assign([]string{"base"})
	e.stored(attachesProfile("all", base))
	e.moveHead("profile", base.head, e.ownRevision("base", logs.revision))
	later := libItem{logs.head, e.revision(false, "logs", "cluster", labels("logs", "g2"))}
	e.moveHead("fragment", logs.head, later.revision)
	e.refused("beside the stored profile that stays", author, attach("all", later), 409, "comes-with-profile")
}

// §3.7: two revisions of one profile that come to reach one machine are not both applied without a
// word, also where they pin nothing of one name.
func TestProfileTwoRevisionsOfOne(t *testing.T) {
	e := newItemEnv(t)
	e.role("")
	first := e.sharedProfile("base", e.item(true, "ntp", "cluster", labels("ntp", "l1")).revision)
	second := libItem{first.head, e.sharedProfileRevision("base", e.item(true, "logs", "cluster", labels("logs", "g1")).revision)}
	e.moveHead("profile", first.head, second.revision)
	rows := []any{e.stored(attachesProfile(e.machine, first))["id"], e.stored(attachesProfile("worker", second))["id"]}
	e.role("worker")
	b := e.waiting()
	for i, row := range rows {
		if got := blockedOf(b, row, blockedPlace); !strings.Contains(got, "profile base") {
			t.Errorf("row %d: %q (%+v)", i, got, b.Blocked)
		}
	}
}

// §3.7: the refusal names the same profile whichever row was written first.
func TestProfileNamedByName(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l2"))
	pinned := e.revision(true, "ntp", "cluster", labels("ntp", "l1"))
	for _, name := range []string{"zeta", "alpha"} {
		e.stored(attachesProfile("all", e.sharedProfile(name, pinned)))
	}
	p := e.refused("beside two", author, attach("all", ntp), 409, "comes-with-profile")
	if profile, _ := p["profile"].(map[string]any); profile["name"] != "alpha" {
		t.Errorf("names %v", p["profile"])
	}
}

// The message of two versions names the profile also where a row of the fragment brought the same
// revision to the same place before the profile did.
func TestProfileNamedBesideDirect(t *testing.T) {
	e := newItemEnv(t)
	e.role("")
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l2"))
	first := libItem{ntp.head, e.revision(true, "ntp", "cluster", labels("ntp", "l1"))}
	e.stored(attach(e.machine, first))
	e.stored(attachesProfile(e.machine, e.sharedProfile("base", first.revision)))
	row := e.stored(attach("worker", ntp))["id"]
	e.role("worker")
	b := e.waiting()
	if got := blockedOf(b, row, blockedPlace); !strings.Contains(got, "base") {
		t.Errorf("%q (%+v)", got, b.Blocked)
	}
	// Each side's message, also of the row whose text stood before the profile brought it.
	for _, x := range b.Blocked {
		if x.Kind == blockedPlace && strings.HasPrefix(x.Message, "fragment ntp:") && !strings.Contains(x.Message, "base") {
			t.Errorf("%+v", x)
		}
	}
}

// A pin that stands already is no side of the row that attaches its profile, so no refusal is laid
// on that row for it.
func TestProfileStandingPinIsNoSide(t *testing.T) {
	text := func(revision string) placedText {
		return placedText{revision: revision, Text: places.Text{At: places.Place{Kind: places.All}}}
	}
	row := &waitingRow{id: "row"}
	w := waitingItems{rows: []*waitingRow{row}, composed: []string{"a"},
		attach: map[string][]placedText{"row": {text("a"), text("b")}}}
	w.apply([]placedText{{Text: places.Text{Own: true}}, text("a")})
	if !slices.Equal(row.in, []int{2}) {
		t.Errorf("the row stands in %v", row.in)
	}
}

// A newer revision of a profile that pins the same fragments in another order is compared in that
// order, as a machine that is assigned it composes them.
func TestProfilePinOrder(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("k", "n1"))
	other := e.item(true, "other", "cluster", labels("k", "o1"))
	first := e.sharedProfile("base", ntp.revision, other.revision)
	second := libItem{first.head, e.sharedProfileRevision("base", other.revision, ntp.revision)}
	e.moveHead("profile", first.head, second.revision)
	e.assign([]string{"base"})
	if got := e.labelWith("k", attachesProfile("all", second)); got != "o1 n1" {
		t.Errorf("in the newer order: %q", got)
	}
}

// A newer revision of a profile that replaces one of its pins keeps the pins in their order.
func TestProfilePinUpdated(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("k", "n1"))
	other := e.item(true, "other", "cluster", labels("k", "o1"))
	first := e.sharedProfile("base", ntp.revision, other.revision)
	second := libItem{first.head, e.sharedProfileRevision("base", ntp.revision, e.revision(true, "other", "cluster", labels("k", "o2")))}
	e.assign([]string{"base"})
	e.moveHead("profile", first.head, second.revision)
	if got := e.labelWith("k", attachesProfile("all", second)); got != "o1 o2" {
		t.Errorf("with the updated pin: %q", got)
	}
}

// A row that changes which of two versions comes first is one of the setting's changes, also where the
// version that its route brought keeps its position.
func TestProfileOrderLeft(t *testing.T) {
	e := newItemEnv(t)
	y := e.item(true, "y", "cluster", labels("y", "y1"))
	x := e.item(true, "x", "cluster", labels("k", "x1"))
	z := e.item(true, "z", "cluster", labels("k", "z1"))
	base := e.sharedProfile("base", y.revision, x.revision)
	for name, i := range map[string]libItem{"x": x, "y": y, "z": z} {
		e.adopt("fragment", name, i.head, i.revision, 1)
	}
	e.assign([]string{"base"}, "cluster/z", "cluster/x", "cluster/y")
	if got := e.labelWith("k", detachesProfile("all", base)); got != "z1 x1" {
		t.Errorf("without the profile: %q", got)
	}
	e.empty()
	row := e.stored(detachesProfile("all", base))["id"].(string)
	b := e.waiting()
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("k") })
	if i < 0 || !slices.Contains(b.Settings[i].Changes, row) {
		t.Errorf("changes of k without %s: %+v", row, b.Settings)
	}
}

// A detached profile is not named as the source of what another route still brings.
func TestProfileDetachedIsNoSource(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	base := e.sharedProfile("base", ntp.revision)
	e.adopt("fragment", "ntp", ntp.head, ntp.revision, 1)
	e.assign([]string{"base"}, "cluster/ntp")
	row := e.stored(detachesProfile("all", base))["id"].(string)
	b := e.waiting()
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("ntp") })
	if i < 0 || !slices.Contains(b.Settings[i].Changes, row) || b.Settings[i].Would.From == nil || b.Settings[i].Would.From.Profile != "" {
		got, _ := json.Marshal(b.Settings)
		t.Errorf("after the detach: %s", got)
	}
}

// §3.7: where one fragment revision stands at two places, each text names the profile that brings it
// at its place, and none where no profile does.
func TestProfileNamedByPlace(t *testing.T) {
	type world struct {
		e    *itemEnv
		ntp  libItem
		p, q libItem // two profiles that pin ntp's revision
	}
	atAll := func(w world) string { return attachesProfile("all", w.p) }
	atWorkers := func(w world) string { return attachesProfile("worker", w.q) }
	for _, c := range []struct {
		name     string
		assigned []string // profiles
		selected []string // fragments
		rows     []func(world) string
		would    string // value, place and profile of the winner
		all      string // the profile of the text at all machines that it beats or matches
	}{
		{"an attach at all and one at the workers", nil, nil, []func(world) string{atAll, atWorkers}, "l1 role q", "p"},
		{"the same, written the other way round", nil, nil, []func(world) string{atWorkers, atAll}, "l1 role q", "p"},
		{"an attach at the workers beside an assigned profile", []string{"p"}, nil, []func(world) string{atWorkers}, "l1 role q", "p"},
		{"the assigned profile detached", []string{"p"}, nil, []func(world) string{atWorkers,
			func(w world) string { return detachesProfile("all", w.p) }}, "l1 role q", ""},
		{"an attach at the workers beside an assigned name", nil, []string{"cluster/ntp"}, []func(world) string{atWorkers}, "l1 role q", ""},
		{"a fragment at the workers, a profile at all", nil, nil, []func(world) string{atAll,
			func(w world) string { return attach("worker", w.ntp) }}, "l1 role ", "p"},
		{"a profile at the workers, a fragment at all", nil, nil, []func(world) string{atWorkers,
			func(w world) string { return attach("all", w.ntp) }}, "l1 role q", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newItemEnv(t)
			e.role("worker")
			w := world{e: e, ntp: e.item(true, "ntp", "cluster", labels("ntp", "l1"))}
			w.p, w.q = e.sharedProfile("p", w.ntp.revision), e.sharedProfile("q", w.ntp.revision)
			e.adopt("fragment", "ntp", w.ntp.head, w.ntp.revision, 1)
			if c.assigned != nil || c.selected != nil {
				e.assign(c.assigned, c.selected...)
			}
			for _, row := range c.rows {
				e.stored(row(w))
			}
			b := e.waiting()
			i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel("ntp") })
			if i < 0 || b.Settings[i].Would == nil || b.Settings[i].Would.From == nil {
				t.Fatalf("no winner: %+v %+v", b.Settings, b.Blocked)
			}
			would := b.Settings[i].Would
			if got := outcome(would.configurationValue) + " " + would.From.Place + " " + would.From.Profile; got != c.would {
				t.Errorf("would is %q; want %q", got, c.would)
			}
			for _, s := range slices.Concat(would.Beats, would.Same) {
				if s.Fragment == "ntp" && s.Place == "all" && s.Profile != c.all {
					t.Errorf("the text at all names %q; want %q", s.Profile, c.all)
				}
			}
		})
	}
}

// wouldBe is what the comparison says the machine would get at the node label name.
func wouldBe(t *testing.T, b comparisonBody, name string) *comparedValue {
	t.Helper()
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel(name) })
	if i < 0 || b.Settings[i].Would == nil {
		t.Fatalf("no value at %s: %+v %+v", name, b.Settings, b.Blocked)
	}
	return b.Settings[i].Would
}

// besides is the profile of the fragment's text at the place among what a value beats or matches.
func besides(t *testing.T, v *comparedValue, fragment, place string) string {
	t.Helper()
	sides := slices.Concat(v.Beats, v.Same, v.Sides)
	n := slices.IndexFunc(sides, func(s configurationSide) bool { return s.Fragment == fragment && s.Place == place })
	if n < 0 {
		got, _ := json.Marshal(v)
		t.Fatalf("no %s at %s: %s", fragment, place, got)
	}
	return sides[n].Profile
}

// §3.7: a newer revision of an assigned profile that now pins what a later profile brings is the one
// that composes it, so at the same place the value names it. At another place each text keeps its own.
func TestProfileNamedByNewerRevision(t *testing.T) {
	for place, want := range map[string]string{"all": "p", "worker": "p"} {
		t.Run(place, func(t *testing.T) {
			e := newItemEnv(t)
			e.role("worker")
			other := e.item(true, "other", "cluster", labels("other", "o1"))
			ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
			first := e.sharedProfile("p", other.revision)
			second := libItem{first.head, e.sharedProfileRevision("p", other.revision, ntp.revision)}
			e.sharedProfile("q", ntp.revision)
			e.assign([]string{"p", "q"})
			e.moveHead("profile", first.head, second.revision)
			e.stored(attachesProfile(place, second))
			would := wouldBe(t, e.waiting(), "ntp")
			if would.From == nil || would.From.Profile != want {
				t.Fatalf("would is from %+v; want the profile %s", would.From, want)
			}
			if place == "worker" {
				if got := besides(t, would, "ntp", "all"); got != "q" {
					t.Errorf("the text at all names %q; want q", got)
				}
			}
		})
	}
}

// §3.7: what a setting beats names the profile that brings it at its place, also where the setting
// stays as it is.
func TestProfileNamedWhereBeaten(t *testing.T) {
	for place, want := range map[string]string{"all": "p", "worker": ""} {
		t.Run(place, func(t *testing.T) {
			e := newItemEnv(t)
			e.role("worker")
			x := e.item(true, "x", "cluster", labels("k", "x1"))
			z := e.item(true, "z", "cluster", labels("k", "z1"))
			e.adopt("fragment", "x", x.head, x.revision, 1)
			e.adopt("fragment", "z", z.head, z.revision, 1)
			p := e.sharedProfile("p", x.revision)
			e.assign(nil, "cluster/x", "cluster/z")
			e.stored(attachesProfile(place, p))
			if got := besides(t, wouldBe(t, e.waiting(), "k"), "x", "all"); got != want {
				t.Errorf("the text at all names %q; want %q", got, want)
			}
		})
	}
}

// §3.7: the position that a newer version takes is the one that the selections give after all waiting
// changes. p gave x a position before z; with p detached, x stands by its name, after z.
func TestProfileDetachedMovesPosition(t *testing.T) {
	e := newItemEnv(t)
	first := e.item(true, "x", "cluster", labels("k", "x1"))
	second := libItem{first.head, e.revision(true, "x", "cluster", labels("k", "x2"))}
	z := e.item(true, "z", "cluster", labels("k", "z1"))
	e.adopt("fragment", "x", first.head, first.revision, 1)
	e.adopt("fragment", "z", z.head, z.revision, 1)
	p := e.sharedProfile("p", first.revision)
	e.assign([]string{"p"}, "cluster/z", "cluster/x")
	e.moveHead("fragment", first.head, second.revision)
	e.stored(detachesProfile("all", p))
	e.stored(attach("all", second))
	b := e.waiting()
	would := wouldBe(t, b, "k")
	if got := outcome(would.configurationValue); got != "x2" || len(b.Blocked) > 0 {
		t.Errorf("would is %q: %+v", got, b.Blocked)
	}
}

// Two revisions of one profile that pin two versions of a fragment block for the profile and for the
// fragment.
func TestProfileTwoRevisionsAndVersions(t *testing.T) {
	e := newItemEnv(t)
	e.role("")
	first := e.sharedProfile("base", e.item(true, "ntp", "cluster", labels("ntp", "l1")).revision)
	second := libItem{first.head, e.sharedProfileRevision("base", e.revision(true, "ntp", "cluster", labels("ntp", "l2")))}
	e.moveHead("profile", first.head, second.revision)
	rows := []any{e.stored(attachesProfile(e.machine, first))["id"], e.stored(attachesProfile("worker", second))["id"]}
	e.role("worker")
	b := e.waiting()
	for i, row := range rows {
		for _, want := range []string{"profile base:", "fragment ntp:"} {
			if !slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool { return x.Change == row && strings.HasPrefix(x.Message, want) }) {
				t.Errorf("row %d lacks %q: %+v", i, want, b.Blocked)
			}
		}
	}
}

// §3.7: a row's text names its profile also where a later revision of that profile, attached at
// another place, no longer pins it. Two rows of one profile reach a machine that got its role later.
func TestProfileNamedByItsOwnRow(t *testing.T) {
	e := newItemEnv(t)
	e.role("")
	x := e.item(true, "x", "cluster", labels("k", "x1"))
	newer := e.revision(true, "x", "cluster", labels("k", "x2"))
	other := e.item(true, "other", "cluster", labels("other", "o1"))
	first := e.sharedProfile("p", x.revision)
	second := libItem{first.head, e.sharedProfileRevision("p", other.revision)}
	row := e.stored(attachesProfile(e.machine, first))["id"]
	e.moveHead("profile", first.head, second.revision)
	e.stored(attachesProfile("worker", second))
	e.adopt("fragment", "x", x.head, newer, 1)
	e.assign(nil, "cluster/x")
	e.role("worker")
	b := e.waiting()
	if !slices.ContainsFunc(b.Blocked, func(m comparisonBlocked) bool {
		return m.Change == row && strings.HasPrefix(m.Message, "fragment x:") && strings.Contains(m.Message, "from the profile p")
	}) {
		t.Errorf("the message of x names no p: %+v", b.Blocked)
	}
}

// §3.7: the overlap refusal names the same row whichever was written first.
func TestProfileOverlapByPlace(t *testing.T) {
	e := newItemEnv(t)
	author := e.human("h-author")
	base := e.sharedProfile("base", e.item(true, "ntp", "cluster", labels("ntp", "l1")).revision)
	e.stored(attachesProfile("worker", base))
	first := e.stored(attachesProfile("controlplane", base))["id"]
	p := e.refused("beside two", author, attachesProfile("all", base), 409, "overlaps")
	if p["change"] != first {
		t.Errorf("names %v; want the control planes' %v", p["change"], first)
	}
}

// §3.7: the order in which changes were written never decides an answer. Each pair of a newer
// revision, an attach, a detach and a typed setting is written in both orders, and each order gives
// what a machine has that is assigned the result, names the source of each value and refuses the same.
func TestProfileOrderOfWrites(t *testing.T) {
	const newer, attached, detached, typed = "newer", "attach", "detach", "setting"
	type world struct {
		e     *itemEnv
		ntp2  libItem
		rows  map[string]string
		final map[string]string // node label -> value and the profile that brings it
	}
	labelsOf := []string{"k", "logs", "disks", "set"}
	build := func(t *testing.T, ops ...string) world {
		e := newItemEnv(t)
		ntp := e.item(true, "ntp", "cluster", labels("k", "n1"))
		other := e.item(true, "other", "cluster", labels("k", "o1"))
		updated := e.revision(true, "other", "cluster", labels("k", "o2"))
		base := e.sharedProfile("base", ntp.revision, other.revision)
		second := libItem{base.head, e.sharedProfileRevision("base", ntp.revision, updated)}
		extra := e.sharedProfile("extra", e.item(true, "logs", "cluster", labels("logs", "g1")).revision)
		old := e.sharedProfile("old", e.item(true, "disks", "cluster", labels("disks", "d1")).revision)
		e.moveHead("profile", base.head, second.revision)
		e.assign([]string{"base", "old"})
		w := world{e: e, ntp2: libItem{ntp.head, e.revision(true, "ntp", "cluster", labels("k", "n2"))}, rows: map[string]string{
			newer: attachesProfile("all", second), attached: attachesProfile("all", extra), detached: detachesProfile("all", old),
			typed: set("all", "", nodeLabel("set"), "s1"),
		}, final: map[string]string{"k": "o1 base", "logs": "-", "disks": "d1 old", "set": "-"}}
		for _, op := range ops {
			switch op {
			case newer:
				w.final["k"] = "o2 base"
			case attached:
				w.final["logs"] = "g1 extra"
			case detached:
				w.final["disks"] = "-"
			case typed:
				w.final["set"] = "s1"
			}
		}
		return w
	}
	said := func(v *comparedValue) string {
		if v == nil {
			return "-"
		}
		out := outcome(v.configurationValue)
		if v.From != nil && v.From.Profile != "" {
			out += " " + v.From.Profile
		}
		return out
	}
	ops := []string{newer, attached, detached, typed}
	for i, a := range ops {
		for _, b := range ops[i+1:] {
			t.Run(a+"+"+b, func(t *testing.T) {
				w := build(t, a, b)
				author := w.e.human("h-author")
				var answers []string
				for _, order := range [][]string{{a, b}, {b, a}} {
					w.e.empty()
					name := map[string]string{}
					for _, op := range order {
						name[w.e.stored(w.rows[op])["id"].(string)] = op
					}
					body := w.e.waiting()
					var answer []string
					for _, label := range labelsOf {
						got := "-"
						n := slices.IndexFunc(body.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel(label) })
						if n >= 0 {
							s := body.Settings[n]
							got = said(s.Would)
							changes := []string{}
							for _, id := range s.Changes {
								changes = append(changes, name[id])
							}
							slices.Sort(changes)
							answer = append(answer, fmt.Sprintf("%s: %s -> %s %v", label, said(s.Stored), got, changes))
						}
						// A setting that no row touches is not listed: the machine keeps what it has.
						if n >= 0 && got != w.final[label] {
							t.Errorf("%v: %s is %q; want %q", order, label, got, w.final[label])
						}
					}
					for _, x := range body.Blocked {
						answer = append(answer, "blocked "+name[x.Change]+": "+x.Message)
					}
					p := w.e.refused("another version of ntp", author, attach("all", w.ntp2), 409, "comes-with-profile")
					profile, _ := p["profile"].(map[string]any)
					answer = append(answer, fmt.Sprintf("refused: %v", profile["name"]))
					answers = append(answers, strings.Join(answer, "\n"))
				}
				if answers[0] != answers[1] {
					t.Errorf("by the order of writing:\n%s\nand:\n%s", answers[0], answers[1])
				}
				// Each value that a change of the pair gives or takes is listed.
				for label, want := range map[string]string{newer: "k", attached: "logs", detached: "disks", typed: "set"} {
					if (label == a || label == b) && !strings.Contains(answers[0], want+": ") {
						t.Errorf("%s is not listed:\n%s", want, answers[0])
					}
				}
			})
		}
	}
}

// Two attached profiles that both bring a new version of what a detached one brought are blocked, and
// the answer is the same whichever was written first.
func TestProfileTwoSuccessors(t *testing.T) {
	e := newItemEnv(t)
	base := e.sharedProfile("base", e.item(true, "ntp", "cluster", labels("ntp", "l1")).revision)
	other := e.item(true, "other", "cluster", labels("ntp", "l9"))
	// The first sets what the imported text sets too, which only the text in the old position wins.
	early := e.sharedProfile("early", e.revision(true, "ntp", "cluster",
		"version: v1alpha1\nmachine:\n  env:\n    BW_OWN: early\n"))
	later := e.sharedProfile("later", e.revision(true, "ntp", "cluster", labels("ntp", "l3")))
	e.adopt("fragment", "other", other.head, other.revision, 1)
	e.assign([]string{"base"}, "cluster/other")
	rows := []string{detachesProfile("all", base), attachesProfile("all", early), attachesProfile("all", later)}
	answer := func(order ...int) string {
		e.empty()
		for _, i := range order {
			e.stored(rows[i])
		}
		b := e.waiting()
		out := []string{}
		for _, pointer := range []string{nodeLabel("ntp"), "/machine/env/BW_OWN"} {
			n := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Pointer == pointer })
			if n < 0 {
				out = append(out, pointer+" not listed")
				continue
			}
			got, _ := json.Marshal(b.Settings[n].Would)
			out = append(out, pointer+" "+string(got))
		}
		for _, x := range b.Blocked {
			out = append(out, x.Message)
		}
		slices.Sort(out)
		return strings.Join(out, "\n")
	}
	first := answer(0, 1, 2)
	for _, order := range [][]int{{0, 2, 1}, {2, 1, 0}, {1, 2, 0}} {
		if got := answer(order...); got != first {
			t.Errorf("order %v:\n%s\nwant:\n%s", order, got, first)
		}
	}
}

// §3.7: what the comparison gives with changes of items that wait is what a machine has on which the
// result is stored. Each case stores that result after the comparison and reads the configuration
// that the server composes of it. Each fragment sets the label "k", which shows the order, and a
// label of its own name.
func TestProfileAsStored(t *testing.T) {
	type items = *itemEnv
	text := func(name, value string) string { return labels("k", value, name, value) }
	// rev is a revision of the library's fragment name. A profile may pin it only where the library has a
	// head of that name, so the first revision of a name gets one.
	rev := func(e items, name, layer, value string) string {
		e.t.Helper()
		frv := e.revision(true, name, layer, text(name, value))
		var heads int
		if err := e.db.QueryRow(`SELECT count(*) FROM fragment WHERE name = $1 AND cluster IS NULL`, name).Scan(&heads); err != nil {
			e.t.Fatal(err)
		}
		if heads == 0 {
			e.head(true, name, layer, frv)
		}
		return frv
	}
	frag := func(e items, name, value string) libItem { return e.item(true, name, "cluster", text(name, value)) }
	newer := func(e items, p libItem, name string, pins ...string) libItem {
		q := libItem{p.head, e.sharedProfileRevision(name, pins...)}
		e.moveHead("profile", p.head, q.revision)
		return q
	}
	direct := func(e items, all map[string]libItem) {
		for name, i := range all {
			e.adopt("fragment", name, i.head, i.revision, 1)
		}
	}
	readopt := func(e items, kind, name, revision string) {
		mustExec(e.t, e.db, `UPDATE library_adoption SET `+kind+`_revision = $3 WHERE cluster = $1 AND name = $2 AND kind = '`+kind+`'`,
			e.cluster, name, revision)
	}
	cases := []struct {
		name string
		// build stores what the machine has, and returns the changes and the store of their result.
		build func(e items) (rows []string, store func())
	}{
		{"a detach beside a newer version that moves a pin", func(e items) ([]string, func()) {
			x, y := rev(e, "x", "cluster", "x1"), frag(e, "y", "y1")
			p, q := e.sharedProfile("p", x), e.sharedProfile("q", y.revision, x)
			e.assign([]string{"p", "q"})
			q2 := newer(e, q, "q", y.revision, rev(e, "x", "cluster", "x2"))
			return []string{detachesProfile("all", p), attachesProfile("all", q2)}, func() {
				e.assign([]string{"q"})
				readopt(e, "profile", "q", q2.revision)
			}
		}},
		{"a newer version drops a pin that is attached directly", func(e items) ([]string, func()) {
			a, b := rev(e, "a", "cluster", "a1"), frag(e, "b", "b1")
			p := e.sharedProfile("p", a, b.revision)
			e.assign([]string{"p"})
			p2 := newer(e, p, "p", a)
			b2 := libItem{b.head, rev(e, "b", "cluster", "b2")}
			e.moveHead("fragment", b.head, b2.revision)
			return []string{attachesProfile("all", p2), attach("all", b2)}, func() {
				e.assign([]string{"p"}, "cluster/b")
				readopt(e, "profile", "p", p2.revision)
				e.adopt("fragment", "b", b.head, b2.revision, 1)
			}
		}},
		{"a library profile over the cluster's own with other layers", func(e items) ([]string, func()) {
			own := func(name, layer, value string) string { return e.revision(false, name, layer, text(name, value)) }
			mine := e.ownProfile("p", own("a", "site", "a1"), own("b", "cluster", "b1"))
			a2, b2 := rev(e, "a", "cluster", "a2"), rev(e, "b", "site", "b2")
			theirs := e.sharedProfile("p", b2, a2)
			e.assign([]string{"p"})
			return []string{attachesProfile("all", theirs)}, func() { e.moveHead("profile", mine.head, nil) }
		}},
		{"an attach over a fragment that is attached directly", func(e items) ([]string, func()) {
			x, z := frag(e, "x", "x1"), frag(e, "z", "z1")
			p := e.sharedProfile("p", x.revision)
			direct(e, map[string]libItem{"x": x, "z": z})
			e.assign(nil, "cluster/z", "cluster/x")
			return []string{attachesProfile("all", p)}, func() { e.assign([]string{"p"}, "cluster/z", "cluster/x") }
		}},
		{"a detach beside a fragment that is attached directly", func(e items) ([]string, func()) {
			x, z := frag(e, "x", "x1"), frag(e, "z", "z1")
			p := e.sharedProfile("p", x.revision)
			direct(e, map[string]libItem{"x": x, "z": z})
			e.assign([]string{"p"}, "cluster/z", "cluster/x")
			return []string{detachesProfile("all", p)}, func() { e.assign(nil, "cluster/z", "cluster/x") }
		}},
		{"a newer version beside a fragment that is attached directly", func(e items) ([]string, func()) {
			x, y := frag(e, "x", "x1"), rev(e, "y", "cluster", "y1")
			p := e.sharedProfile("p", x.revision, y)
			direct(e, map[string]libItem{"x": x})
			e.assign([]string{"p"}, "cluster/x")
			p2 := newer(e, p, "p", y)
			return []string{attachesProfile("all", p2)}, func() { readopt(e, "profile", "p", p2.revision) }
		}},
		{"an attach beside a second profile that brings the fragment", func(e items) ([]string, func()) {
			x, z := rev(e, "x", "cluster", "x1"), rev(e, "z", "cluster", "z1")
			p := e.sharedProfile("p", x)
			e.sharedProfile("q", z, x)
			e.assign([]string{"q"})
			return []string{attachesProfile("all", p)}, func() { e.assign([]string{"q", "p"}) }
		}},
		{"a detach beside a second profile that brings the fragment", func(e items) ([]string, func()) {
			x, z := rev(e, "x", "cluster", "x1"), rev(e, "z", "cluster", "z1")
			p := e.sharedProfile("p", x)
			e.sharedProfile("q", z, x)
			e.assign([]string{"p", "q"})
			return []string{detachesProfile("all", p)}, func() { e.assign([]string{"q"}) }
		}},
		{"a newer version beside a second profile that brings the fragment", func(e items) ([]string, func()) {
			x, w, z := rev(e, "x", "cluster", "x1"), rev(e, "w", "cluster", "w1"), rev(e, "z", "cluster", "z1")
			p := e.sharedProfile("p", x, w)
			e.sharedProfile("q", z, x)
			e.assign([]string{"p", "q"})
			p2 := newer(e, p, "p", w)
			return []string{attachesProfile("all", p2)}, func() { readopt(e, "profile", "p", p2.revision) }
		}},
		{"an attach in two layers", func(e items) ([]string, func()) {
			p := e.sharedProfile("p", rev(e, "s", "site", "s1"), rev(e, "c", "cluster", "c1"))
			z := frag(e, "z", "z1")
			direct(e, map[string]libItem{"z": z})
			e.assign(nil, "cluster/z")
			return []string{attachesProfile("all", p)}, func() { e.assign([]string{"p"}, "cluster/z") }
		}},
		{"a detach in two layers", func(e items) ([]string, func()) {
			p := e.sharedProfile("p", rev(e, "s", "site", "s1"), rev(e, "c", "cluster", "c1"))
			z := frag(e, "z", "z1")
			direct(e, map[string]libItem{"z": z})
			e.assign([]string{"p"}, "cluster/z")
			return []string{detachesProfile("all", p)}, func() { e.assign(nil, "cluster/z") }
		}},
		{"a newer version in two layers", func(e items) ([]string, func()) {
			s, c := rev(e, "s", "site", "s1"), rev(e, "c", "cluster", "c1")
			p := e.sharedProfile("p", s, c)
			e.assign([]string{"p"})
			p2 := newer(e, p, "p", rev(e, "s", "site", "s2"), c)
			return []string{attachesProfile("all", p2)}, func() { readopt(e, "profile", "p", p2.revision) }
		}},
		{"a detach and an attach", func(e items) ([]string, func()) {
			x, y, z := frag(e, "x", "x1"), frag(e, "y", "y1"), frag(e, "z", "z1")
			q, p := e.sharedProfile("q", x.revision), e.sharedProfile("p", y.revision)
			direct(e, map[string]libItem{"y": y, "z": z})
			e.assign([]string{"q"}, "cluster/z", "cluster/y")
			return []string{detachesProfile("all", q), attachesProfile("all", p)},
				func() { e.assign([]string{"p"}, "cluster/z", "cluster/y") }
		}},
		{"a newer version and an attach", func(e items) ([]string, func()) {
			x, y := rev(e, "x", "cluster", "x1"), rev(e, "y", "cluster", "y1")
			z := frag(e, "z", "z1")
			q, p := e.sharedProfile("q", x, y), e.sharedProfile("p", z.revision)
			direct(e, map[string]libItem{"z": z})
			e.assign([]string{"q"}, "cluster/z")
			q2 := newer(e, q, "q", y, x)
			return []string{attachesProfile("all", q2), attachesProfile("all", p)}, func() {
				e.assign([]string{"q", "p"}, "cluster/z")
				readopt(e, "profile", "q", q2.revision)
			}
		}},
	}
	// said is who gives a setting and what stands behind it, without the place and whether it waits.
	said := func(v configurationValue, from *configurationSide, beats []configurationSide) string {
		out := outcome(v)
		if from != nil {
			out += " " + from.Fragment + " " + from.Layer + " " + from.Profile
		}
		for _, b := range beats {
			out += " beats " + outcome(b.configurationValue)
		}
		return out
	}
	// What a row attaches stands at the row's place, not at its layer's, so two layers of one profile are
	// two texts at one place, which refuses them where they differ, though the stored result's order
	// decides them (compilation.md §6.3 rule 4, way-of-working.md "Two fragments attached at one place
	// say different things"). The case says which the refusal names: the profile's two, and the fragment
	// that is attached there directly.
	refusedAtK := map[string][]string{"an attach in two layers": {"c", "s", "z"}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newItemEnv(t)
			rows, store := c.build(e)
			asked := e.human("h-importer")
			before := e.read(asked)
			for _, row := range rows {
				e.stored(row)
			}
			body := e.waiting()
			store()
			e.empty()
			after := e.read(asked)
			for _, name := range []string{"k", "a", "b", "c", "s", "w", "x", "y", "z"} {
				of := func(b configurationBody) string {
					i := slices.IndexFunc(b.Settings, func(s configurationSetting) bool { return s.Pointer == nodeLabel(name) })
					if i < 0 {
						return "-"
					}
					return said(b.Settings[i].configurationValue, b.Settings[i].From, b.Settings[i].Beats)
				}
				got := of(before) // a setting that no row touches is not listed: the machine keeps what it has
				i := slices.IndexFunc(body.Settings, func(s comparisonSetting) bool { return s.Pointer == nodeLabel(name) })
				if names := refusedAtK[c.name]; name == "k" && names != nil {
					var sides []string
					if i >= 0 && body.Settings[i].Would != nil {
						for _, side := range body.Settings[i].Would.Sides {
							sides = append(sides, side.Fragment)
						}
					}
					slices.Sort(sides)
					if len(body.Blocked) != 1 || !slices.Equal(sides, names) {
						t.Errorf("k: refused between %v, blocked %v; want one refusal between %v", sides, body.Blocked, names)
					}
					continue
				}
				if i >= 0 {
					got = "-"
					if w := body.Settings[i].Would; w != nil {
						got = said(w.configurationValue, w.From, w.Beats)
					}
				}
				if want := of(after); got != want {
					t.Errorf("%s: compared %q; stored %q", name, got, want)
				}
			}
			for _, x := range body.Blocked {
				t.Logf("blocked %v: %s", x.Settings, x.Message)
			}
			if !*body.Compared {
				t.Errorf("not compared: %+v", body.Blocked)
			}
		})
	}
}

// §3.7: the message of two versions names the profile that brings one of them, whether that is the
// version of the row or the other one, also where the profile stands at another place than the text that
// the message is read from.
func TestProfileNamedBetweenPlaces(t *testing.T) {
	e := newItemEnv(t)
	e.role("")
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	second := libItem{ntp.head, e.revision(true, "ntp", "cluster", labels("ntp", "l2"))}
	base := e.sharedProfile("base", ntp.revision)
	first := e.stored(attach(e.machine, ntp))["id"]
	e.moveHead("fragment", ntp.head, second.revision)
	other := e.stored(attach("worker", second))["id"]
	e.moveHead("fragment", ntp.head, ntp.revision)
	e.stored(attachesProfile("worker", base))
	e.role("worker")
	b := e.waiting()
	for name, row := range map[string]any{"the row of the profile's version": first, "the row of the other version": other} {
		if got := blockedOf(b, row, blockedPlace); !strings.Contains(got, "from the profile base") {
			t.Errorf("%s: %q (%+v)", name, got, b.Blocked)
		}
	}
}

// §3.7 "Secrets", a card: what a waiting attach of a profile brings counts as an attached fragment
// does, and what a waiting detach of one takes away counts while the machine still has it.
func TestProfileCardSecret(t *testing.T) {
	const holds = "version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - interface: eth0\n        addresses: [!bwref uplink]\n"
	for _, act := range []string{"attach", "detach"} {
		t.Run(act, func(t *testing.T) {
			c := newChangeEnv(t, cardOwn())
			c.imported("document", "h-importer")
			importer := c.human("h-importer")
			frv, prv := id.New(id.FragmentRevision), id.New(id.ProfileRevision)
			profile := libItem{id.New(id.Profile), prv}
			tx, err := c.db.Begin() // a revision takes its rows only before it commits
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			mustExec(t, tx, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, now())`, frv, c.cluster, "uplink", "site", holds, c.seed, "[]")
			mustExec(t, tx, `INSERT INTO fragment_reference (revision, name, kind, version, generation) VALUES ($1, $2, $3, $4, $5)`,
				frv, "uplink", "string", 1, "gen/"+c.cluster+"/"+id.New(id.Ingestion)+"/v")
			mustExec(t, tx, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, $3, $4, now())`,
				prv, c.cluster, "cards", c.seed)
			mustExec(t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision, library)
				VALUES ($1, $2, $3, $4, false)`, prv, c.cluster, 0, frv)
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			c.fragmentHead("uplink", "site", frv, 1)
			mustExec(t, c.db, `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
				VALUES ($1, $2, $3, $4, $5, 1, $6, now())`, profile.head, c.cluster, "cluster", "cards", prv, "m3oxmlfh6phr7aigshdydcb4ji")
			body := attachesProfile(c.machine, profile)
			if act == "detach" { // the machine has the profile already
				body = detachesProfile(c.machine, profile)
				asr := id.New(id.AssignmentRevision)
				tx, err := c.db.Begin()
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = tx.Rollback() }()
				mustExec(t, tx, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`,
					asr, c.cluster, c.machine, c.seed)
				mustExec(t, tx, `INSERT INTO assignment_revision_profile (revision, position, profile) VALUES ($1, $2, $3)`, asr, 0, "cards")
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
				mustExec(t, c.db, `UPDATE assignment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE machine = $1`, c.machine, asr)
			}
			decode[map[string]any](t, c.post(importer, body), http.StatusCreated)

			rec := c.post(importer, cardBody(c.machine, "eth0", list("192.0.2.10/24"), nil, false))
			p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
			// A card that a stored item sets up is refused as such, before its secret is asked about.
			if want := map[string]string{"attach": "secret-not-here", "detach": "not-built"}[act]; p["rule"] != want {
				t.Errorf("write: %v", p)
			}
			cards, _ := c.cardsRead(importer)
			var read []configurationCard
			if err := json.Unmarshal([]byte(cards), &read); err != nil {
				t.Fatal(err)
			}
			n := slices.IndexFunc(read, func(x configurationCard) bool { return x.Name == "eth0" })
			if n < 0 || read[n].Unchangeable != p["detail"] {
				t.Fatalf("read: %s", cards)
			}
			// A value that the machine has from a reference today is not shown while its detach waits.
			if act == "detach" && read[n].Addresses != nil {
				t.Errorf("read shows the addresses: %s", cards)
			}
		})
	}
}

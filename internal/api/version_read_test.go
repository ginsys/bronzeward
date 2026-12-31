package api

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// version reads one version of the cluster as the caller of token.
func (b *buildEnv) version(release, token string) versionDetailBody {
	b.t.Helper()
	rec := b.do(b.api, call{method: "GET", path: prefix + "/clusters/" + b.cluster + "/versions/" + release, token: token})
	if cache := rec.Header().Get("Cache-Control"); cache != "no-store" {
		b.t.Fatalf("Cache-Control %q", cache)
	}
	return decode[versionDetailBody](b.t, rec, http.StatusOK)
}

// PA §3.8 "One version": every layer stands at its place (compilation §6.4) or with the machine that
// attaches it, a profile's pin names the profile, and a revision that only a pin reaches is not shown.
func TestVersionPlaces(t *testing.T) {
	t.Parallel()
	b := newBuildEnv(t)
	mustExec(t, b.db, `UPDATE machine SET name = 'walnut' WHERE id = $1`, b.machine)
	b.fragment("one", "cluster", label("one", "a"))
	b.fragment("two", "workload", label("two", "a"))
	b.fragment("three", "override", label("three", "a"))
	ntp := b.sharedFragment("ntp")
	set := b.sharedProfileRevision("shared-set", ntp.older)
	b.adopt("profile", "shared-set", b.sharedProfileHead("shared-set", set), set, 1)
	// A profile that no machine selects pins an adopted shared fragment that no name selects.
	spare := b.sharedFragment("spare")
	b.adopt("fragment", "spare", spare.head, spare.older, 1)
	pinned := spare.older
	b.pinning(pinned)
	b.selectToo([]string{"shared-set"}, "cluster/one", "workload/two", "override/three")
	release, _ := b.published()
	// A machine that joins after the publication is not of the version.
	later := b.do(b.api, machineCall(b.human("h-importer"), "k-machine-later-012345", b.cluster, "1c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c"))
	decode[machineBody](t, later, http.StatusCreated)

	got := b.version(release, b.human("h-author"))
	if got.Release != release || got.Number != 1 || got.MadeBy != madeByPublication {
		t.Fatalf("version %+v", got.versionBody)
	}
	var shown []string
	said := func(i versionItem) string {
		t.Helper()
		shown = append(shown, i.Revision)
		var name string
		var number int
		if err := b.db.QueryRow(`SELECT name, number FROM fragment_revision WHERE id = $1`, i.Revision).Scan(&name, &number); err != nil {
			t.Fatal(err)
		}
		if i.Fragment != name || i.RevisionNumber != number {
			t.Errorf("item %+v; the revision is %s number %d", i, name, number)
		}
		if i.Profile != nil {
			return name + "(" + *i.Profile + ")"
		}
		return name
	}
	places := map[string]string{}
	for _, p := range got.Places {
		var items []string
		for _, i := range p.Items {
			if !slices.Equal(i.Machines, []string{b.machine}) {
				t.Errorf("%s: machines %v", p.Place, i.Machines)
			}
			items = append(items, said(i.versionItem))
		}
		places[p.Place] = strings.Join(items, " ")
	}
	want := map[string]string{"all": "base(standard) network ntp(shared-set) one", "controlplane": "storage", "worker": ""}
	if !maps.Equal(places, want) {
		t.Errorf("places %q; want %q", places, want)
	}
	if len(got.Machines) != 1 {
		t.Fatalf("machines %+v", got.Machines)
	}
	m := got.Machines[0]
	var attached []string
	for _, i := range m.Attached {
		attached = append(attached, said(i))
	}
	if m.Machine != b.machine || m.Name == nil || *m.Name != "walnut" || m.Role == nil || *m.Role != "controlplane" ||
		strings.Join(attached, " ") != "two three" {
		t.Errorf("machine %+v, attached %v", m, attached)
	}
	// The revisions shown are those the release composes for the machine, and no other.
	var composed string
	if err := b.db.QueryRow(composedSQL, release, b.machine).Scan(&composed); err != nil {
		t.Fatal(err)
	}
	fragments := slices.DeleteFunc(strings.Split(composed, ","), func(rev string) bool { return id.MustHave(rev, id.FragmentRevision) != nil })
	slices.Sort(fragments)
	slices.Sort(shown)
	if !slices.Equal(shown, fragments) || slices.Contains(shown, pinned) {
		t.Errorf("shown %v; the release composes %v, and only a pin reaches %s", shown, fragments, pinned)
	}

	for path, status := range map[string]int{
		b.cluster + "/versions/" + id.New(id.Release):              http.StatusNotFound,
		b.cluster + "/versions/" + b.draft:                         http.StatusNotFound,
		id.New(id.Cluster) + "/versions/" + release:                http.StatusNotFound,
		newDraftEnvOn(b.env, "2").cluster + "/versions/" + release: http.StatusNotFound,
		b.cluster + "/versions/" + release + "?nonesuch=1":         http.StatusBadRequest,
	} {
		rec := b.do(b.api, call{method: "GET", path: prefix + "/clusters/" + path, token: b.human("h-author")})
		if rec.Code != status {
			t.Errorf("%s: %d %s; want %d", path, rec.Code, rec.Body, status)
		}
	}
}

// A place is one list for all its machines. Read for one machine, it keeps that machine's order, and
// an item stands twice only where the orders of the machines contradict each other.
func TestVersionMergeOrders(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		own  []string // one machine each, its items in order, a letter each
		want string   // the list, a letter each
	}{
		"same":                {[]string{"ab", "ab"}, "ab"},
		"an earlier item":     {[]string{"b", "ab"}, "ab"},
		"one between":         {[]string{"ac", "abc"}, "abc"},
		"joined by a third":   {[]string{"a", "b", "ba"}, "ba"},
		"nothing":             {[]string{"", ""}, ""},
		"opposite":            {[]string{"ab", "ba"}, "aba"},
		"opposite, and after": {[]string{"abc", "bac"}, "abac"},
		"a bystander first":   {[]string{"c", "abc", "bac"}, "abac"},
		"a circle":            {[]string{"ab", "bc", "ca"}, "abca"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var machines []snapshotMachine
			own := make([][]versionItem, len(c.own))
			for i, items := range c.own {
				machines = append(machines, snapshotMachine{machine: fmt.Sprint(i)})
				for _, r := range items {
					own[i] = append(own[i], versionItem{Revision: string(r)})
				}
			}
			list := mergeOrders(machines, own)
			got := ""
			read := make([]string, len(machines))
			for _, item := range list {
				got += item.Revision
				for i, m := range machines {
					if slices.Contains(item.Machines, m.machine) {
						read[i] += item.Revision
					}
				}
			}
			if got != c.want {
				t.Errorf("list %q, want %q", got, c.want)
			}
			if !slices.Equal(read, c.own) {
				t.Errorf("read by machine %q, want %q", read, c.own)
			}
		})
	}
}

// A version never says less than the release composes: where a selected name's revision is not stored
// with the release, the read fails and the log names the release and the machine. The store's triggers
// refuse such a release, so the test takes a row away.
func TestVersionLostRevision(t *testing.T) {
	t.Parallel()
	for kind, name := range map[string]string{"fragment": "one", "profile": "standard"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			b := newBuildEnv(t)
			b.fragment("one", "cluster", label("one", "a"))
			b.selectToo(nil, "cluster/one")
			release, _ := b.published()
			mustExec(t, b.db, `ALTER TABLE release_source DISABLE TRIGGER USER`)
			mustExec(t, b.db, `DELETE FROM release_source WHERE release = $1 AND kind = $2 AND name = $3`, release, kind, name)
			rec := b.do(b.a, call{method: "GET", path: prefix + "/clusters/" + b.cluster + "/versions/" + release,
				token: b.human("h-viewer")})
			wantProblem(t, rec, http.StatusInternalServerError, "internal-error")
			if !b.logged("release " + release + ", machine " + b.machine + ": no stored revision") {
				t.Error("the log does not name the release and the machine")
			}
		})
	}
}

// The read's statements grow with the version's machines by no more than the check of who reads each
// one's own text: not at all for a caller whom the roles alone refuse, and by its two statements for one
// who reads them.
func TestVersionStatements(t *testing.T) {
	t.Parallel()
	statements := func(t *testing.T, machines int) (viewer, author int) {
		b := newBuildEnv(t)
		b.fragment("own", "override", label("own", "a"))
		ids := []string{b.machine}
		b.readableBase(b.ibr)
		for i := 1; i < machines; i++ {
			rec := b.do(b.api, machineCall(b.human("h-importer"), fmt.Sprintf("k-machine-n-%010d", i), b.cluster,
				fmt.Sprintf("1c6b7d2f-3e4a-4f60-9b0c-%012d", i)))
			m := decode[machineBody](t, rec, http.StatusCreated).ID
			mustExec(t, b.db, `UPDATE machine SET talos_endpoint = $2 WHERE id = $1`, m, fmt.Sprintf("10.55.1.%d:50000", i))
			b.readableFor(m, b.importBase(m, generatedConfig(t, "1.37.1")))
			mustExec(t, b.db, `INSERT INTO draft_source_entry (draft, cluster, kind, machine, assignment_revision)
				VALUES ($1, $2, 'assignment', $3, $4)`, b.draft, b.cluster, m, b.assignmentRevision(m, "override", "own"))
			ids = append(ids, m)
		}
		release, _ := b.published()
		read := func(principal string, text bool) int {
			token := b.human(principal)
			return len(statementsOf(t, b, func() {
				// b.a is the handler whose database statementsOf watches.
				got := decode[versionDetailBody](t, b.do(b.a, call{method: "GET",
					path: prefix + "/clusters/" + b.cluster + "/versions/" + release, token: token}), http.StatusOK)
				if len(got.Machines) != len(ids) {
					t.Fatalf("%d machines; want %d", len(got.Machines), len(ids))
				}
				for _, m := range got.Machines {
					if (m.Document != nil) != text {
						t.Fatalf("%s: own text %q for %s", m.Machine, m.OwnText, principal)
					}
				}
			}))
		}
		return read("h-viewer", false), read("h-author", true)
	}
	viewer2, author2 := statements(t, 2)
	viewer10, author10 := statements(t, 10)
	if viewer10 != viewer2 {
		t.Errorf("a viewer's read took %d statements for 2 machines and %d for 10", viewer2, viewer10)
	}
	if grew := author10 - author2; grew <= 0 || grew > 8*2 {
		t.Errorf("an author's read took %d statements for 2 machines and %d for 10; the check is two for each", author2, author10)
	}
}

// A machine's own text is in the answer for a caller who may read it and for no other, and the answer
// says the same of it as the configuration read says for the same revision.
func TestVersionOwnText(t *testing.T) {
	t.Parallel()
	e := newConfigurationEnv(t, importedText(t, generatedConfig(t, "1.37.1"), label("tier", "mine")), label("tier", "shared"), "")
	e.grant("h-viewer", auth.Author, e.createCluster(e.api, e.human("h-importer"), "k-cluster-b-0123456789"))
	var release string
	if err := e.db.QueryRow(`SELECT desired FROM machine_state WHERE machine = $1`, e.machine).Scan(&release); err != nil {
		t.Fatal(err)
	}
	word := map[string]string{ownRead: ownRead, ownHidden: ownHidden, ownKeys: ownNotRead, ownNotShown: ownNotRead}
	expect := func(when string, want map[string]string) {
		t.Helper()
		for _, name := range slices.Sorted(maps.Keys(want)) {
			token := e.robot
			if name != "service" {
				token = e.human(name)
			}
			m := e.version(release, token).Machines[0]
			// The revision is named only for a caller who reads its text.
			if (m.ImportBase != nil) != (want[name] == ownRead) || (m.ImportBase != nil && *m.ImportBase != e.ibr) {
				t.Errorf("%s, %s: import base %v for %q", when, name, m.ImportBase, want[name])
			}
			if m.OwnText != want[name] {
				t.Errorf("%s, %s: own text %q; want %q", when, name, m.OwnText, want[name])
			}
			if configuration := e.read(token).OwnText; configuration == nil || word[*configuration] != m.OwnText {
				t.Errorf("%s, %s: the configuration read says %v, the version %q", when, name, configuration, m.OwnText)
			}
			switch {
			case m.OwnText != ownRead:
				if m.Document != nil {
					t.Errorf("%s, %s: the answer holds a text the caller does not read", when, name)
				}
			case m.Document == nil:
				t.Errorf("%s, %s: no text", when, name)
			default:
				rec := e.do(e.api, call{method: "GET", path: prefix + "/import-base-revisions/" + e.ibr + "/document", token: token})
				if own := decode[importBaseDocumentBody](t, rec, http.StatusOK).Document; *m.Document != own {
					t.Errorf("%s, %s: another text than the document read gives", when, name)
				}
			}
		}
	}
	const read, not, hidden = ownRead, ownNotRead, ownHidden
	claim := func(set string, args ...any) {
		t.Helper()
		mustExec(t, e.db, `UPDATE staging_claim SET `+set+` WHERE id = (SELECT ingestion FROM operation
			WHERE result ->> 'importBaseRevision' = $1)`, append([]any{e.ibr}, args...)...)
	}
	mustExec(t, e.db, `ALTER TABLE import_base_revision DISABLE TRIGGER USER`)
	mustExec(t, e.db, `UPDATE import_base_revision SET author = $2 WHERE id = $1`, e.ibr, e.principalOf("h-importer"))
	e.readableBase(e.ibr)
	expect("read from the machine", map[string]string{"h-viewer": not, "h-author": read, "h-approver": read, "h-importer": read, "service": not})
	claim(`mode = 'encrypted', source = 'document', review = 'continued', continued_by = $2`, e.principalOf("h-importer"))
	expect("a file", map[string]string{"h-importer": read, "h-author": not, "h-approver": not, "h-viewer": not, "service": not})
	claim(`continued_by = $2`, e.principalOf("h-author"))
	expect("a file another continued", map[string]string{"h-importer": not, "h-author": not})
	claim(`continued_by = $2`, e.principalOf("h-importer"))
	e.hide(e.ibr)
	expect("a hidden file", map[string]string{"h-importer": read, "h-author": hidden, "h-viewer": hidden, "h-approver": not, "service": hidden})
	claim(`source = 'machine'`)
	expect("hidden, read from the machine", map[string]string{"h-author": hidden, "h-approver": read, "h-viewer": hidden})
}

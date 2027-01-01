package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// The profiles that a read of a configuration lists (persistence-api.md §3.1.2).

// profiles is a line for each profile: name, version and owner, what it pins and where it stands.
func (e placeEnv) profiles(list []configurationProfile) string {
	e.t.Helper()
	if list == nil {
		return "no member"
	}
	owner := func(cluster *string) string {
		switch {
		case cluster == nil:
			return "library"
		case *cluster == e.cluster:
			return "own"
		}
		return "another cluster's"
	}
	out := make([]string, 0, len(list))
	for _, p := range list {
		pins := make([]string, 0, len(p.Fragments))
		for _, f := range p.Fragments {
			pins = append(pins, fmt.Sprintf("%s v%d %s", f.Fragment, f.Number, owner(f.Cluster)))
		}
		out = append(out, fmt.Sprintf("%s v%d %s: %s at %s", p.Name, p.Number, owner(p.Cluster), strings.Join(pins, ", "), e.called(p.Machines)))
	}
	return strings.Join(out, " | ")
}

// of is the read of one machine.
func (e placeEnv) of(machine, token string) configurationBody {
	e.t.Helper()
	rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/configuration?machine=" + machine, token: token})
	if rec.Code != http.StatusOK {
		e.t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var b configurationBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		e.t.Fatal(err)
	}
	return b
}

func TestConfigurationProfiles(t *testing.T) {
	e := newPlaceEnv(t)
	e.api = e.buildWith(deps{ing: &fakeIngester{latest: 1}}, options{}) // the write is keyed: it wants fingerprints
	ntp := e.text("ntp", "cluster", label("tier", "a"))
	loser := e.text("loser", "global", label("tier", "b")) // beaten by ntp wherever both stand
	web := e.sharedFragment("web")
	baseHead := e.ownProfile("base", ntp, web.older).head // holds the cluster's own and a library fragment
	e.ownProfile("beaten", loser)
	_, webPrv := e.adoptedSharedProfile("web", web.older)
	// A library profile and the cluster's own of one name: the cluster's own wins.
	e.adoptedSharedProfile("twin", e.sharedRevision("quiet"))
	ownTwin := e.ownProfile("twin", ntp)
	e.ownProfile("empty") // it pins nothing

	cp1 := e.joinsWith("cp1", "controlplane", true, []string{"web", "base", "twin", "beaten", "empty"}, "cluster/ntp")
	// "gone" has no revision: it is not listed, and it is refused for the machine that has an import base.
	w1 := e.joinsWith("w1", "worker", true, []string{"base", "gone"})
	fresh := e.joinsWith("new", "worker", false, []string{"base", "gone"})

	var heads []string
	all := e.at("all")
	for _, p := range all.Profiles {
		heads = append(heads, p.ID)
		// What a person sees and what attach and detach name are the cluster's own, not the library's.
		if p.Name == "twin" && (p.ID != ownTwin.head || p.Revision != ownTwin.revision || len(p.Fragments) != 1 || p.Fragments[0].Revision != ntp) {
			t.Errorf("twin: %+v", p)
		}
	}
	if !slices.Contains(heads, baseHead) {
		t.Errorf("the profile's id is not its head: %v", heads)
	}
	var gone []string
	for _, f := range all.Refused {
		if f.Profile == "gone" {
			gone = append(gone, f.Machines...)
		}
	}
	if !slices.Equal(gone, []string{w1}) {
		t.Errorf("refused for gone: %+v", all.Refused)
	}
	const (
		baseAll = "base v1 own: ntp v1 own, web v1 library at cp1 new w1"
		baseCP  = "base v1 own: ntp v1 own, web v1 library at cp1"
		// A machine without an import base has no role, so it stands at no role's place.
		baseWork = "base v1 own: ntp v1 own, web v1 library at w1"
		rest     = "beaten v1 own: loser v1 own at cp1 | empty v1 own:  at cp1"
		// What the fixture's first machine selects; it has no role either.
		standard = "standard v1 own: base v1 own at first"
		twin     = "twin v1 own: ntp v1 own at cp1"
		webLine  = "web v1 library: web v1 library at cp1"
	)
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
	lines := func(l ...string) string { return strings.Join(l, " | ") }
	check("all", e.profiles(all.Profiles), lines(baseAll, rest, standard, twin, webLine))
	check("control planes", e.profiles(e.at("controlplane").Profiles), lines(baseCP, rest, twin, webLine))
	check("workers", e.profiles(e.at("worker").Profiles), baseWork)
	// A viewer reads no text of a machine's own, and the list carries none.
	check("a machine", e.profiles(e.of(cp1, e.human("h-viewer")).Profiles),
		lines("base v1 own: ntp v1 own, web v1 library at cp1", rest, twin, webLine))
	unbased := e.of(fresh, e.human("h-viewer"))
	check("a machine without an import base", e.profiles(unbased.Profiles), "base v1 own: ntp v1 own, web v1 library at new")
	// Nothing else of it is read: no setting, and no fault for its selections, as before.
	if unbased.Reason == nil || *unbased.Reason != noBase || len(unbased.Settings) != 0 || len(unbased.Refused) != 0 {
		t.Errorf("a machine without an import base: %+v", unbased)
	}
	// The comparison of that machine answers as it did.
	comparison := func(token string) comparisonBody {
		t.Helper()
		rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/changes/comparison?machine=" + fresh, token: token})
		var b comparisonBody
		if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
		}
		return b
	}
	if b := comparison(e.human("h-author")); b.Compared == nil || *b.Compared || b.Reason != noBase || len(b.Settings) != 0 {
		t.Errorf("the author's comparison: %+v", b)
	}
	// A viewer's answer says neither whether it compared nor why not.
	if b := comparison(e.human("h-viewer")); b.Compared != nil || b.Reason != "" || len(b.Settings) != 0 {
		t.Errorf("the viewer's comparison: %+v", b)
	}

	// A newer version that waits to be attached leaves the stored list as it is.
	newer := e.sharedProfileRevision("web", web.newer)
	mustExec(t, e.db, `UPDATE profile SET head_revision_id = $2, head_revision = 2 WHERE name = $1 AND cluster IS NULL`, "web", newer)
	var webHead string
	for _, p := range all.Profiles {
		if p.Revision == webPrv {
			webHead = p.ID
		}
	}
	rec := e.do(e.api, call{method: "POST", path: prefix + "/clusters/" + e.cluster + "/changes", token: e.human("h-author"),
		key: "k-profiles-newer-version", body: attachesProfile("all", libItem{webHead, newer})})
	if rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	check("with a newer version that waits", e.profiles(e.at("controlplane").Profiles), lines(baseCP, rest, twin, webLine))
}

// TestConfigurationProfilesStatements: the list costs as many statements with twenty machines as with one,
// and is there, empty, where no machine of the place has a profile.
func TestConfigurationProfilesStatements(t *testing.T) {
	e := newPlaceEnv(t)
	if got := e.profiles(e.at("controlplane").Profiles); got != "" {
		t.Errorf("no machine at the place: %q", got)
	}
	ntp := e.text("ntp", "cluster", label("tier", "a"))
	e.ownProfile("base", ntp)
	statements := func(profiles int) int {
		t.Helper()
		var b configurationPlaceBody
		asked := statementsOf(t, e.buildEnv, func() { b = e.at("controlplane") })
		if len(b.Profiles) != profiles {
			t.Fatalf("%+v", b.Profiles)
		}
		// The control: the statements traced are those of the request, the list's own among them.
		if !slices.ContainsFunc(asked, func(s string) bool { return strings.Contains(s, "FROM profile_revision v") }) {
			t.Fatalf("the trace holds no read of the profiles: %d statements", len(asked))
		}
		return len(asked)
	}
	e.api = e.a // statementsOf traces this one's database handle
	e.joinsWith("cp0", "controlplane", true, []string{"base"})
	one := statements(1)
	// A profile of its own for each further machine: a statement for each profile would show too.
	for i := range 19 {
		name := fmt.Sprintf("p%d", i+1)
		e.ownProfile(name, ntp)
		e.joinsWith(fmt.Sprintf("cp%d", i+1), "controlplane", true, []string{name})
	}
	if twenty := statements(20); twenty != one {
		t.Errorf("statements: %d with one machine, %d with twenty", one, twenty)
	}
}

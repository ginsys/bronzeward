package clitest

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// grantID is a stored grant's ID in the CLI's output.
var grantID = regexp.MustCompile(`\bgrt_[a-z2-7]{26}\b`)

// grants is the number of grants recorded, and of their ends.
func (f *fixture) grants(t *testing.T) (written, ended int) {
	t.Helper()
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM role_grant), (SELECT count(*) FROM role_grant_end)`).Scan(&written, &ended); err != nil {
		t.Fatal(err)
	}
	return written, ended
}

// TestGrants runs grant create, list, show and revoke (ginsys/bronzeward#1346) through the CLI: the
// question before each write, what is printed as recorded, and a person with a role on one cluster
// refused on another (persistence-api.md §10.6). h-recovery is the admin, by the mapping; h-viewer,
// a viewer of the installation, is the person who is granted a role.
func TestGrants(t *testing.T) {
	f := start(t, "viewer")
	a, b := f.seed(), f.seedAs(secondCluster)
	in, ctl := humanContext(f)
	f.store(f.humanFile(), f.mint("h-recovery", ""), "")
	file := filepath.Join(f.home, "scoped.json")
	f.store(file, f.mint("h-viewer", ""), "")
	f.want(f.ctl(nil, "", "context", "add", "scoped", "--server", in.URL, "--certificate-authority", in.ca, "--issuer", f.iss.URL,
		"--client-id", "BWSYNTH-cli", "--audience", "bronzeward", "--oidc-token-file", file), 0)
	// draft is draft create on cluster, as the person the grants are for.
	draft := func(cluster string) result {
		return f.scan(f.exec(nil, "", "--context", "scoped", "draft", "create", "--cluster", cluster, "--title", "BWSYNTH scoped"), nil)
	}
	person := "h-viewer at " + f.iss.URL
	create := func(role string, more ...string) []string {
		return append([]string{"grant", "create", "--iss", f.iss.URL, "--sub", "h-viewer", "--role", role, "--reason", "BWSYNTH on call"}, more...)
	}

	t.Run("a command that is not complete sends nothing", func(t *testing.T) {
		in.set(nil, nil)
		for _, c := range []struct {
			args []string
			says string
		}{
			{create("author"), "give --installation or --cluster"},
			{create("author", "--installation", "--cluster", "lab-a"), "give --installation or --cluster"},
			{[]string{"grant", "create", "--sub", "h-viewer", "--role", "author", "--installation", "--reason", "BWSYNTH"}, "--iss, --sub and --role"},
			{[]string{"grant", "create", "--iss", f.iss.URL, "--sub", "h-viewer", "--role", "author", "--installation"}, "--reason"},
			{create("author", "--cluster", "lab-x"), "no cluster is named lab-x"},
			{[]string{"grant", "create", "--iss", f.iss.URL, "--sub", " h-viewer", "--role", "author", "--installation", "--reason", "BWSYNTH"}, "cannot be confirmed here"},
		} {
			f.want(ctl("y\n", c.args...), 2, c.says)
		}
		f.want(ctl("n\n", create("author", "--cluster", "lab-a")...), 2, "Grant it? [y/N]: ", "nothing was sent")
		// A long s folds to s, and is neither y nor yes.
		f.want(ctl("yeſ\n", create("author", "--cluster", "lab-a")...), 2, "nothing was sent")
		// A cluster given by identifier is named with it, so that two of one name are told apart.
		f.want(ctl("n\n", create("author", "--cluster", a.cluster)...), 2, "on cluster lab-a ("+a.cluster+").")
		f.want(ctl("y\n", create("author", "--cluster", "lab-a", "--no-input")...), 2, "--no-input forbids", "nothing was sent")
		if slices.Contains(in.requests(), "POST /api/v1/grants") {
			t.Errorf("sent: %v", in.requests())
		}
		if n, _ := f.grants(t); n != 0 {
			t.Errorf("%d grants", n)
		}
	})

	t.Run("the server's refusals are shown in words", func(t *testing.T) {
		in.set(nil, nil)
		f.want(ctl("y\n", create("admin", "--cluster", "lab-a")...), 1, "422", "admin takes installation only")
		f.want(f.scan(f.exec(nil, "y\n", append([]string{"--context", "scoped"}, create("author", "--installation")...)...), nil), 1,
			"403", "(forbidden)", "Needs one of the roles [admin]")
	})

	var grant string
	t.Run("a role on one cluster", func(t *testing.T) {
		in.set(nil, nil)
		f.want(draft(a.cluster), 1, "403", "(forbidden)", "Needs one of the roles [author")
		r := ctl("y\n", create("author", "--cluster", "lab-a")...)
		f.want(r, 0, "Grant author to the subject 'h-viewer' of the issuer '"+f.iss.URL+"' on cluster lab-a.", "Reason: BWSYNTH on call",
			"Granted: "+person+" holds author on cluster lab-a, by grant grt_", "recorded by ", "(admin), act act_")
		if grant = grantID.FindString(r.out); grant == "" || strings.Contains(r.out, "Grant it?") {
			t.Fatalf("standard output %q", r.out)
		}
		var clusters string
		if err := f.db.QueryRow(`SELECT array_to_string(clusters, ',') FROM role_grant WHERE id = $1`, grant).Scan(&clusters); err != nil || clusters != a.cluster {
			t.Errorf("clusters %q: %v", clusters, err)
		}
		f.want(draft(a.cluster), 0, "Draft drf_")
		f.want(draft(b.cluster), 1, "403", "(forbidden)", "Needs one of the roles [author")
	})
	if grant == "" {
		t.FailNow()
	}

	t.Run("list and show", func(t *testing.T) {
		in.set(nil, nil)
		f.wantMatch(ctl("", "grant", "list"), `STATE +ROLE +PERSON +SCOPE +REASON +GRANT\nActive +author +`+regexp.QuoteMeta(person)+` +cluster lab-a +BWSYNTH on call +`+grant)
		f.want(ctl("", "grant", "list", "--state", "revoked"), 0, "None found.")
		f.wantMatch(ctl("", "grant", "show", grant), `Grant `+grant+`\n +State +Active\n +Person +`+regexp.QuoteMeta(person)+
			`\n +Role +author\n +Scope +cluster lab-a\n +Reason +BWSYNTH on call\n +Granted by +.+\(admin\)\n(.+\n)+ +End +none\n`)
		f.want(ctl("", "grant", "show", grant), 0, "Identifiers", a.cluster, "idn_")
		var page struct{ Items []struct{ ID, State string } }
		r := ctl("", "grant", "list", "--all", "-o", "json")
		if f.want(r, 0); json.Unmarshal([]byte(r.out), &page) != nil || len(page.Items) != 1 || page.Items[0].ID != grant {
			t.Errorf("-o json: %q", r.out)
		}
		r = ctl("", "grant", "show", grant, "-o", "json")
		var got struct{ ID string }
		if f.want(r, 0); json.Unmarshal([]byte(r.out), &got) != nil || got.ID != grant {
			t.Errorf("-o json: %q", r.out)
		}
	})

	revoke := func(g string, more ...string) []string {
		return append([]string{"grant", "revoke", g, "--reason", "BWSYNTH off call"}, more...)
	}
	const rulesEnd = "also ends each standing approval rule this person wrote"

	t.Run("revoke asks, records and takes the role", func(t *testing.T) {
		in.set(nil, nil)
		f.want(ctl("n\n", revoke(grant)...), 2, "Scope", "Reason for the revocation: BWSYNTH off call",
			"This records the grant's end, by you.", "Revoke it? [y/N]: ", "nothing was sent")
		if _, ended := f.grants(t); ended != 0 {
			t.Fatalf("%d ends after n", ended)
		}
		r := ctl("y\n", revoke(grant)...)
		f.want(r, 0, "Revocation of grant "+grant+" recorded by ", "(admin), act act_")
		if !strings.Contains(r.out, "Reason: BWSYNTH off call") {
			t.Errorf("standard output %q", r.out)
		}
		if strings.Contains(r.err, rulesEnd) {
			t.Errorf("an author grant ends no rule:\n%s", r.err)
		}
		f.want(draft(a.cluster), 1, "403", "(forbidden)")
		f.wantMatch(ctl("", "grant", "show", grant), `State +Revoked\n(.+\n)+ +End +by .+\(admin\), .+: BWSYNTH off call`)
		f.want(ctl("", "grant", "list", "--state", "revoked"), 0, "Revoked", grant)
		// An ended grant: nothing is asked and nothing is sent.
		in.set(nil, nil)
		f.want(ctl("y\n", revoke(grant)...), 1, "This grant reads revoked: there is nothing to revoke. Nothing was sent.")
		if slices.Contains(in.requests(), "POST /api/v1/grants/"+grant+"/revocations") {
			t.Errorf("sent: %v", in.requests())
		}
		f.want(ctl("y\n", revoke("grt_nothing")...), 1, "404")
	})

	// A warden grant ends the subject's rules where it covered; the question says which (§10.6 "A revoked
	// grant ends the subject's rules"), and an unknown outcome is repeated although the grant then reads revoked.
	t.Run("a warden grant, and a repeat", func(t *testing.T) {
		in.set(nil, nil)
		r := ctl("y\n", create("warden", "--cluster", "lab-b", "--cluster", "lab-a")...)
		f.want(r, 0, "holds warden on clusters lab-b, lab-a, by grant grt_")
		warden := grantID.FindString(r.out)
		f.want(ctl("n\n", revoke(warden)...), 2, "Revoking this warden grant "+rulesEnd+
			", of the current epoch, unexpired and not yet ended, on clusters lab-b, lab-a, even where a group mapping or another grant still gives the role.")
		var s sent
		in.set(s.posting(func(_ int, w http.ResponseWriter, r *http.Request) { in.commit(w, r) }), nil)
		r = ctl("y\n", revoke(warden)...)
		f.want(r, 3, "outcome unknown", "shows state revoked", "grant show ")
		flags := repeatFlags(t, r.err)
		in.set(nil, nil)
		f.want(ctl("y\n", revoke(warden, flags...)...), 0, "Revocation of grant "+warden+" recorded by ")
		if _, ended := f.grants(t); ended != 2 {
			t.Errorf("%d ends", ended)
		}
		r = ctl("y\n", create("admin", "--installation")...)
		f.want(r, 0, "holds admin on the whole installation, by grant grt_")
		f.want(ctl("n\n", revoke(grantID.FindString(r.out))...), 2, "Revoking this admin grant "+rulesEnd+
			", of the current epoch, unexpired and not yet ended, on every cluster, even where a group mapping or another grant still gives the role.")
	})

	// A name can stand for another cluster than the first send took, so a repeat gives identifiers, as
	// the outcome-unknown block prints them (client-contracts.md §8.4 item 4).
	t.Run("a create with an unknown outcome is repeated by identifier", func(t *testing.T) {
		before, _ := f.grants(t)
		var s sent
		in.set(s.posting(func(_ int, w http.ResponseWriter, r *http.Request) { in.commit(w, r) }), nil)
		r := ctl("y\n", create("viewer", "--cluster", "lab-b", "--cluster", "lab-a")...)
		f.want(r, 3, "outcome unknown", "--cluster '"+b.cluster+"' --cluster '"+a.cluster+"'", "grant list --all")
		flags := repeatFlags(t, r.err)
		in.set(nil, nil)
		f.want(ctl("y\n", create("viewer", append([]string{"--cluster", "lab-b", "--cluster", "lab-a"}, flags...)...)...), 2,
			"gives each cluster by identifier")
		f.want(ctl("y\n", create("viewer", append([]string{"--cluster", b.cluster, "--cluster", a.cluster}, flags...)...)...), 0,
			"holds viewer on clusters lab-b, lab-a, by grant grt_")
		if n, _ := f.grants(t); n != before+1 {
			t.Errorf("%d grants, want %d", n, before+1)
		}
	})

	t.Run("a cluster whose name begins with cl_ is given by name", func(t *testing.T) {
		in.set(nil, nil)
		f.want(ctl("", clusterAdd("cl_edge", "--endpoint", "https://edge.example.test:6443")[2:]...), 0)
		f.want(ctl("y\n", create("viewer", "--cluster", "cl_edge")...), 0, "holds viewer on cluster cl_edge, by grant grt_")
	})

	// Last, since it moves the installation to a new epoch.
	t.Run("an epoch change between cluster reads sends nothing", func(t *testing.T) {
		before, _ := f.grants(t)
		var reads atomic.Int32
		in.set(func(_ http.ResponseWriter, r *http.Request) bool {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/clusters" && reads.Add(1) == 2 {
				f.newEpoch()
			}
			return false
		}, nil)
		f.want(ctl("y\n", create("author", "--cluster", "lab-a", "--cluster", "lab-b")...), 2,
			"the epoch changed while the clusters were read")
		if n, _ := f.grants(t); n != before || slices.Contains(in.requests(), "POST /api/v1/grants") {
			t.Errorf("%d grants, want %d; %v", n, before, in.requests())
		}
	})
}

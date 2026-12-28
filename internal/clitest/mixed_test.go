package clitest

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// twoReleases are the binaries of two releases and the versions they were built with
// (scripts/ci/previous-release.sh).
type twoReleases struct {
	previous, next struct{ name, bin, version string }
}

// releasesUnderTest reads BW_PREVIOUS_BIN_DIR, BW_NEXT_BIN_DIR, BW_EXPECT_PREVIOUS_VERSION and
// BW_EXPECT_NEXT_VERSION. Without all four the test skips, or fails when BW_REQUIRE_MIXED is set.
func releasesUnderTest(t *testing.T) (r twoReleases) {
	t.Helper()
	r.previous.name, r.previous.bin, r.previous.version = "previous", os.Getenv("BW_PREVIOUS_BIN_DIR"), os.Getenv("BW_EXPECT_PREVIOUS_VERSION")
	r.next.name, r.next.bin, r.next.version = "next", os.Getenv("BW_NEXT_BIN_DIR"), os.Getenv("BW_EXPECT_NEXT_VERSION")
	if r.previous.bin == "" || r.previous.version == "" || r.next.bin == "" || r.next.version == "" {
		if os.Getenv("BW_REQUIRE_MIXED") != "" {
			t.Fatal("BW_PREVIOUS_BIN_DIR, BW_NEXT_BIN_DIR, BW_EXPECT_PREVIOUS_VERSION and BW_EXPECT_NEXT_VERSION must name two releases")
		}
		t.Skip("BW_PREVIOUS_BIN_DIR and BW_NEXT_BIN_DIR are not set: no two releases to run")
	}
	return r
}

// wantVersions fails unless the context name answers with these client and server versions.
func (f *fixture) wantVersions(name, client, server string) {
	f.t.Helper()
	r := f.ctl(nil, "", "--context", name, "version")
	f.want(r, 0)
	f.wantMatch(r, `(?m)^Client\s+bronzewardctl `+regexp.QuoteMeta(client)+`, needs API revision \d+ or later$`)
	f.wantMatch(r, `(?m)^Server\s+`+regexp.QuoteMeta(server)+`, API revision \d+, start mode normal\b`)
}

// TestBuiltVersions says which builds a run of two releases tests: BW_EXPECT_CLI_VERSION is the
// client's, BW_EXPECT_SERVER_VERSION the version both server builds answer, the one BW_BIN_DIR holds
// and the interrupt build the fault cases start. Without either it skips; one alone fails.
func TestBuiltVersions(t *testing.T) {
	client, server := os.Getenv("BW_EXPECT_CLI_VERSION"), os.Getenv("BW_EXPECT_SERVER_VERSION")
	if client == "" && server == "" {
		t.Skip("BW_EXPECT_CLI_VERSION and BW_EXPECT_SERVER_VERSION are not set")
	}
	if client == "" || server == "" {
		t.Fatal("set both BW_EXPECT_CLI_VERSION and BW_EXPECT_SERVER_VERSION")
	}
	f := start(t, "viewer")
	f.want(f.ctl(nil, "", "context", "add", "lab", "--server", f.base, "--automation-token-file", f.tokenFile), 0, "added")
	f.wantVersions("lab", client, server)
	f.interrupt("")
	f.wantVersions("lab", client, server)
}

// TestTwoReleases is evidence 2 of persistence-api.md §11 for the command line: one server of each
// release on one database that the next release migrated, and the CLI of each against each.
func TestTwoReleases(t *testing.T) {
	r := releasesUnderTest(t)
	t.Setenv("BW_BIN_DIR", r.next.bin)
	// The next release's migrate and server, with a provider, which the write of a change needs.
	f, _ := startProvider(t, "viewer")

	// The previous release's migrate, as its server's start runs it, changes nothing (§11 rule 7).
	applied := func() (n int) {
		if err := f.db.QueryRow("SELECT count(*) FROM schema_migrations").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := applied()
	if out, err := exec.Command(filepath.Join(r.previous.bin, "bronzeward"), "migrate", "-config", f.srv.cfg).CombinedOutput(); err != nil {
		t.Fatalf("the previous release's migrate: %v\n%s", err, out)
	}
	if after := applied(); after != before {
		t.Fatalf("the previous release's migrate took the schema from %d migrations to %d", before, after)
	}

	// A second server, of the previous release, on the same configuration and a port of its own.
	cfg, err := os.ReadFile(f.srv.cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(cfg), "\n")
	if !ok || !strings.HasPrefix(string(cfg), "listen: ") {
		t.Fatalf("the configuration does not start with its listen line:\n%s", cfg)
	}
	second := filepath.Join(t.TempDir(), "bronzeward.yaml")
	if err := os.WriteFile(second, []byte("listen: 127.0.0.1:0\n"+rest), 0o600); err != nil {
		t.Fatal(err)
	}
	old := &served{cfg: second}
	t.Cleanup(func() {
		old.stop()
		if t.Failed() {
			t.Logf("previous release's serve log:\n%s", old.log.String())
		}
	})
	if err := old.start(r.previous.bin); err != nil {
		t.Fatal(err)
	}
	addr, err := old.reported()
	if err == nil {
		err = awaitLive("http://"+addr, old.done)
	}
	if err != nil {
		old.stop()
		t.Fatalf("%v\n%s", err, old.log.String())
	}

	releases := []struct{ name, bin, version string }{r.previous, r.next}
	bases := map[string]string{"previous": "http://" + addr, "next": f.base}

	// Each release's CLI, with its own configuration directory and a person's sign-in, gets one
	// context per server, named for the server's release.
	clis := map[string]*fixture{}
	for _, cli := range releases {
		g := *f
		g.bin, g.home = cli.bin, t.TempDir()
		g.store(g.humanFile(), g.mint("h-all", ""), "")
		for _, server := range releases {
			in := newInjector(t, bases[server.name])
			in.writing = true // the writes below
			g.want(g.ctl(nil, "", "context", "add", server.name, "--server", in.URL, "--certificate-authority", in.ca,
				"--issuer", f.iss.URL, "--client-id", "BWSYNTH-cli", "--audience", "bronzeward", "--oidc-token-file", g.humanFile()), 0, "credential oidc")
			g.wantVersions(server.name, cli.version, server.version)
		}
		clis[cli.name] = &g
	}

	// Each CLI writes through the other release's server, so that a write by each release's server
	// and by each release's CLI is read by the other.
	var written []string
	for _, w := range [][2]string{{"previous", "next"}, {"next", "previous"}} {
		cli, server := w[0], w[1]
		g := clis[cli]
		name := cli + "-cli-on-" + server
		add := clusterAdd(name)
		add[1] = server // the context
		made := g.signedIn(add...)
		g.want(made, 0, "Cluster cl_")
		cluster := regexp.MustCompile(`cl_[a-z2-7]{26}`).FindString(made.out)
		draft := g.signedIn("--context", server, "draft", "create", "--cluster", cluster, "--title", name+" draft")
		g.want(draft, 0, "drf_")
		written = append(written, cluster, regexp.MustCompile(`drf_[a-z2-7]{26}`).FindString(draft.out))
	}
	if slices.Contains(written, "") {
		t.Fatalf("the writes named %q, want two clusters and two drafts", written)
	}
	for _, cli := range releases {
		g := clis[cli.name]
		for _, server := range releases {
			clusters := g.signedIn("--context", server.name, "cluster", "list")
			g.want(clusters, 0, written[0], written[2])
			drafts := g.signedIn("--context", server.name, "draft", "list")
			g.want(drafts, 0, written[1], written[3])
		}
	}

	// A change that waits (§3.7), which the next release's server writes: the previous release's server lists its
	// act, and deletes its cluster, the change with it.
	var epoch string
	if err := f.db.QueryRow("SELECT epoch FROM installation_state").Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	q, _ := http.NewRequest(http.MethodPost, f.base+"/api/v1/clusters/"+written[0]+"/changes",
		strings.NewReader(`{"act":"set","place":"all","document":"","pointer":"/machine/env/BW_X","value":"a"}`))
	for name, value := range map[string]string{"Authorization": "Bearer " + f.mint("h-all", ""), "Content-Type": "application/json",
		"Idempotency-Key": "k-mixed-waiting-change", "Bronzeward-Expected-Epoch": epoch} {
		q.Header.Set(name, value)
	}
	f.do(q, http.StatusCreated)
	waiting := func() (n int) {
		if err := f.db.QueryRow("SELECT count(*) FROM waiting_change WHERE cluster = $1", written[0]).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := waiting(); n != 1 {
		t.Fatalf("%d waiting changes before the deletion", n)
	}
	g := clis[r.previous.name]
	g.want(g.signedIn("--context", r.previous.name, "act", "list"), 0, "change.set")
	g.store(g.humanFile(), g.mint("h-recovery", ""), "") // the admin by the mapping
	g.want(g.ctl(nil, "y\n", "--context", r.previous.name, "cluster", "delete", "previous-cli-on-next"), 0, "deleted")
	if n := waiting(); n != 0 {
		t.Fatalf("%d waiting changes after the deletion", n)
	}
}

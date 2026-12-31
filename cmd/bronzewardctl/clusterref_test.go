package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A cluster given by name (ginsys/bronzeward#1665): every command that takes a cluster takes its name or its
// identifier. clusterA holds the name alpha, clusterB and clusterC both hold twin, and each of alpha and twin's
// first has a machine named web-1, so that --cluster is what tells them apart.
const (
	clusterA = "cl_aaaaaaaaaaaaaaaaaaaaaaaaaa"
	clusterB = "cl_bbbbbbbbbbbbbbbbbbbbbbbbba"
	clusterC = "cl_ccccccccccccccccccccccccca"
)

func clusterAnswers() map[string]string {
	cluster := func(id, name string) string {
		return `{"id":"` + id + `","name":"` + name + `","endpoint":"https://10.0.0.1:6443","contract":"v1.14","talosClusterId":"t"}`
	}
	draft := func(id, c string) string {
		return `{"id":"` + id + `","cluster":"` + c + `","state":"open","revision":1,"entries":[],"title":"t"}`
	}
	release := func(id, c string) string {
		return `{"id":"` + id + `","cluster":"` + c + `","draft":"drf_a","draftRevision":1,"publishedAt":"2026-11-01T00:00:00Z","publishedBy":{"principal":"p","role":"publisher"},"machines":[]}`
	}
	return map[string]string{
		"GET /api/v1/clusters":             `{"items":[` + cluster(clusterA, "alpha") + "," + cluster(clusterB, "twin") + "," + cluster(clusterC, "twin") + "," + cluster(clusterB, "cl_lab") + `]}`,
		"GET /api/v1/clusters/" + clusterA: cluster(clusterA, "alpha"),
		"GET /api/v1/machines": `{"items":[` + refMachine("mch_a", "web-1", clusterA) + "," +
			refMachine("mch_c", "web-1", clusterB) + `]}`,
		"GET /api/v1/machines/mch_a": refMachine("mch_a", "web-1", clusterA),
		"GET /api/v1/drafts":         `{"items":[` + draft("drf_a", clusterA) + "," + draft("drf_b", clusterB) + `]}`,
		"GET /api/v1/releases":       `{"items":[` + release("rel_a", clusterA) + "," + release("rel_b", clusterB) + `]}`,
	}
}

// clusterLeaf is one command that takes a cluster. args holds {c} where the cluster goes and {f} for a file the
// command reads or writes. sends is what its requests hold once the cluster is resolved, {a} standing for
// clusterA; where the command sends no cluster at all, says is what its output holds instead, and not is what the
// filter has to leave out of it.
type clusterLeaf struct{ args, sends, says, not string }

// clusterLeaves is every command whose synopsis holds a cluster argument. A --cluster beside a machine narrows
// a machine's name, so what those send is the machine of that cluster.
var clusterLeaves = map[string]clusterLeaf{
	"cluster show":        {args: "cluster show {c}", sends: "GET /api/v1/clusters/{a}"},
	"cluster first-key":   {args: "cluster first-key --cluster {c} --kind machine-config --file {f} --endpoint 10.0.0.1", sends: "/api/v1/clusters/{a}/first-keys"},
	"cluster talosconfig": {args: "cluster talosconfig {c} --out {f}.out", sends: "/api/v1/clusters/{a}/talosconfigs"},
	"cluster kubeconfig":  {args: "cluster kubeconfig {c} --out {f}.out", sends: "/api/v1/clusters/{a}/kubeconfigs"},
	"cluster delete":      {args: "cluster delete {c}", sends: "/api/v1/clusters/{a}/deletion"},
	"machine list":        {args: "machine list --cluster {c}", sends: "/api/v1/machines?cluster={a}"},
	"machine add":         {args: "machine add --cluster {c} --talos-node-id n --platform metal --talos-endpoint 10.0.0.2", sends: `"cluster":"{a}"`},
	// The fake server serves an older API revision, which the command refuses first; TestConfigShow has the request.
	"config show": {args: "config show {c}", says: "needs revision 56 or later"},
	// TestChanges has the requests of these five.
	"config set":       {args: "config set {c} /a 1 --place all", says: "needs revision 55"},
	"config unset":     {args: "config unset {c} /a --place all", says: "needs revision 58"},
	"config leave-out": {args: "config leave-out {c} /a --place all", says: "needs revision 58"},
	// TestConfigAttachDetach has the requests of these two.
	"config attach": {args: "config attach {c} base --place all", says: "needs revision 65"},
	"config detach": {args: "config detach {c} base --place all", says: "needs revision 65"},
	// TestConfigCards and TestConfigCardWrites have the requests of these two.
	"config cards": {args: "config cards {c} --machine mch_w", says: "needs revision 67"},
	"config card":  {args: "config card {c} eth0 --machine mch_w --no-address --dhcp on", says: "needs revision 67"},
	"changes show": {args: "changes show {c}", says: "needs revision 55"},
	"changes undo": {args: "changes undo {c} chg_a --base 1", says: "needs revision 55"},
	"draft list":   {args: "draft list --cluster {c}", says: "drf_a", not: "drf_b"},
	"draft create": {args: "draft create --cluster {c} --title t", sends: `"cluster":"{a}"`},
	"release list": {args: "release list --cluster {c}", says: "rel_a", not: "rel_b"},
	// The fake server serves an older API revision, which the command refuses first; TestVersionList has the request.
	"version list":  {args: "version list --cluster {c}", says: "needs revision 70 or later"},
	"version show":  {args: "version show 1 --cluster {c}", says: "needs revision 72 or later"},
	"proposal list": {args: "proposal list --cluster {c}", sends: "/api/v1/clusters/{a}/proposals"},
	// proposal show and accept refuse here without a terminal, before any lookup: what they send is asserted by
	// TestProposalClusterByNameAndIdentifier on a terminal.
	"proposal show":   {args: "proposal show p --cluster {c}", says: "are a terminal"},
	"proposal accept": {args: "proposal accept p --cluster {c}", says: "are a terminal"},
	"rule list":       {args: "rule list --cluster {c}", sends: "cluster={a}"},
	"rule create":     {args: "rule create --cluster {c} --operation adopt --all-workers --fragment frv_a --reason r", sends: `"cluster":"{a}"`},
	"grant create":    {args: "grant create --iss https://i --sub s --role warden --cluster {c} --reason r", sends: `"clusters":["{a}"]`},
	// The fake identity holds no role: approve's own lookup found the cluster when it asks for warden on it.
	"approve": {args: "approve --cluster {c}", says: "you do not hold warden on it"},

	"machine show":         {args: "machine show web-1 --cluster {c}", sends: "/api/v1/machines/mch_a"},
	"machine timeline":     {args: "machine timeline web-1 --cluster {c}", sends: "/api/v1/machines/mch_a"},
	"machine observations": {args: "machine observations web-1 --cluster {c}", sends: "/api/v1/machines/mch_a/observations"},
	"machine set-endpoint": {args: "machine set-endpoint web-1 --talos-endpoint 10.0.0.9 --cluster {c}", sends: "/api/v1/machines/mch_a/"},
	"machine rename":       {args: "machine rename web-1 --name n --cluster {c}", sends: "/api/v1/machines/mch_a/"},
	"machine freeze":       {args: "machine freeze web-1 --reason r --cluster {c}", sends: "/api/v1/machines/mch_a/freezes"},
	"machine unfreeze":     {args: "machine unfreeze web-1 --reason r --cluster {c}", sends: "/api/v1/machines/mch_a/unfreezes"},
	"drift show":           {args: "drift show web-1 --cluster {c}", sends: "/api/v1/machines/mch_a"},
	"drift adopt":          {args: "drift adopt web-1 --draft drf_a --cluster {c}", says: "mch_a"},
	"drift revert":         {args: "drift revert web-1 --cluster {c}", sends: "/api/v1/machines/mch_a"},
	"assignment set":       {args: `assignment set web-1 --draft drf_a --none --if-match "e" --cluster {c}`, sends: "mch_a"},
	"assignment rm":        {args: `assignment rm web-1 --draft drf_a --if-match "e" --cluster {c}`, sends: "mch_a"},
	"import start":         {args: `import start --machine web-1 --draft drf_a --if-match "e" --cluster {c}`, sends: "mch_a"},
	"import status":        {args: "import status --machine web-1 --cluster {c}", sends: "machine=mch_a"},
	"import-base thin":     {args: `import-base thin web-1 --draft drf_a --remove doc[1] --if-match "e" --cluster {c}`, sends: "mch_a"},
	"release review":       {args: "release review rel_a web-1 --cluster {c}", sends: "mch_a"},
	"release compare":      {args: "release compare rel_a web-1 --cluster {c}", sends: "mch_a"},
	"release provenance":   {args: "release provenance rel_a web-1 --cluster {c}", sends: "mch_a"},
	"plan list":            {args: "plan list --machine web-1 --cluster {c}", sends: "machine=mch_a"},
	"plan create":          {args: "plan create --release rel_a --machine web-1 --operation apply-config --cluster {c}", sends: `"machine":"mch_a"`},
	"operation list":       {args: "operation list --machine web-1 --cluster {c}", sends: "machine=mch_a"},
	// It reads the recovery state next, which the fake server has not: the machine is resolved by then.
	"recovery scope-account": {args: "recovery scope-account web-1 --start obs_a --end obs_b --cluster {c}", says: "/api/v1/recovery"},
	"recovery mark":          {args: "recovery mark web-1 --cluster {c}", sends: "mch_a"},
	"recovery release":       {args: "recovery release web-1 --cluster {c}", sends: "mch_a"},
}

var clusterArgument = regexp.MustCompile(`<cluster>|--cluster <a,b>`)

// runCluster runs args against the fake server and returns what it sent (each request's method, path and
// query, then each posted body), and the run's outcome. A question is answered y.
func runCluster(t *testing.T, args []string) (sent, seen []string, code int, out, errOut string) {
	t.Helper()
	resetPosted()
	requests := recoveryServer(t, clusterAnswers(), "{}")
	withStdin(t, "y\n", func() { code, out, errOut = runDrift(t, args...) })
	return append(uris(), posted()...), requests(), code, out, errOut
}

func clusterArgs(t *testing.T, line, cluster string) []string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "doc")
	if err := os.WriteFile(file, []byte("machine: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return strings.Fields(strings.NewReplacer("{c}", cluster, "{f}", file).Replace(line))
}

// TestClusterArgumentTakesANameAndAnIdentifier reads the command table: a command with a cluster argument fails
// here until it has a row, and its row fails until the command takes a name.
func TestClusterArgumentTakesANameAndAnIdentifier(t *testing.T) {
	have := map[string]bool{}
	for _, x := range tableLeaves() {
		if !clusterArgument.MatchString(x.synopsis) {
			continue
		}
		have[x.path] = true
		row, ok := clusterLeaves[x.path]
		if !ok {
			t.Errorf("%s takes a cluster and has no row in clusterLeaves", x.path)
			continue
		}
		for _, given := range []string{"alpha", clusterA} {
			t.Run(x.path+" "+given[:2], func(t *testing.T) {
				sent, _, code, out, errOut := runCluster(t, clusterArgs(t, row.args, given))
				all := strings.Join(sent, "\n")
				if want := strings.ReplaceAll(row.sends, "{a}", clusterA); want != "" && !strings.Contains(all, want) {
					t.Errorf("%s: sent %q; want %q (exit %d, stderr %q)", given, sent, want, code, errOut)
				}
				if want := strings.ReplaceAll(row.says, "{a}", clusterA); want != "" && !strings.Contains(out+errOut, want) {
					t.Errorf("%s: stdout %q, stderr %q; want %q (exit %d)", given, out, errOut, want, code)
				}
				if row.not != "" && strings.Contains(out, row.not) {
					t.Errorf("%s: stdout %q holds %q, of another cluster", given, out, row.not)
				}
				if strings.Contains(all, "alpha") {
					t.Errorf("%s: a request holds the name: %q", given, sent)
				}
			})
		}
	}
	for path := range clusterLeaves {
		if !have[path] {
			t.Errorf("clusterLeaves has %q, which takes no cluster", path)
		}
	}
}

// newClusterLeaves are the commands that took an identifier only before.
var newClusterLeaves = []string{"cluster show", "cluster first-key", "machine list", "machine add", "draft list", "draft create", "release list"}

func TestClusterByName(t *testing.T) {
	t.Run("a name no cluster holds, and a name two hold, are refused before a write", func(t *testing.T) {
		for _, path := range newClusterLeaves {
			for name, want := range map[string]string{"gamma": "no cluster is named gamma", "twin": "twin names 2 clusters"} {
				_, seen, code, out, errOut := runCluster(t, clusterArgs(t, clusterLeaves[path].args, name))
				if code != 2 || out != "" || !strings.Contains(errOut, want) || len(posted()) != 0 {
					t.Errorf("%s %s: exit %d, stdout %q, stderr %q, sent %v; want %q", path, name, code, out, errOut, seen, want)
				}
			}
		}
	})
	// A name is never put into the path of one cluster: a person with a grant on a cluster alone is refused there
	// for what is no identifier, while the list holds their cluster.
	t.Run("a name that begins with cl_ resolves from the list", func(t *testing.T) {
		answers := clusterAnswers()
		answers["GET /api/v1/clusters/cl_lab"] = "403 " + problemHead + `forbidden","title":"Forbidden","status":403` + problemTail
		requests := recoveryServer(t, answers, `{}`)
		resetPosted()
		_, _, errOut := runDrift(t, "draft", "create", "--cluster", "cl_lab", "--title", "t")
		sent, seen := posted(), requests()
		if !strings.Contains(strings.Join(sent, "\n"), `"cluster":"`+clusterB+`"`) || sentCount(seen, "GET /api/v1/clusters/cl_lab") != 0 {
			t.Errorf("draft create --cluster cl_lab: sent %v and posted %q, stderr %q; want %s from the list alone", seen, sent, errOut, clusterB)
		}
	})
	// The lookup's list answers in another epoch and the refresh of GET /server that follows answers the first one
	// again, so that only the count of moves tells: what was looked up in between is written nowhere.
	t.Run("a write is refused where the epoch moved after the name was looked up", func(t *testing.T) {
		answers := clusterAnswers()
		answers["GET /api/v1/clusters/"+clusterA+"/deletion"] = deleteAnswers()["GET /api/v1/clusters/"+deleteCluster+"/deletion"]
		posts := func(seen []string) (n int) {
			for _, r := range seen {
				if strings.HasPrefix(r, "POST ") {
					n++
				}
			}
			return n
		}
		// An identifier is looked up too where the command shows or judges the cluster.
		for given, read := range map[string]string{"alpha": "/api/v1/clusters", clusterA: "/api/v1/clusters/" + clusterA} {
			paths := []string{"cluster talosconfig", "cluster kubeconfig", "cluster delete"}
			if given == "alpha" {
				paths = append(paths, "draft create", "machine add", "cluster first-key")
			}
			for _, path := range paths {
				for _, moved := range []bool{false, true} {
					epochs := map[string]string{}
					if moved {
						epochs = map[string]string{read: "ep_BWSYNTH-2"}
					}
					setServerFacts(t, 44, epochs)
					if moved {
						recoveryRefreshEpoch = "ep_BWSYNTH-1"
					}
					requests := recoveryServer(t, answers, "{}")
					args := clusterArgs(t, clusterLeaves[path].args, given)
					var code int
					var errOut string
					withStdin(t, "y\n", func() { code, _, errOut = runDrift(t, args...) })
					// The control: the same command sends its write where the epoch holds.
					if n := posts(requests()); moved && (code == 0 || n != 0) || !moved && n != 1 {
						t.Errorf("%s %s, epoch moved %v: exit %d, %d writes, stderr %q", path, given[:2], moved, code, n, errOut)
					}
				}
			}
		}
	})
	t.Run("an identifier reads no cluster before the command's own request", func(t *testing.T) {
		for _, path := range newClusterLeaves {
			_, seen, _, _, _ := runCluster(t, clusterArgs(t, clusterLeaves[path].args, clusterA))
			if n := sentCount(seen, "GET /api/v1/clusters"); n != 0 {
				t.Errorf("%s by identifier: sent %v; want no read of the cluster list", path, seen)
			}
			read := sentCount(seen, "GET /api/v1/clusters/"+clusterA)
			// cluster show reads the cluster it shows, and machine add names the cluster after its write.
			if path != "cluster show" && path != "machine add" && read != 0 {
				t.Errorf("%s by identifier: sent %v; want no read of the cluster", path, seen)
			}
		}
	})
	t.Run("a write by name is bound to the epoch of the lookup", func(t *testing.T) {
		for _, path := range []string{"draft create", "machine add", "cluster first-key"} {
			setServerFacts(t, 44, map[string]string{"/api/v1/identity": "ep_moved"})
			_, seen, code, _, errOut := runCluster(t, clusterArgs(t, clusterLeaves[path].args, "alpha"))
			if code == 0 || len(posted()) != 0 {
				t.Errorf("%s: exit %d, stderr %q, sent %v; want nothing posted after the epoch moved", path, code, errOut, seen)
			}
		}
	})
	t.Run("the repeat line of an unknown outcome holds the identifier", func(t *testing.T) {
		for _, path := range []string{"draft create", "machine add", "cluster first-key"} {
			answers := clusterAnswers()
			for _, route := range []string{"POST /api/v1/drafts", "POST /api/v1/machines", "POST /api/v1/clusters/" + clusterA + "/first-keys"} {
				answers[route] = `500 {"code":"internal","status":500}`
			}
			recoveryServer(t, answers, "{}")
			code, _, errOut := runDrift(t, clusterArgs(t, clusterLeaves[path].args, "alpha")...)
			line := errOut[strings.LastIndex(strings.TrimSpace(errOut), "\n")+1:]
			if code != 3 || !strings.Contains(line, clusterA) || strings.Contains(line, "alpha") {
				t.Errorf("%s: exit %d, repeat line %q; want the identifier and not the name", path, code, line)
			}
		}
	})
	t.Run("a repeat that gives a name is refused with nothing sent", func(t *testing.T) {
		repeat := []string{"--idempotency-key", "BWSYNTH-aaaaaaaaaaaaaaa", "--expect-epoch", "ep_a", "--expect-principal", "svc_BWSYNTH"}
		const byID = "a repeat takes the cluster's ID, not the name"
		for path, says := range map[string]string{
			"draft create": byID, "machine add": byID, "cluster first-key": byID, "cluster delete": byID,
			"cluster talosconfig": byID, "cluster kubeconfig": byID,
			"rule create":     "a repeat of rule create gives the cluster, the machines and the content by identifier",
			"grant create":    "a repeat of grant create gives each cluster by identifier",
			"proposal accept": "a repeat of proposal accept gives the cluster by its ID",
		} {
			// The control is the identifier: it is not refused so, and the refusal is therefore the name's.
			for _, name := range []string{"alpha", "cl_lab", clusterA} {
				args := clusterArgs(t, clusterLeaves[path].args, name)
				switch path {
				case "rule create":
					args = []string{"rule", "create", "--cluster", name, "--operation", "adopt", "--all-workers", "--fragment", "frv_a", "--expires-in", "1h", "--reason", "r"}
				case "proposal accept":
					args = []string{"proposal", "accept", "p@mch_a,mch_c", "--cluster", name, "--draft", "drf_a", "--fingerprint", "f", "--if-match", `"e"`}
				}
				_, seen, code, _, errOut := runCluster(t, append(args, repeat...))
				switch {
				case name == clusterA:
					if strings.Contains(errOut, says) {
						t.Errorf("repeat of %s by identifier is refused: %q", path, errOut)
					}
				case code != 2 || len(seen) != 0 || !strings.Contains(errOut, says):
					t.Errorf("repeat of %s --cluster %s: exit %d, stderr %q, sent %v", path, name, code, errOut, seen)
				}
			}
		}
	})
	t.Run("draft create and machine add need --cluster", func(t *testing.T) {
		for _, args := range [][]string{
			{"draft", "create", "--title", "t"},
			{"machine", "add", "--talos-node-id", "n", "--platform", "metal", "--talos-endpoint", "10.0.0.2"},
		} {
			_, seen, code, _, errOut := runCluster(t, args)
			if code != 2 || len(seen) != 0 || !strings.Contains(errOut, "needs --cluster") {
				t.Errorf("%v: exit %d, stderr %q, sent %v", args, code, errOut, seen)
			}
		}
	})
}

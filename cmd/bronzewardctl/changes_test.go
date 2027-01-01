package main

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The changes that wait (ginsys/bronzeward#1731) against a server that answers as given; internal/clitest has the
// same commands against the real one.

const (
	changesPath = "/api/v1/clusters/" + clusterA + "/changes"
	comparePath = changesPath + "/comparison"
)

func waitingRow(id, place, machine, act, pointer, value string, revision string) string {
	row := `{"id":"` + id + `","place":"` + place + `","act":"` + act + `","document":"","pointer":"` + pointer +
		`","author":"svc_BWSYNTH","at":"2026-12-30T05:00:00Z","revision":` + revision
	if machine != "" {
		row += `,"machine":"` + machine + `"`
	}
	if value != "" {
		row += `,"value":` + value
	}
	return row + "}"
}

func listOf(items ...string) string { return `{"items":[` + strings.Join(items, ",") + `]}` }

func changesAnswers(rows ...string) map[string]string {
	machine := func(id, name, role string) string {
		return `{"id":"` + id + `","cluster":"` + clusterA + `","name":"` + name + `","platform":"metal","talosEndpoint":"10.0.0.2","role":` + role + `}`
	}
	a := clusterAnswers()
	a["GET "+changesPath] = listOf(rows...)
	a["GET /api/v1/machines"] = listOf(machine("mch_w", "w-1", `"worker"`), machine("mch_c", "cp-1", `"controlplane"`), machine("mch_n", "new-1", "null"))
	return a
}

// answered is one machine's comparison. changes are "id:revision:reaches"; rest is further members.
func answered(machine, role, rest string, changes ...string) string {
	var cs []string
	for _, c := range changes {
		p := strings.Split(c, ":")
		cs = append(cs, `{"id":"`+p[0]+`","revision":`+p[1]+`,"reaches":`+p[2]+`}`)
	}
	return `{"machine":{"id":"` + machine + `","name":null,"role":` + role + `},"release":null,"changes":[` + strings.Join(cs, ",") + `],` + rest + `}`
}

func changeRefusal(status, code, members string) string {
	return status + " " + problemHead + code + `","title":"Refused","status":` + status + "," + members + `"detail":"d"` + problemTail
}

func changesServer(t *testing.T, revision int, answers map[string]string, post string) func() []string {
	setServerFacts(t, revision, nil)
	resetPosted()
	return recoveryServer(t, answers, post)
}

var setRow = waitingRow("chg_a", "worker", "", "set", "/machine/kubelet/maxPods", `"120"`, "7")

func TestConfigWrite(t *testing.T) {
	file := filepath.Join(t.TempDir(), "v")
	if err := os.WriteFile(file, []byte("- a\n- b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		name  string
		args  []string
		stdin string
		row   string
		body  string
		want  []string
	}{
		{"set at a role", []string{"config", "set", "alpha", "/machine/kubelet/maxPods", "120", "--place", "worker"}, "", setRow,
			`{"act":"set","place":"worker","pointer":"/machine/kubelet/maxPods","value":"120"}`,
			[]string{"Waits at the workers: v1alpha1 /machine/kubelet/maxPods, set to 120.", "Nothing is sent to a machine. Saving comes later.",
				"changes show '" + clusterA + "'", "changes undo '" + clusterA + "' 'chg_a' --base 7"}},
		{"set for all machines from a file, the main document named", []string{"config", "set", clusterA, "/a", "--file", file, "--place", "all", "--document", "v1alpha1"}, "",
			waitingRow("chg_b", "all", "", "set", "/a", `"- a\n- b\n"`, "2"),
			`{"act":"set","place":"all","pointer":"/a","value":"- a\n- b\n"}`,
			[]string{"Waits at all machines: v1alpha1 /a, set to:", "  - a", "  - b"}},
		{"set at a machine by name from standard input, in a named document", []string{"config", "set", "alpha", "/a~1b", "--file", "-", "--machine", "w-1", "--document", "Kind/n", "--base", "3"}, "true\n",
			waitingRow("chg_c", "machine", "mch_w", "set", "/a~1b", `"true\n"`, "4"),
			`{"act":"set","baseRevision":3,"document":"Kind/n","machine":"mch_w","pointer":"/a~1b","value":"true\n"}`,
			[]string{"Waits at machine w-1:", "set to true."}},
		{"a value that begins with a dash", []string{"config", "set", "alpha", "/a", "--place", "controlplane", "--", "-1"}, "",
			waitingRow("chg_d", "controlplane", "", "set", "/a", `"-1"`, "1"),
			`{"act":"set","place":"controlplane","pointer":"/a","value":"-1"}`,
			[]string{"Waits at the control planes: v1alpha1 /a, set to -1."}},
		{"unset at a machine", []string{"config", "unset", "alpha", "/a", "--machine", "mch_w"}, "",
			waitingRow("chg_e", "machine", "mch_w", "unset", "/a", "", "1"),
			`{"act":"unset","machine":"mch_w","pointer":"/a"}`,
			[]string{"Waits at machine mch_w: v1alpha1 /a, removes this machine's setting."}},
		{"leave out at a role", []string{"config", "leave-out", "alpha", "/a", "--place", "worker"}, "",
			waitingRow("chg_f", "worker", "", "leave-out", "/a", "", "1"),
			`{"act":"leave-out","place":"worker","pointer":"/a"}`,
			[]string{"Waits at the workers: v1alpha1 /a, left out here."}},
		{"a value the caller is not shown", []string{"config", "set", "alpha", "/a", "1", "--place", "all"}, "",
			waitingRow("chg_g", "all", "", "set", "/a", "", "1"), `{"act":"set","place":"all","pointer":"/a","value":"1"}`,
			[]string{"set to a value not shown to you."}},
	} {
		t.Run(x.name, func(t *testing.T) {
			changesServer(t, 62, changesAnswers(), x.row)
			var out string
			withStdin(t, x.stdin, func() { out = ctl(t, x.args...) })
			if got := posted(); len(got) != 1 || got[0] != x.body {
				t.Errorf("sent %q; want %s", got, x.body)
			}
			for _, w := range x.want {
				wantIn(t, out, squashed(w))
			}
		})
	}
	t.Run("-o json is the answer", func(t *testing.T) {
		changesServer(t, 62, changesAnswers(), setRow)
		code, out, errOut := runDrift(t, "config", "set", "alpha", "/a", "1", "--place", "all", "-o", "json")
		if code != 0 || strings.TrimSpace(out) != setRow {
			t.Errorf("exit %d, %q, %q", code, out, errOut)
		}
	})
}

func TestConfigWriteNotSent(t *testing.T) {
	for _, x := range []struct {
		args, want string
		revision   int
	}{
		{"config set alpha /a 1", "--place or --machine, one of the two", 62},
		{"config set alpha /a 1 --place all --machine w-1", "--place or --machine, one of the two", 62},
		{"config set alpha /a 1 --place workers", "--place is all, controlplane or worker, not workers", 62},
		{"config set alpha /a --place all", "a cluster, a setting and a value", 62},
		{"config set alpha /a 1 --file x --place all", "takes a cluster and a setting, got 3", 62},
		{"config unset alpha /a 1 --place all", "takes a cluster and a setting, got 3", 62},
		{"config set alpha /a 1 --place all --base 0", "--base is the revision that changes show prints", 62},
		{"config set alpha /a 1 --place all", "needs revision 55", 54},
		{"config unset alpha /a --place all", "needs revision 58", 57},
		{"config leave-out alpha /a --place all", "needs revision 58", 57},
		{"changes show alpha", "needs revision 55", 54},
		{"changes show alpha --machine w-1", "needs revision 62", 61},
		{"changes undo alpha chg_a", "changes undo takes --base", 62},
		{"changes undo alpha chg_a --base 1", "needs revision 55", 54},
	} {
		changesServer(t, x.revision, changesAnswers(), setRow)
		code, out, errOut := runDrift(t, strings.Fields(x.args)...)
		if code == 0 || out != "" || !strings.Contains(errOut, x.want) || len(posted()) != 0 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, posted %q; want %q", x.args, code, out, errOut, posted(), x.want)
		}
	}
	changesServer(t, 62, changesAnswers(), setRow)
	code, _, errOut := runDrift(t, "config", "set", "alpha", "/a", "a: 1\nb: 2", "--place", "all")
	if code != 2 || !strings.Contains(errOut, "is given with --file") || len(posted()) != 0 {
		t.Errorf("a value of two lines as an argument: exit %d, %q", code, errOut)
	}
}

func TestConfigWriteRefused(t *testing.T) {
	row := `"change":"chg_a","revision":7,"author":"svc_BWSYNTH","at":"2026-12-30T05:00:00Z",`
	for _, x := range []struct {
		name, act, members, status, code string
		extra                            []string
		want, not                        []string
	}{
		{"a change waits there", "set", `"rule":"stale-base",` + row, "409", "conflict", nil,
			[]string{"svc_BWSYNTH changed this at 2026-12-30T05:00:00Z: Set to 120.", "To replace it: bronzewardctl --context lab config set '" + clusterA + "'", "'121' --base '7'"}, []string{"Waits at", "Next:"}},
		{"it moved", "set", `"rule":"stale-base",` + row, "409", "conflict", []string{"--base", "3"},
			[]string{"To replace it:", "--base '7'"}, []string{"--base '3'"}},
		{"nothing waits any more", "set", `"rule":"stale-base",`, "409", "conflict", []string{"--base", "3"},
			[]string{"Not changed: nothing waits here now.", "config set"}, []string{"To replace", "--base '", "Next:"}},
		{"held by another", "set", `"rule":"overlaps","change":"chg_a",`, "409", "conflict", nil,
			[]string{"A change that waits holds this setting or is inside it. Waiting at v1alpha1 /machine/kubelet/maxPods: Set to 120. Undo it first.", "changes undo '" + clusterA + "' 'chg_a' --base 7"}, nil},
		{"nothing here", "unset", `"rule":"nothing-here",`, "409", "conflict", nil,
			[]string{"To leave it out here instead: bronzewardctl --context lab config leave-out '" + clusterA + "'"}, nil},
		{"own text", "set", `"rule":"own-text",`, "403", "forbidden", nil, []string{"own-text"}, []string{"To replace"}},
	} {
		t.Run(x.name, func(t *testing.T) {
			a := changesAnswers(setRow)
			a["POST "+changesPath] = changeRefusal(x.status, x.code, x.members)
			changesServer(t, 62, a, "")
			args := []string{"config", x.act, "alpha", "/machine/kubelet/maxPods", "--place", "worker"}
			if x.act == "set" {
				args = append(args, "121")
			}
			code, out, errOut := runDrift(t, append(args, x.extra...)...)
			if code != 1 || out != "" || len(posted()) != 1 {
				t.Errorf("exit %d, stdout %q, posted %q", code, out, posted())
			}
			shown := strings.ReplaceAll(errOut, "bronzewardctl '--context' 'lab'", "bronzewardctl")
			for _, w := range x.want {
				if !strings.Contains(shown, w) {
					t.Errorf("stderr lacks %q:\n%s", w, errOut)
				}
			}
			for _, w := range x.not {
				if strings.Contains(shown, w) {
					t.Errorf("stderr holds %q:\n%s", w, errOut)
				}
			}
		})
	}
}

// TestConfigWriteUnknown: the line that repeats a write names the cluster and the machine by identifier and asks for
// the value on standard input again.
func TestConfigWriteUnknown(t *testing.T) {
	a := changesAnswers()
	a["POST "+changesPath] = changeRefusal("500", "internal", "")
	changesServer(t, 62, a, "")
	var code int
	var errOut string
	withStdin(t, "120\n", func() {
		code, _, errOut = runDrift(t, "config", "set", "alpha", "/a", "--file", "-", "--machine", "w-1")
	})
	for _, w := range []string{"outcome unknown", "give the value on standard input again", "'" + clusterA + "'", "--machine 'mch_w'", "--file '-'"} {
		if code != 3 || !strings.Contains(errOut, w) {
			t.Errorf("exit %d, stderr lacks %q:\n%s", code, w, errOut)
		}
	}
}

func TestChangesUndo(t *testing.T) {
	undo := "DELETE " + changesPath + "/chg_a"
	for _, x := range []struct {
		name, answer string
		code         int
		want         string
	}{
		{"done", "204 ", 0, "Undone: v1alpha1 /machine/kubelet/maxPods, Workers."},
		{"gone", strings.Replace(changeRefusal("404", "not-found", ""), `"detail":"d`, `"detail":"no such change`, 1), 1, "Nothing was undone. This was gone already: v1alpha1 /machine/kubelet/maxPods, Workers."},
		{"written again", changeRefusal("409", "conflict", `"rule":"stale-base","change":"chg_a","revision":7,`), 1,
			"Nothing was undone: svc_BWSYNTH changed v1alpha1 /machine/kubelet/maxPods, Workers at 2026-12-30T05:00:00Z.\nIt is now: Set to 120.\nTo undo it as it is now: bronzewardctl"},
	} {
		t.Run(x.name, func(t *testing.T) {
			a := changesAnswers(setRow)
			a[undo] = x.answer
			changesServer(t, 62, a, "")
			code, out, errOut := runDrift(t, "changes", "undo", "alpha", "chg_a", "--base", "6")
			if code != x.code || !strings.Contains(out+errOut, x.want) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %q", code, out, errOut, x.want)
			}
			if !strings.Contains(strings.Join(uris(), "\n"), undo+"?baseRevision=6") {
				t.Errorf("sent %q", uris())
			}
		})
	}
	a := changesAnswers(setRow)
	a[undo] = "204 "
	changesServer(t, 62, a, "")
	if code, out, errOut := runDrift(t, "changes", "undo", "alpha", "chg_a", "--base", "7", "-o", "json"); code != 0 || out != "" {
		t.Errorf("-o json: exit %d, %q, %q", code, out, errOut)
	}
}

// TestConfigWriteReadAgain: the line that replaces a change says where a value from --file is read from again.
func TestConfigWriteReadAgain(t *testing.T) {
	file := filepath.Join(t.TempDir(), "v")
	if err := os.WriteFile(file, []byte("121\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := changesAnswers(setRow)
	a["POST "+changesPath] = changeRefusal("409", "conflict", `"rule":"stale-base","change":"chg_a","revision":7,`)
	for from, want := range map[string]string{
		file: "The value is read again from " + file + " when you run it.",
		"-":  "It asks for input again: give the value on standard input again.",
	} {
		changesServer(t, 62, a, "")
		setStdin(t, "121\n")
		code, _, errOut := runDrift(t, "config", "set", "alpha", "/machine/kubelet/maxPods", "--file", from, "--place", "worker")
		if code != 1 || !strings.Contains(errOut, "--base '7'") || !strings.Contains(errOut, want) {
			t.Errorf("--file %s: exit %d, %q; want %q", from, code, errOut, want)
		}
	}
}

// TestChangesUndoMachine: undo names a machine by its name, and by its identifier where it has none.
func TestChangesUndoMachine(t *testing.T) {
	for _, x := range []struct{ machine, want string }{
		{"mch_w", "Undone: v1alpha1 /b, w-1."},
		{"mch_gone", "Undone: v1alpha1 /b, mch_gone."},
	} {
		a := changesAnswers(waitingRow("chg_m", "machine", x.machine, "unset", "/b", "", "9"))
		a["DELETE "+changesPath+"/chg_m"] = "204 "
		changesServer(t, 62, a, "")
		code, out, errOut := runDrift(t, "changes", "undo", "alpha", "chg_m", "--base", "9")
		if code != 0 || !strings.Contains(out, x.want) {
			t.Errorf("%s: exit %d, %q, %q; want %q", x.machine, code, errOut, out, x.want)
		}
	}
}

// TestChangesCard: a card's row is named by its card and says what it sets, everywhere a row is worded. Values that the
// server did not give are said to be not shown.
func TestChangesCard(t *testing.T) {
	cardRow := func(sets string) string {
		return `{"id":"chg_c","place":"machine","machine":"mch_w","act":"set","card":"eth0","author":"svc_BWSYNTH","at":"2026-12-30T05:00:00Z","revision":9` + sets + "}"
	}
	full := cardRow(`,"addresses":["192.0.2.10/24","2001:db8::10/64"],"gateways":["192.0.2.1"],"dhcp":false`)
	const sets = "Set to 192.0.2.10/24, 2001:db8::10/64, gateway 192.0.2.1, DHCP off"
	for _, x := range []struct{ name, row, want string }{
		{"shown", full, "chg_c 9 w-1 Network card eth0 " + sets + " svc_BWSYNTH"},
		{"no address", cardRow(`,"addresses":[],"gateways":[],"dhcp":true`), "Network card eth0 Set to no fixed address, DHCP on"},
		{"not shown", cardRow(""), "Network card eth0 Set to a value not shown to you"},
	} {
		changesServer(t, 61, changesAnswers(x.row), "") // the list alone: nothing is compared
		if out := squashed(ctl(t, "changes", "show", "alpha")); !strings.Contains(out, x.want) {
			t.Errorf("%s: lacks %q:\n%s", x.name, x.want, out)
		}
	}

	refused := changeRefusal("409", "conflict", `"rule":"stale-base","change":"chg_c","revision":9,`)
	for _, x := range []struct {
		name, post, undo string
		args             []string
		code             int
		want             string
	}{
		{"undone", "", "204 ", []string{"changes", "undo", "alpha", "chg_c", "--base", "9"}, 0, "Undone: Network card eth0, w-1."},
		{"written again", "", refused, []string{"changes", "undo", "alpha", "chg_c", "--base", "8"}, 1,
			"changed Network card eth0, w-1 at 2026-12-30T05:00:00Z.\nIt is now: " + sets + "."},
		{"in the way", changeRefusal("409", "conflict", `"rule":"overlaps","change":"chg_c",`), "", []string{"config", "set", "alpha", "/machine/network", "{}", "--machine", "w-1"}, 1,
			"Waiting at Network card eth0: " + sets + ". Undo it first."},
	} {
		a := changesAnswers(full)
		a["POST "+changesPath], a["DELETE "+changesPath+"/chg_c"] = x.post, x.undo
		changesServer(t, 64, a, "")
		code, out, errOut := runDrift(t, x.args...)
		if code != x.code || !strings.Contains(out+errOut, x.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want %q", x.name, code, out, errOut, x.want)
		}
	}
}

// TestConfigWriteNotAsTyped: what standard input or an argument cannot carry unchanged is refused, and nothing is sent.
func TestConfigWriteNotAsTyped(t *testing.T) {
	for _, x := range []struct {
		args []string
		want string
	}{
		{[]string{"--token-stdin", "config", "set", "alpha", "/a", "--file", "-", "--place", "all"}, "read standard input"},
		{[]string{"config", "set", "alpha", "/a\xff", "v", "--place", "all"}, "not UTF-8"},
		{[]string{"config", "set", "alpha", "/a", "v\xff", "--place", "all"}, "not UTF-8"},
		{[]string{"config", "unset", "alpha", "/a", "--document", "K/n\xff", "--place", "all"}, "not UTF-8"},
	} {
		changesServer(t, 62, changesAnswers(), setRow)
		setStdin(t, "120\n")
		code, _, errOut := runDrift(t, x.args...)
		if code != 2 || !strings.Contains(errOut, x.want) || len(posted()) != 0 {
			t.Errorf("%q: exit %d, %q, posted %q; want %q", x.args, code, errOut, posted(), x.want)
		}
	}
}

// TestConfigWriteNotAsTypedMore: a machine's ID that is not UTF-8, and a value and a token from one standard input.
func TestConfigWriteNotAsTypedMore(t *testing.T) {
	for _, x := range []struct {
		args []string
		want string
	}{
		{[]string{"config", "set", "alpha", "/a", "v", "--machine", "mch_\xff"}, "not UTF-8"},
		{[]string{"--token-file", "STDIN", "config", "set", "alpha", "/a", "--file", "-", "--place", "all"}, "read standard input"},
	} {
		changesServer(t, 62, changesAnswers(), setRow)
		setStdin(t, "bwt_BWSYNTH\n")
		if x.args[0] == "--token-file" {
			x.args[1] = stdin.Name()
		}
		code, _, errOut := runDrift(t, x.args...)
		if code != 2 || !strings.Contains(errOut, x.want) || len(posted()) != 0 {
			t.Errorf("%q: exit %d, %q, posted %q; want %q", x.args, code, errOut, posted(), x.want)
		}
	}
}

// TestChangesInTheWay: a change that is in the way and went is said to be gone; one that cannot be read, to be unread.
func TestChangesInTheWay(t *testing.T) {
	set := []string{"config", "set", "alpha", "/a", "1", "--place", "all"}
	for _, x := range []struct {
		list, refusal string
		args          []string
		want          string
	}{
		{listOf(), "overlaps", set, "Not changed: the change that was in the way is gone. Run it again: "},
		// The server judges the base first, so the one typed still names the row that is replaced.
		{listOf(), "overlaps", append(set[:len(set):len(set)], "--base", "4"), "--base '4'"},
		{"", "overlaps", set, "A change that waits is in the way, and it could not be read. See what waits: "},
		{"", "stale-base", []string{"changes", "undo", "alpha", "chg_a", "--base", "6"}, "and what it is now could not be read. See what waits: "},
	} {
		a := changesAnswers()
		refused := changeRefusal("409", "conflict", `"rule":"`+x.refusal+`","change":"chg_a","revision":7,`)
		a["POST "+changesPath], a["DELETE "+changesPath+"/chg_a"] = refused, refused
		a["GET "+changesPath] = cmp.Or(x.list, changeRefusal("403", "forbidden", ""))
		changesServer(t, 62, a, "")
		if code, _, errOut := runDrift(t, x.args...); code != 1 || !strings.Contains(errOut, x.want) {
			t.Errorf("%q: exit %d, %q; want %q", x.args, code, errOut, x.want)
		}
	}
}

// TestChangesRepeatRefused: a repeat that is refused leaves the first attempt's outcome unknown, so no advice says
// that nothing happened or offers to send the change again.
func TestChangesRepeatRefused(t *testing.T) {
	repeat := []string{"--idempotency-key", "BWSYNTHkey0000000000AA", "--expect-epoch", recoveryEpochHeader, "--expect-principal", "svc_BWSYNTH"}
	a := changesAnswers(setRow)
	a["POST "+changesPath] = changeRefusal("409", "conflict", `"rule":"stale-base","change":"chg_a","revision":7,`)
	a["DELETE "+changesPath+"/chg_a"] = strings.Replace(changeRefusal("404", "not-found", ""), `"detail":"d`, `"detail":"no such change`, 1)
	for _, args := range [][]string{
		{"config", "set", clusterA, "/machine/kubelet/maxPods", "121", "--place", "worker"},
		{"changes", "undo", clusterA, "chg_a", "--base", "6"},
	} {
		changesServer(t, 62, a, "")
		code, _, errOut := runDrift(t, append(args, repeat...)...)
		if code != 3 || !strings.Contains(errOut, "outcome unknown") || strings.Contains(errOut, "To replace it") || strings.Contains(errOut, "Nothing was undone") {
			t.Errorf("%q: exit %d, %q", args, code, errOut)
		}
	}
}

// TestChangesMovedPage: a change written again between two pages is read twice; the later page holds what it says now.
func TestChangesMovedPage(t *testing.T) {
	a := changesAnswers()
	a["GET "+changesPath] = `{"items":[` + setRow + `],"next":"p2"}`
	later := waitingRow("chg_a", "worker", "", "set", "/machine/kubelet/maxPods", `"130"`, "8")
	a["GET "+changesPath+"?cursor=p2"] = listOf(later)
	changesServer(t, 61, a, "") // the list alone: nothing is compared
	if out := ctl(t, "changes", "show", "alpha"); strings.Count(out, "chg_a") != 1 || !strings.Contains(out, "Set to 130") {
		t.Errorf("the table:\n%s", out)
	}
	if _, out, _ := runDrift(t, "changes", "show", "alpha", "-o", "json"); strings.TrimSpace(out) != `{"changes":[`+later+`]}` {
		t.Errorf("-o json: %q", out)
	}
}

// TestChangesGoneMeanwhile: a change that went between the refusal and the read is said to be gone.
func TestChangesGoneMeanwhile(t *testing.T) {
	a := changesAnswers()
	a["POST "+changesPath] = changeRefusal("409", "conflict", `"rule":"stale-base","change":"chg_a","revision":7,`)
	a["DELETE "+changesPath+"/chg_a"] = changeRefusal("409", "conflict", `"rule":"stale-base","change":"chg_a","revision":7,`)
	changesServer(t, 62, a, "")
	code, _, errOut := runDrift(t, "config", "set", "alpha", "/a", "1", "--place", "all", "--base", "3")
	if code != 1 || !strings.Contains(errOut, "Not changed: the change that was there is gone. Run it again without --base:") || strings.Contains(errOut, "A change waits here") {
		t.Errorf("set: exit %d, %q", code, errOut)
	}
	code, _, errOut = runDrift(t, "changes", "undo", "alpha", "chg_a", "--base", "6")
	if code != 1 || !strings.Contains(errOut, "Nothing was undone. This was gone already: chg_a.") {
		t.Errorf("undo: exit %d, %q", code, errOut)
	}
}

// TestChangesShowNoNames: a list whose machines cannot be read shows their identifiers. Where the server compares, the
// command says that none was compared and fails.
func TestChangesShowNoNames(t *testing.T) {
	a := changesAnswers(waitingRow("chg_m", "machine", "mch_w", "unset", "/b", "", "9"))
	a["GET /api/v1/machines"] = changeRefusal("403", "forbidden", "")
	changesServer(t, 61, a, "")
	wantIn(t, ctl(t, "changes", "show", "alpha"), "chg_m 9 mch_w v1alpha1 /b")

	changesServer(t, 62, a, "")
	code, out, errOut := runDrift(t, "changes", "show", "alpha")
	if code != 1 || !strings.Contains(out, "chg_m") || !strings.Contains(out, "The machines could not be read, so none is compared.") ||
		!strings.Contains(errOut, "403") {
		t.Errorf("exit %d, %q:\n%s", code, errOut, out)
	}
	if code, out, _ := runDrift(t, "changes", "show", "alpha", "-o", "json"); code != 1 || out != "" {
		t.Errorf("-o json: exit %d, %q", code, out)
	}
}

// TestChangesShowLines: one machine's line says "Nothing changes" only where the answer compared and every change
// reaches the machine.
func TestChangesShowLines(t *testing.T) {
	setting := func(changed, decided string) string {
		return `{"document":"","pointer":"/a","changes":["chg_a"],"changed":` + changed + `,"would":{"decidedBy":"` + decided + `"}}`
	}
	warning := `{"kind":"eviction-limits","message":"m"}`
	for _, x := range []struct{ name, role, rest, reaches, want string }{
		{"nothing changes", `"worker"`, `"compared":true,"settings":[]`, "true", "w-1: Nothing changes"},
		{"no warning", `"worker"`, `"compared":true,"settings":[],"warnings":[]`, "true", "w-1: Nothing changes"},
		{"a warning", `"worker"`, `"compared":true,"settings":[],"warnings":[` + warning + `]`, "true", "w-1: Nothing changes. 1 warning."},
		{"two warnings, not reached", `"worker"`, `"compared":true,"settings":[],"warnings":[` + warning + "," + warning + `]`, "false",
			"w-1: No waiting change reaches it. 2 warnings."},
		{"one", `"worker"`, `"compared":true,"settings":[` + setting("true", "place") + `]`, "true", "w-1: 1 setting changes"},
		{"two", `"worker"`, `"compared":true,"settings":[` + setting("true", "place") + "," + setting("true", "order") + `]`, "true", "w-1: 2 settings change"},
		{"blocked", `"worker"`, `"compared":true,"settings":[` + setting("true", "undecided") + `],"blocked":[{"kind":"place","message":"m"}]`, "true",
			"w-1: Cannot be saved: the rules of places do not allow it"},
		{"refused", `"worker"`, `"compared":true,"settings":[],"refused":[{"cause":"no-revision","fragment":"f"}]`, "true",
			"w-1: Cannot be saved: a publication would refuse a fragment or profile"},
		{"not compared", `"worker"`, `"compared":false,"reason":"not-settings","unreadable":"changes","settings":[]`, "true",
			"w-1: Not compared: with the waiting changes, a text cannot be read as settings"},
		{"no reason", `"worker"`, `"compared":false,"settings":[]`, "true", "w-1: Not compared: the server gives no reason"},
		{"today's order goes on deciding", `"worker"`, `"compared":true,"settings":[` + setting("false", "order") + `]`, "true", "w-1: Nothing changes"},
		{"an older server's reason", `"worker"`, `"compared":false,"reason":"todays-order","settings":[]`, "true",
			"w-1: Not compared: the order of the texts today, not their place, decides a setting that a change touches"},
		{"not for you", `"worker"`, `"withheld":true,"settings":[]`, "true", "w-1: Not compared for you"},
		{"no role", "null", `"compared":true,"settings":[]`, "false", "w-1: No waiting change reaches it. Its role is not recorded"},
		{"does not reach, not compared", `"worker"`, `"compared":false,"reason":"no-import-base","settings":[]`, "false",
			"w-1: No waiting change reaches it. Not compared: no imported configuration is in use for it yet"},
	} {
		a := changesAnswers(setRow)
		a["GET /api/v1/machines"] = listOf(`{"id":"mch_w","cluster":"` + clusterA + `","name":"w-1","role":` + x.role + `}`)
		a["GET "+comparePath] = answered("mch_w", x.role, x.rest, "chg_a:7:"+x.reaches)
		changesServer(t, 62, a, "")
		code, out, errOut := runDrift(t, "changes", "show", "alpha")
		if code != 0 || !strings.Contains(out, "\n"+x.want+"\n") {
			t.Errorf("%s: exit %d, stderr %q; want the line %q in:\n%s", x.name, code, errOut, x.want, out)
		}
	}
}

func TestChangesShow(t *testing.T) {
	here := waitingRow("chg_m", "machine", "mch_w", "unset", "/b", "", "9")
	full := func() map[string]string {
		a := changesAnswers(here, setRow)
		a["GET "+comparePath+"?machine=mch_w"] = answered("mch_w", `"worker"`, `"compared":true,"settings":[]`, "chg_a:7:true", "chg_m:9:true")
		a["GET "+comparePath+"?machine=mch_c"] = answered("mch_c", `"controlplane"`, `"compared":true,"settings":[]`)
		a["GET "+comparePath+"?machine=mch_n"] = answered("mch_n", "null", `"compared":true,"settings":[]`, "chg_a:7:false")
		return a
	}
	changesServer(t, 62, full(), "")
	code, out, errOut := runDrift(t, "changes", "show", "alpha")
	got := squashed(out)
	for _, w := range []string{"CHANGE REVISION PLACE DOCUMENT SETTING WHAT WHO WHEN",
		"chg_a 7 Workers v1alpha1 /machine/kubelet/maxPods Set to 120 svc_BWSYNTH 2026-12-30T05:00:00Z",
		"chg_m 9 w-1 v1alpha1 /b Removes this machine's setting", "Nothing is sent to a machine. Saving comes later.",
		"What each machine would get", "“Today” is what the published texts give.", "cp-1: No waiting change reaches it.",
		"new-1: No waiting change reaches it. Its role is not recorded", "w-1: Nothing changes"} {
		if code != 0 || !strings.Contains(got, squashed(w)) {
			t.Errorf("exit %d, %q, lacks %q:\n%s", code, errOut, w, out)
		}
	}
	if strings.Index(out, "chg_a") > strings.Index(out, "chg_m") {
		t.Errorf("the wider place is not first:\n%s", out)
	}

	t.Run("json", func(t *testing.T) {
		changesServer(t, 62, full(), "")
		code, out, errOut := runDrift(t, "changes", "show", "alpha", "-o", "json")
		want := `{"changes":[` + here + "," + setRow + `],"machines":[` + full()["GET "+comparePath+"?machine=mch_c"] + ","
		if code != 0 || !strings.HasPrefix(out, want) {
			t.Errorf("exit %d, %q, %q; want it to begin %q", code, errOut, out, want)
		}
	})
	t.Run("a machine that cannot be read", func(t *testing.T) {
		a := full()
		a["GET "+comparePath+"?machine=mch_c"] = changeRefusal("403", "forbidden", "")
		changesServer(t, 62, a, "")
		code, out, errOut := runDrift(t, "changes", "show", "alpha")
		if code != 1 || !strings.Contains(out, "cp-1: Could not be read.\n") || !strings.Contains(out, "w-1: Nothing changes") || !strings.Contains(errOut, "403") {
			t.Errorf("exit %d, %q:\n%s", code, errOut, out)
		}
		if code, out, _ := runDrift(t, "changes", "show", "alpha", "-o", "json"); code != 1 || out != "" {
			t.Errorf("-o json: exit %d, %q", code, out)
		}
	})
	t.Run("the list moved", func(t *testing.T) {
		a := full()
		a["GET "+comparePath+"?machine=mch_w"] = answered("mch_w", `"worker"`, `"compared":true,"settings":[]`, "chg_a:8:true", "chg_m:9:true")
		changesServer(t, 62, a, "")
		code, out, errOut := runDrift(t, "changes", "show", "alpha")
		if code != 1 || !strings.Contains(out, "w-1: "+movedWords+"\n") || strings.Contains(out, "w-1: Nothing changes") || !strings.Contains(errOut, "run the command again") {
			t.Errorf("exit %d, %q:\n%s", code, errOut, out)
		}
		if code, out, _ := runDrift(t, "changes", "show", "alpha", "-o", "json"); code != 1 || out != "" {
			t.Errorf("-o json: exit %d, %q", code, out)
		}
	})
	t.Run("a server that does not compare", func(t *testing.T) {
		changesServer(t, 61, full(), "")
		out := ctl(t, "changes", "show", "alpha")
		wantIn(t, out, "This server serves API revision 61; comparing needs revision 62.")
		if strings.Contains(out, "Nothing changes") || strings.Contains(strings.Join(uris(), " "), "comparison") {
			t.Errorf("compared:\n%s", out)
		}
	})
	t.Run("nothing waits", func(t *testing.T) {
		changesServer(t, 62, changesAnswers(), "")
		out := ctl(t, "changes", "show", "alpha")
		wantIn(t, out, "No change waits in this cluster.")
		if strings.Contains(out, "Nothing changes") {
			t.Errorf("says nothing changes:\n%s", out)
		}
	})
	t.Run("more machines than one page", func(t *testing.T) {
		a := full()
		a["GET /api/v1/machines"] = `{"items":[{"id":"mch_c","name":"cp-1"}],"next":"p2"}`
		a["GET /api/v1/machines?cursor=p2"] = listOf(`{"id":"mch_w","name":"w-1","role":"worker"}`)
		changesServer(t, 62, a, "")
		out := ctl(t, "changes", "show", "alpha")
		wantIn(t, out, "cp-1: No waiting change reaches it.", "w-1: Nothing changes")
	})
}

func TestChangesShowMachine(t *testing.T) {
	side := func(place, value, extra string) string {
		return `{"place":"` + place + `","own":false,"fragment":"f","document":"","pointer":"/machine/kubelet/maxPods","value":"` + value + `"` + extra + `}`
	}
	settings := `"compared":true,"settings":[{"document":"","pointer":"/machine/kubelet/maxPods","changes":["chg_a"],"changed":true,` +
		`"stored":{"decidedBy":"place","value":"110","from":` + side("all", "110", "") + `},` +
		`"would":{"decidedBy":"place","value":"120","from":` + side("worker", "120", `,"waiting":true`) + `,"beats":[` + side("all", "110", "") + `]}}],` +
		`"blocked":[{"kind":"does-not-fit","message":"why it does not fit","change":"chg_a"}],` +
		`"warnings":[{"kind":"eviction-limits","message":"A limit is off."},{"kind":"no-address","message":"No card that leads out of the machine gets an address of its own from these settings. If the machine gets none in another way, it leaves the network."}]`
	a := changesAnswers(setRow)
	a["GET "+comparePath] = answered("mch_w", `"worker"`, settings, "chg_a:7:true")
	changesServer(t, 62, a, "")
	out := ctl(t, "changes", "show", "alpha", "--machine", "w-1")
	for _, w := range []string{"w-1: 1 setting changes. Cannot be saved: a change does not fit what the cluster holds now",
		"No release is applied to this machine yet.",
		"Cannot be saved: a change does not fit what the cluster holds now: v1alpha1 /machine/kubelet/maxPods, Workers.",
		"why it does not fit", "To undo it: bronzewardctl", "Today: 110 (all machines, fragment f)",
		"With the changes: 120 (a change that waits at Workers)", "beats 110 of all machines, fragment f",
		"Warning: A limit is off.",
		"Warning: No card that leads out of the machine gets an address of its own from these settings. If the machine gets none in another way, it leaves the network."} {
		wantIn(t, out, squashed(w))
	}
	if strings.Contains(out, "cp-1") || strings.Contains(out, "list above") {
		t.Errorf("another machine, or words about a list's button:\n%s", out)
	}
	a["GET "+comparePath] = answered("mch_w", `"worker"`, `"compared":true,"settings":[],"blocked":[{"kind":"place","message":"why not","change":"chg_a"}]`, "chg_a:7:true")
	changesServer(t, 62, a, "")
	if out := ctl(t, "changes", "show", "alpha", "--machine", "w-1"); !strings.Contains(out, "why not") || !strings.Contains(out, "To undo it: bronzewardctl") || strings.Contains(out, "list above") {
		t.Errorf("blocked by place:\n%s", out)
	}
	a["GET "+comparePath] = answered("mch_w", `"worker"`, settings, "chg_a:7:true")
	changesServer(t, 62, a, "")
	code, raw, errOut := runDrift(t, "changes", "show", "alpha", "--machine", "w-1", "-o", "json")
	if code != 0 || strings.TrimSpace(raw) != a["GET "+comparePath] {
		t.Errorf("exit %d, %q, %q", code, errOut, raw)
	}
}

// TestChangesShowStoredUnread: where the stored texts cannot be read, the command says that what changes cannot
// be shown, prints what a change touches of the result the server gives, and counts the rest.
func TestChangesShowStoredUnread(t *testing.T) {
	would := func(pointer, changes, value string) string {
		return `{"document":"","pointer":"` + pointer + `","changes":[` + changes + `],"would":{"decidedBy":"place","value":"` + value + `"}}`
	}
	a := changesAnswers(setRow)
	a["GET "+comparePath] = answered("mch_w", `"worker"`, `"compared":false,"reason":"differs","unreadable":"stored","settings":[`+
		would("/machine/env/UNTOUCHED", "", "stays")+","+would("/machine/kubelet/maxPods", `"chg_a"`, "120")+
		`,{"document":"","pointer":"/machine/env/GONE","changes":["chg_a"]},{"document":"","pointer":"/machine/kubelet","changes":["chg_a"]}]`, "chg_a:7:true")
	changesServer(t, 62, a, "")
	out := ctl(t, "changes", "show", "alpha", "--machine", "w-1")
	// A block with a setting inside it that the result holds is not said to hold nothing.
	if n := strings.Count(out, "Nothing is written here."); n != 1 {
		t.Errorf("said %d times:\n%s", n, out)
	}
	for _, w := range []string{"w-1: Not compared: ",
		"Bronzeward cannot show what changes on this machine, because it cannot compare it with today. This is what the machine gets with the changes:",
		"/machine/kubelet/maxPods", "120", "A change at Workers touches it.", "/machine/env/GONE", "Nothing is written here.",
		"The other setting: the same command with -o yaml."} {
		wantIn(t, out, squashed(w))
	}
	for _, not := range []string{"Today:", "Nothing changes", "With the changes:", "UNTOUCHED"} {
		if strings.Contains(out, not) {
			t.Errorf("%q stands in:\n%s", not, out)
		}
	}
	a["GET "+comparePath] = answered("mch_w", `"worker"`, `"compared":false,"reason":"differs","unreadable":"stored","settings":[`+
		would("/machine/env/FIRST", "", "a")+","+would("/machine/env/LAST", "", "b")+`]`, "chg_a:7:true")
	changesServer(t, 62, a, "")
	out = ctl(t, "changes", "show", "alpha", "--machine", "w-1")
	wantIn(t, out, squashed("This is what the machine gets with the changes:"), squashed("The other 2 settings: the same command with -o yaml."))
}

// TestChangesShowStructuredEmpty: -o json of a cluster with nothing waiting is two empty lists, and below the
// revision that compares it says on standard error that nothing was compared.
func TestChangesShowStructuredEmpty(t *testing.T) {
	for _, x := range []struct {
		revision    int
		out, errOut string
	}{
		{62, `{"changes":[],"machines":[]}`, ""},
		{61, `{"changes":[]}`, "This server serves API revision 61; comparing needs revision 62."},
	} {
		changesServer(t, x.revision, changesAnswers(), "")
		code, out, errOut := runDrift(t, "changes", "show", "alpha", "-o", "json")
		if code != 0 || strings.TrimSpace(out) != x.out || !strings.Contains(errOut, x.errOut) || (x.errOut == "") != (errOut == "") {
			t.Errorf("revision %d: exit %d, %q, %q; want %q and %q", x.revision, code, errOut, out, x.out, x.errOut)
		}
	}
}

// TestChangesShowNoAnswer: a read that gets no answer, or an answer that is not about this one machine, ends the
// comparison; the rest are counted and nothing says that the server was silent where it answered.
func TestChangesShowNoAnswer(t *testing.T) {
	for _, first := range []string{"hang up", changeRefusal("503", "unavailable", "")} {
		a := changesAnswers(setRow)
		a["GET "+comparePath+"?machine=mch_c"] = first
		changesServer(t, 62, a, "")
		code, out, errOut := runDrift(t, "changes", "show", "alpha")
		if code != 1 || !strings.Contains(out, "cp-1: Could not be read.\n2 more machines were not read.\n") {
			t.Errorf("%q: exit %d, %q:\n%s", first, code, errOut, out)
		}
		if got := strings.Join(uris(), " "); strings.Contains(got, "machine=mch_w") || strings.Contains(got, "machine=mch_n") {
			t.Errorf("%q: another machine was asked: %s", first, got)
		}
	}
}

// TestChangesShowMissingMachine: a machine that a change names and the list of machines does not hold is asked all
// the same, so the command never ends well without it.
func TestChangesShowMissingMachine(t *testing.T) {
	a := changesAnswers(waitingRow("chg_m", "machine", "mch_gone", "unset", "/b", "", "9"))
	a["GET "+comparePath] = changeRefusal("404", "not-found", "")
	changesServer(t, 62, a, "")
	code, out, errOut := runDrift(t, "changes", "show", "alpha")
	if code == 0 || !strings.Contains(out, "mch_gone: Could not be read.") {
		t.Errorf("exit %d, %q:\n%s", code, errOut, out)
	}
	if code, out, _ := runDrift(t, "changes", "show", "alpha", "-o", "json"); code == 0 || out != "" {
		t.Errorf("-o json: exit %d, %q", code, out)
	}
}

// TestChangesShowReadsNoMachines: -o json below the revision that compares reads the list alone.
func TestChangesShowReadsNoMachines(t *testing.T) {
	changesServer(t, 61, changesAnswers(setRow), "")
	code, _, errOut := runDrift(t, "changes", "show", "alpha", "-o", "json")
	if got := strings.Join(uris(), " "); code != 0 || strings.Contains(got, "/machines") {
		t.Errorf("exit %d, %q, read %s", code, errOut, got)
	}
}

package main

import (
	"slices"
	"strings"
	"testing"
)

// config attach and config detach (ginsys/bronzeward#1731) against a server that answers as given; internal/clitest has
// the same commands against the real one.

const (
	fragmentsPath = "/api/v1/fragments"
	baseLib       = "frg_llllllllllllllllllllllllll"
	baseOwn       = "frg_oooooooooooooooooooooooooo"
	ntpLib        = "frg_nnnnnnnnnnnnnnnnnnnnnnnnnn"
	goneLib       = "frg_gggggggggggggggggggggggggg"
	twinOwn       = "frg_tttttttttttttttttttttttttt" // of another cluster
	oldLib        = "frg_rrrrrrrrrrrrrrrrrrrrrrrrrr" // removed, its name in the cluster too
	oldOwn        = "frg_ssssssssssssssssssssssssss"
	deadOwn       = "frg_dddddddddddddddddddddddddd" // removed
)

// head is one fragment head as GET /fragments lists it; cluster "" is the library, revision "" a removed one.
func headRow(id, cluster, name, revision string) string {
	q := func(s string) string {
		if s == "" {
			return "null"
		}
		return `"` + s + `"`
	}
	number := map[string]string{"": "null", frv1: "2", frv2: "3"}[revision]
	if id == baseOwn {
		number = "1"
	} else if id == ntpLib {
		number = "4"
	}
	return `{"id":"` + id + `","cluster":` + q(cluster) + `,"name":"` + name + `","revision":` + q(revision) + `,"revisionNumber":` + number + `}`
}

// itemAnswers is a library with base (in the cluster too), ntp on the second page, a removed name, another cluster's
// fragment of the name ntp, and names that are removed in one of the two or in the cluster.
func itemAnswers(rows ...string) map[string]string {
	a := changesAnswers(rows...)
	a["GET "+fragmentsPath] = `{"items":[` + headRow(baseLib, "", "base", frv2) + "," + headRow(baseOwn, clusterA, "base", frv1) + "," +
		headRow(goneLib, "", "gone", "") + "," + headRow(twinOwn, clusterB, "ntp", frv1) + "," + headRow(oldLib, "", "old", "") + "," +
		headRow(oldOwn, clusterA, "old", frv1) + "," + headRow(deadOwn, clusterA, "dead", "") + `],"next":"p2"}`
	a["GET "+fragmentsPath+"?cursor=p2"] = listOf(headRow(ntpLib, "", "ntp", frv2))
	a["GET "+fragmentsPath+"/"+baseLib+"/revisions"] = `{"items":[{"id":"` + frv1 + `","number":2}],"next":"r2"}`
	a["GET "+fragmentsPath+"/"+baseLib+"/revisions?cursor=r2"] = listOf(`{"id":"` + frv2 + `","number":3}`)
	return a
}

func itemRow(id, place, machine, act, fragment, name string, number, revision string) string {
	row := `{"id":"` + id + `","place":"` + place + `","act":"` + act + `","fragment":"` + fragment + `","itemName":"` + name +
		`","author":"svc_BWSYNTH","at":"2026-12-30T05:00:00Z","revision":` + revision
	if machine != "" {
		row += `,"machine":"` + machine + `"`
	}
	if number != "" {
		row += `,"itemRevision":"` + frv2 + `","itemRevisionNumber":` + number
	}
	return row + "}"
}

// commandsBare drops the context the printed commands carry, so that a line reads as typed.
func commandsBare(s string) string {
	return strings.ReplaceAll(s, "bronzewardctl --context 'lab'", "bronzewardctl")
}

func TestConfigAttachDetach(t *testing.T) {
	undo := "Undo it: bronzewardctl changes undo '" + clusterA + "' 'chg_a' --base 7\n"
	see := "See what one machine would get: bronzewardctl changes show '" + clusterA + "' --machine "
	goes := func(name, from string) string {
		return "Every other version of " + name + " goes from " + from + ", wherever it stood.\nIt waits; no machine gets it yet.\n"
	}
	gone := func(from string) string {
		return "It goes from " + from + ", wherever it stood.\nIt waits; no machine gets it yet.\n"
	}
	// A detach says what can stay and names the comparison that says it (ginsys/bronzeward#1731).
	stays := "A version that a profile brings stays.\n" +
		"What one machine would get: bronzewardctl changes show '" + clusterA + "' --machine "
	for _, x := range []struct {
		name, args, row, body, want string
	}{
		{"attach the library's at a role, the version it holds", "config attach alpha base --place worker --from library",
			itemRow("chg_a", "worker", "", "attach", baseLib, "base", "3", "7"),
			`{"act":"attach","fragment":"` + baseLib + `","place":"worker","revision":"` + frv2 + `"}`,
			"Attaches library fragment base, version 3, at the workers.\n" + goes("base", "each of these machines") + undo + see + "<machine>\n"},
		{"attach the cluster's own for all machines", "config attach alpha base --place all --from cluster",
			itemRow("chg_a", "all", "", "attach", baseOwn, "base", "1", "7"),
			`{"act":"attach","fragment":"` + baseOwn + `","place":"all","revision":"` + frv1 + `"}`,
			"Attaches this cluster's fragment base, version 1, at all machines.\n" + goes("base", "each of these machines") + undo + see + "<machine>\n"},
		{"attach an older version of the library by its number", "config attach alpha base --place controlplane --from library --version 2",
			itemRow("chg_a", "controlplane", "", "attach", baseLib, "base", "2", "7"),
			`{"act":"attach","fragment":"` + baseLib + `","place":"controlplane","revision":"` + frv1 + `"}`,
			"Attaches library fragment base, version 2, at the control planes.\n" + goes("base", "each of these machines") + undo + see + "<machine>\n"},
		{"attach at a machine a name on the second page", "config attach alpha ntp --machine w-1",
			itemRow("chg_a", "machine", "mch_w", "attach", ntpLib, "ntp", "4", "7"),
			`{"act":"attach","fragment":"` + ntpLib + `","machine":"mch_w","revision":"` + frv2 + `"}`,
			"Attaches library fragment ntp, version 4, at machine w-1.\n" + goes("ntp", "this machine") + undo + see + "'w-1'\n"},
		{"detach at a role, with the revision seen", "config detach alpha base --place worker --from cluster --base 6",
			itemRow("chg_a", "worker", "", "detach", baseOwn, "base", "", "7"),
			`{"act":"detach","baseRevision":6,"fragment":"` + baseOwn + `","place":"worker"}`,
			"Detaches this cluster's fragment base at the workers.\n" + gone("each of these machines") + undo + stays + "<machine>\n"},
		{"detach a removed name at a machine", "config detach alpha gone --machine mch_w",
			itemRow("chg_a", "machine", "mch_w", "detach", goneLib, "gone", "", "7"),
			`{"act":"detach","fragment":"` + goneLib + `","machine":"mch_w"}`,
			"Detaches library fragment gone at machine mch_w.\n" + gone("this machine") + undo + stays + "'mch_w'\n"},
	} {
		t.Run(x.name, func(t *testing.T) {
			changesServer(t, 65, itemAnswers(), x.row)
			code, out, errOut := runDrift(t, strings.Fields(x.args)...)
			if got := posted(); len(got) != 1 || got[0] != x.body {
				t.Errorf("sent %q; want %s", got, x.body)
			}
			if code != 0 || commandsBare(out) != x.want {
				t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, errOut, commandsBare(out), x.want)
			}
		})
	}
	t.Run("-o json is the server's row", func(t *testing.T) {
		row := itemRow("chg_a", "worker", "", "attach", ntpLib, "ntp", "4", "7")
		changesServer(t, 65, itemAnswers(), row)
		code, out, errOut := runDrift(t, "config", "attach", "alpha", "ntp", "--place", "worker", "-o", "json")
		if code != 0 || strings.TrimSpace(out) != row {
			t.Errorf("exit %d, %q, %q", code, out, errOut)
		}
	})
}

func TestConfigAttachNotSent(t *testing.T) {
	both := "This cluster and the library both have a fragment named base. Add --from cluster or --from library; nothing was sent"
	for _, x := range []struct {
		args, want string
		revision   int
	}{
		{"config attach alpha base --place worker", both, 65},
		{"config detach alpha base --place worker", both, 65},
		{"config attach alpha base --place worker --version 2", both, 65},
		{"config attach alpha old --place worker", strings.Replace(both, "named base", "named old", 1), 65},
		{"config attach alpha nope --place all", "no fragment named nope in this cluster or in the library; nothing was sent\nThe library's: bronzewardctl fragment list", 65},
		{"config attach alpha ntp --place all --from cluster", "this cluster has no fragment of its own named ntp; nothing was sent", 65},
		{"config detach alpha gone --place all --from cluster", "this cluster has no fragment of its own named gone; nothing was sent", 65},
		{"config attach alpha gone --place all", "library fragment gone was removed and holds no version to attach; nothing was sent\nIts versions: bronzewardctl fragment history '" + goneLib + "'", 65},
		{"config attach alpha base --place all --from library --version 9", "library fragment base has no version 9; nothing was sent\nIts versions: bronzewardctl fragment history '" + baseLib + "'", 65},
		{"config attach alpha base --place all --from library --version 0", "--version is the number of a version of the fragment; nothing was sent", 65},
		{"config attach alpha base --place all --from mine", "--from is cluster or library, not mine; nothing was sent", 65},
		{"config attach alpha --place all", "config attach takes a cluster and a fragment, or a cluster and --profile, got 1 argument(s); nothing was sent", 65},
		{"config attach alpha base", "config attach takes --place or --machine, one of the two; nothing was sent", 65},
		{"config detach alpha base --place all --version 2", "flag provided but not defined: -version", 65},
		{"config attach alpha ntp --place all", "the server serves API revision 64; attaching a fragment needs revision 65 or later; nothing was sent", 64},
		{"config detach alpha ntp --place all", "the server serves API revision 64; detaching a fragment needs revision 65 or later; nothing was sent", 64},
	} {
		changesServer(t, x.revision, itemAnswers(), setRow)
		code, out, errOut := runDrift(t, strings.Fields(x.args)...)
		if code != 2 || out != "" || !strings.Contains(commandsBare(errOut), x.want) || len(posted()) != 0 {
			t.Errorf("%s: exit %d, stdout %q, posted %q, stderr:\n%s\nwant %q", x.args, code, out, posted(), errOut, x.want)
		}
		if x.revision < 65 && slices.ContainsFunc(uris(), func(u string) bool { return u != "GET /api/v1/server" }) {
			t.Errorf("%s: an older server was asked %q", x.args, uris())
		}
	}
}

func TestConfigAttachRefused(t *testing.T) {
	stands := itemRow("chg_a", "worker", "", "attach", baseLib, "base", "2", "7")
	change := `"change":"chg_a","revision":7,"author":"svc_BWSYNTH","at":"2026-12-30T05:00:00Z",`
	for _, x := range []struct {
		name, args, status, code, members string
		want, not                         []string
	}{
		{"a change waits there", "config attach alpha base --from library --place worker", "409", "conflict", `"rule":"stale-base",` + change,
			[]string{"svc_BWSYNTH changed this at 2026-12-30T05:00:00Z. Read it again.\nIt is now: Attaches library fragment base, version 2.",
				"To replace it: bronzewardctl --context lab config attach '" + clusterA + "' base --from library --place worker --version '3' --base '7'"}, []string{"Next:"}},
		{"the other of the name waits", "config attach alpha base --from cluster --place worker", "409", "conflict", `"rule":"overlaps","change":"chg_a",`,
			[]string{`Undo the change "Attaches library fragment base, version 2" (Workers) first.`, "To undo it: bronzewardctl changes undo '" + clusterA + "' 'chg_a' --base 7"}, nil},
		{"a profile brings it", "config attach alpha ntp --place worker", "409", "conflict", `"rule":"comes-with-profile","profile":{"id":"prf_a","name":"web"},`,
			[]string{"web brings it. Attach a newer web or detach it.\nAttach the version it holds now: bronzewardctl config attach '" + clusterA +
				"' --profile 'web' --place worker\nDetach it: bronzewardctl config detach '" + clusterA + "' --profile 'web' --place worker"}, nil},
		{"the list is full", "config attach alpha ntp --place worker", "409", "conflict", `"rule":"list-full",`,
			[]string{"Undo a change first.\nSee what waits: bronzewardctl changes show '" + clusterA + "'"}, nil},
		{"the own version moved", "config attach alpha base --from cluster --place worker --version 1", "422", "validation-failed", `"rule":"revision-not-current",`,
			[]string{"To attach the version it holds now, run it again without --version: bronzewardctl"}, []string{"--version '1'"}},
		{"the own fragment was removed", "config attach alpha dead --place worker --version 1", "422", "validation-failed", `"rule":"revision-not-current",`,
			[]string{"See the fragment: bronzewardctl fragment show '" + deadOwn + "'"}, []string{"run it again"}},
		{"another layer than its name", "config attach alpha ntp --place worker", "422", "validation-failed", `"revision":"` + frv2 + `",`,
			[]string{"Its versions: bronzewardctl fragment history '" + ntpLib + "'"}, nil},
		{"removed meanwhile", "config attach alpha ntp --place worker", "422", "validation-failed", `"rule":"library-removed",`,
			[]string{"See the fragment: bronzewardctl fragment show '" + ntpLib + "'"}, nil},
		{"a secret reference", "config attach alpha ntp --place worker", "422", "validation-failed", `"rule":"library-reference",`,
			[]string{"See the fragment: bronzewardctl fragment show '" + ntpLib + "'"}, nil},
	} {
		t.Run(x.name, func(t *testing.T) {
			a := itemAnswers(stands)
			for _, head := range []string{baseOwn, deadOwn} {
				a["GET "+fragmentsPath+"/"+head+"/revisions"] = listOf(`{"id":"` + frv1 + `","number":1}`)
			}
			a["POST "+changesPath] = changeRefusal(x.status, x.code, x.members)
			changesServer(t, 65, a, "")
			code, out, errOut := runDrift(t, strings.Fields(x.args)...)
			if code != 1 || out != "" || len(posted()) != 1 {
				t.Errorf("exit %d, stdout %q, posted %q, stderr %s", code, out, posted(), errOut)
			}
			shown := commandsBare(errOut)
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

// TestConfigAttachUnknown: the line that repeats a write pins the fragment by --from and the version by --version, and
// a repeat that leaves one out is refused before anything is read.
func TestConfigAttachUnknown(t *testing.T) {
	a := itemAnswers()
	a["POST "+changesPath] = changeRefusal("500", "internal", "")
	changesServer(t, 65, a, "")
	code, _, errOut := runDrift(t, "config", "attach", "alpha", "ntp", "--machine", "w-1")
	for _, w := range []string{"outcome unknown", "config attach '" + clusterA + "' ntp --machine 'mch_w' --from library --version '4' --idempotency-key"} {
		if code != 3 || !strings.Contains(errOut, w) {
			t.Errorf("exit %d, stderr lacks %q:\n%s", code, w, errOut)
		}
	}
	repeat := []string{"--idempotency-key", "kkkkkkkkkkkkkkkkkkkkkkkk", "--expect-epoch", "ep_BWSYNTH-1", "--expect-principal", "svc_BWSYNTH", "--place", "all"}
	for _, x := range []struct{ args, want string }{
		{"config attach " + clusterA + " ntp --from library", "a repeat of config attach gives --from and --version as the outcome-unknown block printed them"},
		{"config attach " + clusterA + " ntp --version 3", "a repeat of config attach gives --from and --version as the outcome-unknown block printed them"},
		{"config detach " + clusterA + " ntp", "a repeat of config detach gives --from as the outcome-unknown block printed it"},
		{"config detach alpha ntp --from library", "a repeat takes the cluster's ID"},
	} {
		changesServer(t, 65, itemAnswers(), setRow)
		code, _, errOut := runDrift(t, append(strings.Fields(x.args), repeat...)...)
		if code != 2 || !strings.Contains(errOut, x.want) || len(uris()) != 0 {
			t.Errorf("%s: exit %d, asked %q, stderr %s", x.args, code, uris(), errOut)
		}
	}
	// A fragment removed since the write does not keep the repeat from asking what became of it.
	removed := itemAnswers()
	removed["GET "+fragmentsPath+"/"+goneLib+"/revisions"] = listOf(`{"id":"` + frv1 + `","number":2}`)
	changesServer(t, 65, removed, setRow)
	args := append(strings.Fields("config attach "+clusterA+" gone --from library --version 2"), repeat...)
	if code, _, errOut := runDrift(t, args...); code != 0 || len(posted()) != 1 {
		t.Errorf("the repeat for a removed fragment: exit %d, sent %d, stderr %s", code, len(posted()), errOut)
	}
}

// TestChangesShowItems: a row names its fragment and version, and says whether it is the library's or the cluster's own
// where the list of fragments tells that.
func TestChangesShowItems(t *testing.T) {
	rows := []string{
		itemRow("chg_a", "all", "", "attach", baseLib, "base", "3", "1"),
		itemRow("chg_b", "controlplane", "", "attach", baseOwn, "base", "1", "2"),
		itemRow("chg_c", "worker", "", "detach", ntpLib, "ntp", "", "3"),
	}
	t.Run("the list says which", func(t *testing.T) {
		changesServer(t, 65, itemAnswers(rows...), "")
		_, out, _ := runDrift(t, "changes", "show", "alpha")
		wantIn(t, squashed(out),
			"chg_a 1 All machines - - Attaches library fragment base, version 3 ",
			"chg_b 2 Control planes - - Attaches this cluster's fragment base, version 1 ",
			"chg_c 3 Workers - - Detaches library fragment ntp ")
	})
	t.Run("the list of fragments cannot be read", func(t *testing.T) {
		a := itemAnswers(rows...)
		a["GET "+fragmentsPath] = changeRefusal("500", "internal", "")
		changesServer(t, 65, a, "")
		_, out, errOut := runDrift(t, "changes", "show", "alpha")
		wantIn(t, squashed(out), "Attaches fragment base, version 3 ", "Detaches fragment ntp ")
		if strings.Contains(errOut, "internal") {
			t.Errorf("the failed read of words is reported: %s", errOut)
		}
	})
	t.Run("a list without the fragment", func(t *testing.T) {
		a := changesAnswers(rows[0])
		a["GET "+fragmentsPath] = listOf()
		changesServer(t, 65, a, "")
		_, out, _ := runDrift(t, "changes", "show", "alpha")
		wantIn(t, squashed(out), "Attaches fragment base, version 3 ")
	})
	t.Run("no row names a fragment", func(t *testing.T) {
		changesServer(t, 65, changesAnswers(setRow), "")
		runDrift(t, "changes", "show", "alpha")
		if slices.ContainsFunc(uris(), func(u string) bool { return strings.Contains(u, "/fragments") }) {
			t.Errorf("asked %q", uris())
		}
	})
	t.Run("undo names the row", func(t *testing.T) {
		a := itemAnswers(rows...)
		a["DELETE "+changesPath+"/chg_a"] = "204 "
		changesServer(t, 65, a, "")
		code, out, errOut := runDrift(t, "changes", "undo", "alpha", "chg_a", "--base", "1")
		if want := `Undone: the change "Attaches library fragment base, version 3", All machines.` + "\n"; code != 0 || out != want {
			t.Errorf("exit %d, %q, %q; want %q", code, out, errOut, want)
		}
	})
}

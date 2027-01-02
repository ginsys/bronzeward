package main

import (
	"strings"
	"testing"
)

// config attach --profile and config detach --profile (ginsys/bronzeward#1731), against a server that answers as given.

const (
	profilesPath = "/api/v1/profiles"
	webLib       = "prf_wwwwwwwwwwwwwwwwwwwwwwwwww"
	dbLib        = "prf_dddddddddddddddddddddddddd"
	webOwn       = "prf_oooooooooooooooooooooooooo"
	dbOwn        = "prf_eeeeeeeeeeeeeeeeeeeeeeeeee"
	goneProfile  = "prf_gggggggggggggggggggggggggg" // removed
	web2         = "prv_w2"
	web3         = "prv_w3"
	dnsRevision  = "frv_dns"
)

// profileAnswers is itemAnswers with the library's web and db, a cluster's own db, a removed name, and what web pins.
func profileAnswers() map[string]string {
	a := itemAnswers()
	head := func(id, cluster, name, revision, number string) string {
		q := func(s string) string {
			if s == "" {
				return "null"
			}
			return `"` + s + `"`
		}
		if number == "" {
			number = "null"
		}
		return `{"id":"` + id + `","cluster":` + q(cluster) + `,"name":"` + name + `","revision":` + q(revision) + `,"revisionNumber":` + number + `}`
	}
	a["GET "+profilesPath] = listOf(head(webLib, "", "web", web3, "3"), head(dbLib, "", "db", "prv_d1", "1"),
		head(dbOwn, clusterA, "db", "prv_e1", "1"), head(goneProfile, "", "gone", "", ""))
	a["GET "+profilesPath+"/"+webLib+"/revisions"] = listOf(`{"id":"`+web2+`","number":2}`, `{"id":"`+web3+`","number":3}`)
	a["GET /api/v1/profile-revisions/"+web3] = `{"id":"` + web3 + `","fragments":["` + frv2 + `","` + dnsRevision + `"]}`
	a["GET /api/v1/profile-revisions/"+web2] = `{"id":"` + web2 + `","fragments":["` + frv2 + `"]}`
	a["GET /api/v1/fragment-revisions/"+frv2] = `{"id":"` + frv2 + `","name":"ntp","number":4}`
	a["GET /api/v1/fragment-revisions/"+dnsRevision] = `{"id":"` + dnsRevision + `","name":"dns","number":1}`
	return a
}

func profileRow(act, id, name, number, revision string) string {
	row := `{"id":"chg_a","place":"worker","act":"` + act + `","profile":"` + id + `","itemName":"` + name +
		`","author":"svc_BWSYNTH","at":"2026-12-30T05:00:00Z","revision":7`
	if number != "" {
		row += `,"itemRevision":"` + revision + `","itemRevisionNumber":` + number
	}
	return row + "}"
}

const (
	goesWeb     = "Every other version of web goes from each of these machines, wherever it stood.\n"
	detachesWeb = "Detaches library profile web at the workers.\nIt goes from each of these machines, wherever it stood, with the fragments that only it brings.\n"
)

// waits is what stands below an answer of which nothing is said to stay, last is the machine that the command names.
func waits(machine string) string {
	return "It waits; no machine gets it yet.\nUndo it: bronzewardctl changes undo '" + clusterA + "' 'chg_a' --base 7\n" +
		"See what one machine would get: bronzewardctl changes show '" + clusterA + "' --machine " + machine + "\n"
}

// someStays is the same for an answer that takes fragments away: what can stay, and the comparison that says it.
func someStays(machine string) string {
	return "It waits; no machine gets it yet.\nUndo it: bronzewardctl changes undo '" + clusterA + "' 'chg_a' --base 7\n" +
		"A fragment that is also attached by itself, or that another profile brings, stays.\n" +
		"What one machine would get: bronzewardctl changes show '" + clusterA + "' --machine " + machine + "\n"
}

// broughtStays is the same for a detach of a fragment: a profile can still bring a version of it.
func broughtStays(machine string) string {
	return strings.Replace(someStays(machine), "A fragment that is also attached by itself, or that another profile brings, stays.",
		"A version that a profile brings stays.", 1)
}

// TestConfigProfile: the answers, and that wording them reads neither what stands nor what waits.
func TestConfigProfile(t *testing.T) {
	attached := profileRow("attach", webLib, "web", "3", web3)
	detached := profileRow("detach", webLib, "web", "", "")
	fragment := itemRow("chg_a", "worker", "", "detach", ntpLib, "ntp", "", "7")
	for _, x := range []struct{ name, args, row, body, want string }{
		{"attach", "config attach alpha --profile web --place worker", attached,
			`{"act":"attach","place":"worker","profile":"` + webLib + `","revision":"` + web3 + `"}`,
			"Attaches library profile web, version 3, at the workers.\nIt brings ntp version 4 and dns version 1.\n" + goesWeb + someStays("<machine>")},
		{"attach by version number", "config attach alpha --profile web --place worker --version 2", profileRow("attach", webLib, "web", "2", web2),
			`{"act":"attach","place":"worker","profile":"` + webLib + `","revision":"` + web2 + `"}`,
			"Attaches library profile web, version 2, at the workers.\nIt brings ntp version 4.\n" + goesWeb + someStays("<machine>")},
		{"detach", "config detach alpha --profile web --place worker", detached, `{"act":"detach","place":"worker","profile":"` + webLib + `"}`,
			detachesWeb + someStays("<machine>")},
		{"detach at a machine", "config detach alpha --profile web --machine mch_w", detached, "",
			"Detaches library profile web at machine mch_w.\nIt goes from this machine, wherever it stood, with the fragments that only it brings.\n" + someStays("'mch_w'")},
		{"detach a fragment", "config detach alpha ntp --place worker", fragment, "",
			"Detaches library fragment ntp at the workers.\nIt goes from each of these machines, wherever it stood.\n" + broughtStays("<machine>")},
	} {
		t.Run(x.name, func(t *testing.T) {
			changesServer(t, 69, profileAnswers(), x.row)
			code, out, errOut := runDrift(t, strings.Fields(x.args)...)
			if got := posted(); len(got) != 1 || x.body != "" && got[0] != x.body {
				t.Errorf("sent %q; want %s", got, x.body)
			}
			if code != 0 || commandsBare(out) != x.want {
				t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, errOut, commandsBare(out), x.want)
			}
			for _, u := range uris() {
				if strings.Contains(u, "/configuration") || strings.HasPrefix(u, "GET /api/v1/clusters/"+clusterA+"/changes") {
					t.Errorf("read %q", u)
				}
			}
		})
	}
}

// TestConfigProfileMany: a profile of many fragments names ten of them and says where the rest are. Where a pin cannot
// be read, the command says how to see what the version brings.
func TestConfigProfileMany(t *testing.T) {
	var pins, names []string
	a := profileAnswers()
	for _, n := range strings.Split("a b c d e f g h i j k l", " ") {
		pins = append(pins, `"frv_`+n+`"`)
		a["GET /api/v1/fragment-revisions/frv_"+n] = `{"id":"frv_` + n + `","name":"` + n + `","number":1}`
		names = append(names, n+" version 1")
	}
	a["GET /api/v1/profile-revisions/"+web3] = `{"id":"` + web3 + `","fragments":[` + strings.Join(pins, ",") + `]}`
	for _, x := range []struct{ name, unread, want string }{
		{"twelve", "", "It brings " + strings.Join(names[:10], ", ") + " and 2 more.\nAll of them: bronzewardctl profile show '" + web3 + "'\n"},
		{"a pin cannot be read", "GET /api/v1/fragment-revisions/frv_c", "What it brings: bronzewardctl profile show '" + web3 + "'\n"},
	} {
		t.Run(x.name, func(t *testing.T) {
			if x.unread != "" {
				a[x.unread] = changeRefusal("500", "internal", "")
			}
			changesServer(t, 69, a, profileRow("attach", webLib, "web", "3", web3))
			code, out, errOut := runDrift(t, "config", "attach", "alpha", "--profile", "web", "--place", "worker")
			if code != 0 || !strings.Contains(commandsBare(out), x.want) {
				t.Errorf("exit %d, %q, stdout:\n%s\nwant %q", code, errOut, commandsBare(out), x.want)
			}
		})
	}
}

// TestConfigProfileStructured: -o json prints the server's answer alone, so nothing is read after the write.
func TestConfigProfileStructured(t *testing.T) {
	changesServer(t, 69, profileAnswers(), profileRow("attach", webLib, "web", "3", web3))
	code, _, errOut := runDrift(t, "config", "attach", "alpha", "--profile", "web", "--place", "worker", "-o", "json")
	if got := uris(); code != 0 || len(posted()) != 1 || !strings.HasPrefix(got[len(got)-1], "POST ") {
		t.Errorf("exit %d, stderr %q, requests %q", code, errOut, got)
	}
}

func TestConfigProfileNotSent(t *testing.T) {
	for _, x := range []struct {
		args, want string
		revision   int
	}{
		{"config attach alpha --profile db --place worker", "This cluster and the library both have a profile named db. Add --from cluster or --from library; nothing was sent", 69},
		{"config detach alpha --profile db --place worker", "This cluster and the library both have a profile named db. Add --from cluster or --from library; nothing was sent", 69},
		{"config attach alpha --profile nope --place all", "no profile named nope in this cluster or in the library; nothing was sent\nThe library's: bronzewardctl profile list", 69},
		{"config attach alpha --profile web --place all --from cluster", "this cluster has no profile of its own named web; nothing was sent", 69},
		{"config attach alpha --profile gone --place all", "library profile gone was removed and holds no version to attach; nothing was sent\nIts versions: bronzewardctl profile history '" + goneProfile + "'", 69},
		{"config attach alpha --profile web --place all --version 9", "library profile web has no version 9; nothing was sent\nIts versions: bronzewardctl profile history '" + webLib + "'", 69},
		{"config attach alpha ntp --profile web --place all", "config attach takes a cluster and a fragment, or a cluster and --profile, got 2 argument(s); nothing was sent", 69},
		{"config attach alpha --profile web --place all", "the server serves API revision 68; attaching a profile needs revision 69 or later; nothing was sent", 68},
		{"config detach alpha --profile web --place all", "the server serves API revision 68; detaching a profile needs revision 69 or later; nothing was sent", 68},
	} {
		changesServer(t, x.revision, profileAnswers(), setRow)
		code, out, errOut := runDrift(t, strings.Fields(x.args)...)
		if code != 2 || out != "" || !strings.Contains(commandsBare(errOut), x.want) || len(posted()) != 0 {
			t.Errorf("%s: exit %d, stdout %q, posted %q, stderr:\n%s\nwant %q", x.args, code, out, posted(), errOut, x.want)
		}
	}
}

func TestConfigProfileRefused(t *testing.T) {
	brings := `"rule":"comes-with-profile","profile":{"id":"` + webLib + `","name":"web"},`
	for _, x := range []struct {
		name, args, members string
		want, not           []string
	}{
		{"a profile brings the fragment", "config attach alpha ntp --place worker", brings,
			[]string{"web brings it. Attach a newer web or detach it.\nWhere the version it holds now brings no other one, attach that: bronzewardctl config attach '" + clusterA +
				"' --profile 'web' --from library --place worker\nDetach it: bronzewardctl config detach '" + clusterA + "' --profile 'web' --from library --place worker"},
			[]string{"not built"}},
		{"a removed profile brings it", "config attach alpha ntp --place worker",
			`"rule":"comes-with-profile","profile":{"id":"` + goneProfile + `","name":"gone"},`,
			[]string{"Detach it: bronzewardctl config detach '" + clusterA + "' --profile 'gone' --from library --place worker"},
			[]string{"config attach"}},
		{"an old version of an own pin", "config attach alpha --profile web --place worker", `"rule":"revision-not-current",`,
			[]string{"See the profile: bronzewardctl profile show '" + webLib + "'"}, []string{"run it again", "fragment show"}},
		{"removed meanwhile", "config attach alpha --profile web --place worker", `"rule":"library-removed",`,
			[]string{"See the profile: bronzewardctl profile show '" + webLib + "'"}, nil},
	} {
		t.Run(x.name, func(t *testing.T) {
			a := profileAnswers()
			a["POST "+changesPath] = changeRefusal("409", "conflict", x.members)
			changesServer(t, 69, a, "")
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

// TestConfigProfileUnknown: the line that repeats a write pins the profile by --from and the version by --version.
func TestConfigProfileUnknown(t *testing.T) {
	a := profileAnswers()
	a["POST "+changesPath] = changeRefusal("500", "internal", "")
	changesServer(t, 69, a, "")
	code, _, errOut := runDrift(t, "config", "attach", "alpha", "--profile", "web", "--place", "worker")
	for _, w := range []string{"outcome unknown", "--profile web", "--from library --version '3'"} {
		if code != 3 || !strings.Contains(errOut, w) {
			t.Errorf("exit %d, stderr lacks %q:\n%s", code, w, errOut)
		}
	}
	changesServer(t, 69, profileAnswers(), profileRow("attach", webLib, "web", "3", web3))
	code, out, errOut := runDrift(t, "config", "attach", clusterA, "--profile", "web", "--from", "library", "--version", "3", "--place", "worker",
		"--idempotency-key", "kkkkkkkkkkkkkkkkkkkkkkkk", "--expect-epoch", "ep_BWSYNTH-1", "--expect-principal", "svc_BWSYNTH")
	if code != 0 || len(posted()) != 1 || !strings.HasSuffix(commandsBare(out), someStays("<machine>")) {
		t.Errorf("the repeat: exit %d, sent %d, stderr %s, stdout:\n%s", code, len(posted()), errOut, out)
	}
}

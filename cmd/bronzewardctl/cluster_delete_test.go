package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// cluster delete (persistence-api.md §3.6): it shows what the preview answers and sends the deletion
// only on a y, with nothing typed back; a refusal of the server is shown with its named resource.

const (
	deleteCluster = "cl_bwsynthaaaaaaaaaaaaaaaaaaa"
	deleteRoute   = "POST /api/v1/clusters/cl_bwsynthaaaaaaaaaaaaaaaaaaa/deletions"
	deleteGenPath = "secret/data/gen/cl_bwsynthaaaaaaaaaaaaaaaaaaa/"
	deleteCAPath  = "secret/data/access/talos-ca/cl_bwsynthaaaaaaaaaaaaaaaaaaa"
)

// deletePreview is the preview the fake server answers: a machine, three kinds of record, one refusal
// and one warning.
const deletePreview = `{"cluster":"cl_bwsynthaaaaaaaaaaaaaaaaaaa","name":"orchard","endpoint":"https://k.example:6443","talosClusterId":"BWSYNTH-tcid",` +
	`"machines":[{"id":"mch_BWSYNTH","name":"ash"}],"records":[{"kind":"fragment-revision","count":4},{"kind":"machine","count":1},{"kind":"cluster","count":1}],` +
	`"left":["` + deleteGenPath + `","` + deleteCAPath + `"],"stays":["shared-library","acts"],` +
	`"refusals":[{"kind":"operation","id":"op_BWSYNTH","machine":"mch_BWSYNTH"}],"warnings":[{"kind":"frozen-machine","machine":"mch_BWSYNTH"}]}`

const deleteRecord = `{"id":"cdl_BWSYNTH","cluster":"cl_bwsynthaaaaaaaaaaaaaaaaaaa","name":"orchard","endpoint":"https://k.example:6443","talosClusterId":"BWSYNTH-tcid",` +
	`"machines":[{"id":"mch_BWSYNTH","name":"ash"}],"records":[{"kind":"fragment-revision","count":4},{"kind":"machine","count":1},{"kind":"cluster","count":1}],` +
	`"left":["` + deleteGenPath + `","` + deleteCAPath + `"],"by":"idn_BWSYNTH","role":"admin","epoch":"ep_BWSYNTH","at":"2026-12-16T15:00:00Z"}`

func deleteAnswers() map[string]string {
	return map[string]string{
		"GET /api/v1/clusters/cl_bwsynthaaaaaaaaaaaaaaaaaaa":          `{"id":"cl_bwsynthaaaaaaaaaaaaaaaaaaa","name":"orchard","endpoint":"https://k.example:6443","contract":"v1.14","talosClusterId":"BWSYNTH-tcid"}`,
		"GET /api/v1/clusters/cl_bwsynthaaaaaaaaaaaaaaaaaaa/deletion": deletePreview,
	}
}

func sentTimes(seen []string, route string) int {
	n := 0
	for _, s := range seen {
		if s == route {
			n++
		}
	}
	return n
}

// The preview is shown, and the deletion is sent only on y or yes: --no-input, an empty answer, n and
// anything else, the name of the cluster included, exit 2 and send nothing. Y and YES send exactly one.
func TestClusterDeleteAsksFirst(t *testing.T) {
	args := []string{"cluster", "delete", deleteCluster}
	seen := recoveryServer(t, deleteAnswers(), deleteRecord)
	var out, errb bytes.Buffer
	if code := run(append(slices.Clone(args), "--no-input"), &out, &errb); code != 2 || len(seen()) != 0 || !strings.Contains(errb.String(), "asks for your y") {
		t.Errorf("--no-input: exit %d, sent %v; want 2, nothing and the reason\n%s", code, seen(), errb.String())
	}
	for _, answer := range []string{"", "\n", "n\n", "no\n", "orchard\n", "yy\n"} {
		errb.Reset()
		withStdin(t, answer, func() {
			if code := run(args, &out, &errb); code != 2 || sentTimes(seen(), deleteRoute) != 0 || out.Len() != 0 {
				t.Errorf("answered %q: exit %d, sent %v, stdout %q; want 2 and no write\n%s", answer, code, seen(), out.String(), errb.String())
			}
		})
	}
	// What the person reads before the question.
	for _, want := range []string{"orchard", "ash", "fragment revision", "4", "the shared library, whole", "every act, unchanged",
		deleteGenPath, deleteCAPath, "can still sign an administrator's certificate", "an operation is committed, sending or verifying: op_BWSYNTH",
		"a machine is frozen", "Delete cluster orchard and its records? [y/N]", "nothing was sent"} {
		if !strings.Contains(errb.String(), want) {
			t.Errorf("the preview does not show %q:\n%s", want, errb.String())
		}
	}
	for _, answer := range []string{"y\n", "YES\n"} {
		before := sentTimes(seen(), deleteRoute)
		out.Reset()
		errb.Reset()
		withStdin(t, answer, func() {
			if code := run(args, &out, &errb); code != 0 || sentTimes(seen(), deleteRoute) != before+1 {
				t.Errorf("answered %q: exit %d, sent %v\n%s", answer, code, seen(), errb.String())
			}
		})
		for _, want := range []string{"Cluster orchard (cl_bwsynthaaaaaaaaaaaaaaaaaaa) deleted, with 6 records.", "cdl_BWSYNTH", deleteGenPath, deleteCAPath, "connected again"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("answered %q: the result does not show %q:\n%s", answer, want, out.String())
			}
		}
	}
}

// A refusal of the server is shown as it came, with the resource it names, and nothing else is sent.
func TestClusterDeleteShowsTheNamedResource(t *testing.T) {
	// The refusal names an operation the preview did not, so that only the refusal can have printed it.
	answers := deleteAnswers()
	answers[deleteRoute] = "409 " + problemHead + `conflict","title":"Conflict","status":409,` +
		`"detail":"an operation is committed, sending or verifying: op_REFUSED","operation":"op_REFUSED"` + problemTail
	seen := recoveryServer(t, answers, "")
	var out, errb bytes.Buffer
	withStdin(t, "y\n", func() {
		if code := run([]string{"cluster", "delete", deleteCluster}, &out, &errb); code == 0 || out.Len() != 0 {
			t.Errorf("exit %d, stdout %q; want a failure and no result", code, out.String())
		}
	})
	asked := strings.Index(errb.String(), "Delete cluster orchard and its records? [y/N]")
	if at := strings.Index(errb.String(), "op_REFUSED"); asked < 0 || at < asked || !strings.Contains(errb.String(), "409") {
		t.Errorf("the refusal and the resource it names are not shown after the question:\n%s", errb.String())
	}
	if n := sentTimes(seen(), deleteRoute); n != 1 {
		t.Errorf("sent %d deletions after one y", n)
	}
}

// A repeat after an unknown outcome takes the identifier and asks as a first send does. Where the preview is a
// 404 (the cluster may be gone, or the server may lack the route) it says so and still asks: nothing is sent on
// n, on empty input or on end of input, and on y exactly one request goes, which replays a stored record where
// there is one.
func TestClusterDeleteRepeat(t *testing.T) {
	repeat := []string{"cluster", "delete", deleteCluster, "--idempotency-key", "BWSYNTH-aaaaaaaaaaaaaaa", "--expect-epoch", "ep_BWSYNTH-1", "--expect-principal", "svc_BWSYNTH"}
	gone := deleteAnswers()
	gone["GET /api/v1/clusters/cl_bwsynthaaaaaaaaaaaaaaaaaaa/deletion"] = "404 " + problemHead + `not-found","title":"Not found","status":404` + problemTail
	for _, answer := range []string{"", "\n", "n\n", "no\n"} {
		seen := recoveryServer(t, gone, deleteRecord)
		var out, errb bytes.Buffer
		withStdin(t, answer, func() {
			if code := run(repeat, &out, &errb); code != 2 || sentTimes(seen(), deleteRoute) != 0 || out.Len() != 0 {
				t.Errorf("stdin %q: exit %d, sent %v\n%s%s", answer, code, seen(), out.String(), errb.String())
			}
		})
		if !strings.Contains(errb.String(), "Repeat the deletion of cluster cl_bwsynthaaaaaaaaaaaaaaaaaaa? [y/N]") || !strings.Contains(errb.String(), "may be deleted already") {
			t.Errorf("stdin %q: the repeat did not say why it asks, or did not ask:\n%s", answer, errb.String())
		}
	}
	seen := recoveryServer(t, gone, deleteRecord)
	var out, errb bytes.Buffer
	withStdin(t, "y\n", func() {
		if code := run(repeat, &out, &errb); code != 0 || sentTimes(seen(), deleteRoute) != 1 || !strings.Contains(out.String(), "cdl_BWSYNTH") {
			t.Errorf("y: exit %d, sent %v\n%s%s", code, seen(), out.String(), errb.String())
		}
	})
	// Control: the cluster is still there, so the repeat asks, and n sends nothing.
	seen = recoveryServer(t, deleteAnswers(), deleteRecord)
	out.Reset()
	errb.Reset()
	withStdin(t, "n\n", func() {
		if code := run(repeat, &out, &errb); code != 2 || sentTimes(seen(), deleteRoute) != 0 || !strings.Contains(errb.String(), "[y/N]") {
			t.Errorf("control: exit %d, sent %v\n%s", code, seen(), errb.String())
		}
	})
}

// The server's refusal of a role is printed as it comes: the client decides nothing.
func TestClusterDeleteShowsTheServersRoleRefusal(t *testing.T) {
	answers := deleteAnswers()
	answers["GET /api/v1/clusters/cl_bwsynthaaaaaaaaaaaaaaaaaaa/deletion"] = "403 " + problemHead + `forbidden","title":"Forbidden","status":403,"roles":["admin"]` + problemTail
	seen := recoveryServer(t, answers, "")
	var out, errb bytes.Buffer
	withStdin(t, "y\n", func() {
		if code := run([]string{"cluster", "delete", deleteCluster}, &out, &errb); code == 0 || out.Len() != 0 {
			t.Errorf("exit %d, stdout %q; want a failure and no result", code, out.String())
		}
	})
	if !strings.Contains(errb.String(), "Needs one of the roles [admin].") || sentTimes(seen(), deleteRoute) != 0 {
		t.Errorf("sent %v; stderr:\n%s", seen(), errb.String())
	}
}

// A cluster is named by its identifier or by a name exactly one cluster holds; a name no cluster holds
// sends nothing.
func TestClusterDeleteTakesANameOrAnIdentifier(t *testing.T) {
	answers := deleteAnswers()
	answers["GET /api/v1/clusters"] = `{"items":[{"id":"cl_bwsynthaaaaaaaaaaaaaaaaaaa","name":"orchard","endpoint":"https://k.example:6443","contract":"v1.14","talosClusterId":"BWSYNTH-tcid"}]}`
	seen := recoveryServer(t, answers, deleteRecord)
	var out, errb bytes.Buffer
	withStdin(t, "y\n", func() {
		if code := run([]string{"cluster", "delete", "orchard"}, &out, &errb); code != 0 || sentTimes(seen(), deleteRoute) != 1 {
			t.Errorf("by name: exit %d, sent %v\n%s", code, seen(), errb.String())
		}
	})
	errb.Reset()
	withStdin(t, "y\n", func() {
		if code := run([]string{"cluster", "delete", "nowhere"}, &out, &errb); code == 0 || sentTimes(seen(), deleteRoute) != 1 || !strings.Contains(errb.String(), "no cluster is named nowhere") {
			t.Errorf("an unknown name: exit %d, sent %v\n%s", code, seen(), errb.String())
		}
	})
}

// The leaf is in help, with its roles and its person line.
func TestClusterDeleteIsInHelp(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"help", "cluster", "delete"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d\n%s", code, errb.String())
	}
	for _, want := range []string{"usage: bronzewardctl cluster delete <cluster>", "admin", "[y/N]", "there is no --yes"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help cluster delete lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	if code := run([]string{"help", "cluster"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "cluster delete") {
		t.Errorf("help cluster: exit %d\n%s", code, out.String())
	}
}

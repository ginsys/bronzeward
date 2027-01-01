package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/provider"
)

// badDomain is a fragment every Talos library refuses at validation. A configuration only a newer
// library refuses needs that library.
const badDomain = "cluster:\n  network:\n    dnsDomain: not a domain\n"

// checkLibrary runs the check where the database refuses every write and the provider fake fails the
// test on one, and holds its output and its log to showing no secret.
func (b *buildEnv) checkLibrary() (LibraryCheck, string) {
	b.t.Helper()
	held := b.held
	held.onEncrypt = func([]byte) { b.t.Error("the check wrote to the provider") }
	var out, logged strings.Builder
	var n LibraryCheck
	var err error
	b.readOnly(func() {
		n, err = CheckLibrary(b.t.Context(), b.db, &Publishers{Meta: held, Compiler: held}, &out,
			func(format string, args ...any) { fmt.Fprintf(&logged, format+"\n", args...) })
	})
	b.noSecretIn(fmt.Sprint(out.String(), logged.String(), err))
	if err != nil {
		b.t.Fatalf("CheckLibrary: %v", err)
	}
	if want := fmt.Sprintf("\n%d checked, %d refused, %d not checked, %d to know before the update\n",
		n.Checked, n.Refused, n.NotChecked, n.Noted); !strings.HasSuffix(out.String(), want) {
		b.t.Fatalf("the output does not end with %q:\n%s", want, out.String())
	}
	return n, out.String()
}

// readOnly runs f while every new session of b's database refuses a write.
func (b *buildEnv) readOnly(f func()) {
	b.t.Helper()
	conn, err := b.db.Conn(b.t.Context()) // it stays able to write, to end this again
	if err != nil {
		b.t.Fatal(err)
	}
	defer conn.Close()
	set := func(q string) {
		if _, err := conn.ExecContext(b.t.Context(), `DO $$ BEGIN EXECUTE format('ALTER DATABASE %I `+q+`', current_database()); END $$`); err != nil {
			b.t.Fatal(err)
		}
		b.db.SetMaxIdleConns(0) // ends the sessions opened before
		b.db.SetMaxIdleConns(2)
	}
	set("SET default_transaction_read_only = on")
	defer set("RESET default_transaction_read_only")
	if _, err := b.db.ExecContext(b.t.Context(), `UPDATE cluster SET name = name`); err == nil || !strings.Contains(err.Error(), "read-only") {
		b.t.Fatalf("a write while the database is read-only: %v", err)
	}
	f()
}

// lineWith is the one line of text that holds every one of parts.
func lineWith(t *testing.T, text string, parts ...string) string {
	t.Helper()
	var found []string
lines:
	for _, l := range strings.Split(text, "\n") {
		for _, p := range parts {
			if !strings.Contains(l, p) {
				continue lines
			}
		}
		found = append(found, l)
	}
	if len(found) != 1 {
		t.Fatalf("%d lines hold %q, want 1:\n%s", len(found), parts, text)
	}
	return found[0]
}

// A machine is checked as it stands, on the import base a publication takes with no entry for it, and after
// each open draft; with nothing applied only the draft holds a configuration.
func TestCheckLibraryStates(t *testing.T) {
	b := newBuildEnv(t)
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 1, Noted: 1}) {
		t.Fatalf("%+v before a release, want the draft's one:\n%s", n, out)
	}
	lineWith(t, out, "1 machine(s) have no applied configuration")

	u, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
	}
	b.unit = u
	b.nextDraft()
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 3, Noted: 1}) {
		t.Fatalf("%+v, want the cluster's and the open draft's:\n%s", n, out)
	}
	if strings.Contains(out, "no applied configuration") || !strings.Contains(out, "\nnot covered: a machine changed outside Bronzeward") {
		t.Fatalf("output:\n%s", out)
	}
}

// A published split that nothing applied is what the next publication compiles on, so the cluster as it
// stands is judged on the split's thinner configuration (persistence-api.md §3.2). The control is the same
// machine once its newest release is no longer on the split.
func TestCheckLibraryUnappliedSplit(t *testing.T) {
	s := newSplitEnv(t)
	_, thinned := s.split()
	asItStands := func() string {
		t.Helper()
		sn, ref, err := s.a.readSnapshot(t.Context(), publishJob{cluster: s.cluster}) // checkState's, with no draft
		if ref != nil || err != nil || len(sn.machines) != 1 {
			t.Fatalf("%d machines, %v %v", len(sn.machines), ref, err)
		}
		return sn.machines[0].importBase
	}
	if got := asItStands(); got != thinned {
		t.Fatalf("the import base is %s, want the split's %s", got, thinned)
	}
	if n, out := s.checkLibrary(); n != (LibraryCheck{Checked: 3}) {
		t.Fatalf("%+v, want the split's configuration and the adopted import:\n%s", n, out)
	}
	s.state("desired", s.first)
	if got := asItStands(); got != s.root {
		t.Fatalf("control: the import base is %s, want the adopted %s", got, s.root)
	}
}

// adoptedOn is a machine adopted on the import text, its first release composed with the fragment network.
func adoptedOn(t *testing.T, text, network string) *buildEnv {
	t.Helper()
	b := newBuildEnv(t)
	b.ibr = b.importBase(b.machine, text)
	b.fragment("network", "site", network)
	b.adopted(b.published())
	return b
}

// labelled is a configuration whose machine section, which holds the join token, sets one node label. The
// library refuses a label in it beside the document of its own that the generated configuration has.
func labelled(t *testing.T, value string) string {
	t.Helper()
	docs := slices.DeleteFunc(strings.Split(generatedConfig(t, "1.37.1"), "---\n"), func(d string) bool {
		return strings.Contains(d, "kind: KubeNodeConfig\n")
	})
	text := strings.Join(docs, "---\n")
	with := strings.Replace(text, "\nmachine:\n", "\nmachine:\n    nodeLabels:\n        role: "+value+"\n", 1)
	if with == text || !strings.Contains(with, "\n    token: ") {
		t.Fatal("the generated configuration has no machine section with a token")
	}
	return with
}

// labelFragment sets the same label and holds a secret of its own.
func labelFragment(value string) string {
	return buildFragment("  nodeLabels:\n    role: " + value + "\n")
}

const badLabel, otherBadLabel = "not a label!", "neither is this!" // every Talos library refuses them

// An adopted machine runs what it was imported with until an apply, so that is judged on its own: a
// fragment that replaces the refused value hides it from the publication's own configuration. An open draft
// adds no second line of it, and after an apply it is no longer judged.
func TestCheckLibraryAdoptedImport(t *testing.T) {
	b := adoptedOn(t, labelled(t, badLabel), labelFragment("edge"))
	n, out := b.checkLibrary() // it holds the output, the log and the error to no secret of the import
	if n != (LibraryCheck{Checked: 3, Refused: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", b.cluster, "as it stands, machine "+b.machine, ", as imported: ", `"rule":"invalid"`, badLabel)

	b.draft = b.secondDraft("k-draft-adopted-0123456")
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 4, Refused: 1, Noted: 1}) {
		t.Fatalf("%+v with an open draft:\n%s", n, out)
	}

	mustExec(t, b.db, `UPDATE machine_state SET applied_source = 'operation' WHERE machine = $1`, b.machine)
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 3, Noted: 1}) {
		t.Fatalf("control: %+v after an apply:\n%s", n, out)
	}
}

// The import is judged also where the publication's configuration is refused.
func TestCheckLibraryAdoptedImportBesideARefusal(t *testing.T) {
	b := adoptedOn(t, labelled(t, badLabel), labelFragment("edge"))
	b.draft = b.secondDraft("k-draft-adopted-0123456")
	frv := b.fragment("network", "site", labelFragment(otherBadLabel))
	mustExec(t, b.db, `DELETE FROM draft_source_entry WHERE draft = $1`, b.draft)
	mustExec(t, b.db, `UPDATE draft SET state = 'discarded' WHERE id = $1`, b.draft)
	mustExec(t, b.db, `UPDATE fragment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE cluster = $1 AND name = 'network'`, b.cluster, frv)
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 3, Refused: 2}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "machine "+b.machine, otherBadLabel)
	lineWith(t, out, "refused: ", "machine "+b.machine, ", as imported: ", badLabel)
}

// Where a secret of one of a machine's inputs cannot be read, its line says that the import was not judged
// either; once the secret can be read, the import's refusal shows.
func TestCheckLibraryAdoptedImportNotChecked(t *testing.T) {
	b := adoptedOn(t, labelled(t, badLabel), labelFragment("edge"))
	var gen string
	if err := b.db.QueryRow(`SELECT f.generation FROM fragment_reference f JOIN fragment h ON h.head_revision_id = f.revision
		WHERE h.cluster = $1 AND h.name = 'network'`, b.cluster).Scan(&gen); err != nil {
		t.Fatal(err)
	}
	value := b.held.values[gen]
	delete(b.held.values, gen)
	n, out := b.checkLibrary()
	if n != (LibraryCheck{NotChecked: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "not checked: ", "machine "+b.machine, ", also as imported: ")

	b.held.values[gen] = value
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 3, Refused: 1}) {
		t.Fatalf("%+v once the secret can be read:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "machine "+b.machine, ", as imported: ", badLabel)
}

// What a machine was imported with is the import base of its Applied release, whatever release is newest.
func TestCheckLibraryAdoptedImportOfTheAppliedRelease(t *testing.T) {
	b := adoptedOn(t, labelled(t, badLabel), labelFragment("edge"))
	good := b.republish("k-draft-imported-012345", func() { b.importBase(b.machine, labelled(t, "worker")) })
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 3, Refused: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	mustExec(t, b.db, `UPDATE machine_state SET applied_release = $2 WHERE machine = $1`, b.machine, good)
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 3}) {
		t.Fatalf("control: %+v with the newest release adopted:\n%s", n, out)
	}
}

// With a published split that nothing applied, the import judged is the adopted one and the publication's
// configuration is the split's: here the split alone took the refused label out, with no fragment for it.
func TestCheckLibraryAdoptedImportOfASplit(t *testing.T) {
	b := adoptedOn(t, labelled(t, badLabel), labelFragment("edge"))
	s := &splitEnv{buildEnv: b}
	s.republish("k-draft-split-012345678", func() {
		s.thin(b.ibr, "doc[0]/machine/nodeLabels")
		s.assign()
	})
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 3, Refused: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "machine "+b.machine, ", as imported: ", badLabel)
}

// An import that the publication composes with no fragment is judged once, on a line that names both, and so
// is a cause that holds for both.
func TestCheckLibraryAdoptedImportComposedAlone(t *testing.T) {
	b := adoptedOn(t, labelled(t, badLabel), labelFragment("edge"))
	mustExec(t, b.db, `UPDATE assignment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE machine = $1`,
		b.machine, b.assignmentRevision(b.machine, "cluster"))
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 2, Refused: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "machine "+b.machine, ", also as imported: ", badLabel)

	mustExec(t, b.db, `UPDATE cluster SET contract = 'v1.12' WHERE id = $1`, b.cluster)
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 2, Refused: 1}) {
		t.Fatalf("%+v on a contract the library lacks:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "machine "+b.machine, ", also as imported: ", `"rule":"contract"`)
	mustExec(t, b.db, `UPDATE cluster SET contract = 'v1.14' WHERE id = $1`, b.cluster)

	var gen string
	if err := b.db.QueryRow(`SELECT min(generation) FROM import_base_reference WHERE revision = $1`, b.ibr).Scan(&gen); err != nil {
		t.Fatal(err)
	}
	delete(b.held.values, gen)
	if n, out = b.checkLibrary(); n != (LibraryCheck{NotChecked: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "not checked: ", "machine "+b.machine, ", also as imported: ")
}

// Every refused configuration is named with its cluster, state, machine and rule: the check goes on
// where a publication stops at its first refusal. The state without the bad fragment passes.
func TestCheckLibraryNamesEveryRefusal(t *testing.T) {
	b := newBuildEnv(t)
	u, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
	}
	b.unit = u
	b.nextDraft()
	b.draft = b.job.draft
	b.fragment("network", "site", badDomain)
	second := b.secondMachine("1.37.1")
	b.importBase(second, generatedConfig(t, "1.37.1")+"---\n"+"apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: not a hostname\n")
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 4, Refused: 2, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", b.cluster, "draft "+b.draft, "machine "+b.machine, `"rule":"invalid"`, `"not a domain" is not a valid DNS name`)
	lineWith(t, out, "refused: ", b.cluster, "draft "+b.draft, "machine "+second, `"rule":"rejected"`, "duplicate document v1alpha1/HostnameConfig")
}

// A stored import and a stored fragment that give one setting in two forms are named with both and the
// setting (ginsys/bronzeward#1705). The release published before them stands, and passes.
func TestCheckLibraryNamesTwoForms(t *testing.T) {
	b := newBuildEnv(t)
	u, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
	}
	b.unit = u
	b.nextDraft()
	b.draft = b.job.draft
	b.importBase(b.machine, generatedConfig(t, "1.37.1")+"---\napiVersion: v1alpha1\nkind: SysctlConfig\nparams: {vm.bwsynth: \"2\"}\n")
	b.fragment("network", "site", buildFragment("  sysctls:\n    vm.bwsynth: \"1\"\n"))
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 3, Refused: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "draft "+b.draft, "machine "+b.machine, `"rule":"two-forms"`,
		"doc[0]/machine/sysctls/vm.bwsynth is set in the old form by network and in the newer document by the import base (SysctlConfig)")
}

// A state the check cannot judge is named as not checked with the cause, never left out and never
// counted as checked: a provider that cannot be reached, and a draft no publication could take.
func TestCheckLibraryNotChecked(t *testing.T) {
	b := newBuildEnv(t)
	b.held.readErr = provider.ErrUnavailable
	n, out := b.checkLibrary()
	if n != (LibraryCheck{NotChecked: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "not checked: ", b.cluster, "draft "+b.draft, "the provider could not be reached", `"reference"`)

	b.held.readErr = nil
	b.entry("fragment", "network", nil) // the assignment still selects it
	if n, out = b.checkLibrary(); n != (LibraryCheck{NotChecked: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "not checked: ", "draft "+b.draft, "an assignment selects a name with no revision")

	mustExec(t, b.db, `DELETE FROM draft_entry WHERE draft = $1`, b.draft)
	if n, out = b.checkLibrary(); n != (LibraryCheck{NotChecked: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "not checked: ", "draft "+b.draft, "the assignment of a machine with no import base", b.machine)
}

// One machine's unreadable secret leaves the others judged, and a contract the library lacks refuses
// each machine of the cluster.
func TestCheckLibraryJudgesEachMachine(t *testing.T) {
	b := newBuildEnv(t)
	// The check takes the machines in id order: the unreadable one is first.
	machines := []string{b.machine, b.secondMachine("1.37.1")}
	slices.Sort(machines)
	unreadable, bad := machines[0], machines[1]
	ibr := b.importBase(unreadable, generatedConfig(t, "1.37.1"))
	b.importBase(bad, generatedConfig(t, "1.37.1")+"---\n"+"apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: not a hostname\n")
	var gen string
	if err := b.db.QueryRow(`SELECT min(generation) FROM import_base_reference WHERE revision = $1`, ibr).Scan(&gen); err != nil {
		t.Fatal(err)
	}
	value := b.held.values[gen]
	delete(b.held.values, gen)
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 1, Refused: 1, NotChecked: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "not checked: ", "machine "+unreadable)
	lineWith(t, out, "refused: ", "machine "+bad, "duplicate document")

	b.held.values[gen] = value
	mustExec(t, b.db, `UPDATE cluster SET contract = 'v1.12' WHERE id = $1`, b.cluster)
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 2, Refused: 2, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	for _, m := range machines {
		lineWith(t, out, "refused: ", "machine "+m, `"rule":"contract"`)
	}
}

// Every open draft of every cluster is checked, and machines are not compared with each other: the two
// of the first draft name different Kubernetes versions and take one node name.
func TestCheckLibraryEveryDraftOfEveryCluster(t *testing.T) {
	b := newBuildEnv(t)
	second := b.secondMachine("1.36.1")
	mustExec(t, b.db, `UPDATE machine SET name = CASE id WHEN $1 THEN 'a.x.org' ELSE 'a.y.org' END`, second)

	bad := generatedConfig(t, "1.37.1") + "---\n" + "apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: not a hostname\n"
	draft := func() {
		b.draft = id.New(id.Draft)
		mustExec(t, b.db, `INSERT INTO draft (id, cluster, title, state, revision, etag_token, created_at)
			VALUES ($1, $2, 'another', 'open', 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, b.draft, b.cluster)
	}
	draft()
	b.importBase(second, bad)
	first, refused := b.cluster, b.draft

	b.cluster = b.createCluster(b.api, b.human("h-importer"), "k-another-cluster-0123")
	other := decode[machineBody](t, b.do(b.api, machineCall(b.human("h-importer"), "k-machine-other-012345", b.cluster,
		"2d7c8e3a-4f5b-4a61-8c1d-2e3f4a5b6c7d")), http.StatusCreated).ID
	draft()
	b.importBase(other, bad)

	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 4, Refused: 2, Noted: 3}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", first, "draft "+refused, "machine "+second)
	lineWith(t, out, "refused: ", b.cluster, "draft "+b.draft, "machine "+other)
}

// Each machine is judged in its own platform mode: only container mode requires that the node forwards
// the cluster's DNS to the host.
func TestCheckLibraryPlatformMode(t *testing.T) {
	b := newBuildEnv(t) // its machine is a container
	c := machineCall(b.human("h-importer"), "k-machine-metal-012345", b.cluster, "1c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c")
	c.body = strings.Replace(c.body, `"container"`, `"metal"`, 1)
	metal := decode[machineBody](t, b.do(b.api, c), http.StatusCreated)
	if metal.Platform != "metal" {
		t.Fatalf("platform %q", metal.Platform)
	}
	text := strings.Replace(generatedConfig(t, "1.37.1"), "forwardKubeDNSToHost: true", "forwardKubeDNSToHost: false", 1)
	b.importBase(b.machine, text)
	b.importBase(metal.ID, text)
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 2, Refused: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "machine "+b.machine, `"rule":"invalid"`)
}

// A cluster with no imported machine holds nothing to check, with an open draft or without.
func TestCheckLibraryEmptyCluster(t *testing.T) {
	b := newBuildEnv(t)
	mustExec(t, b.db, `DELETE FROM draft_source_entry WHERE draft = $1`, b.draft)
	mustExec(t, b.db, `DELETE FROM draft_entry WHERE draft = $1`, b.draft)
	if n, out := b.checkLibrary(); n != (LibraryCheck{Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
}

// Every open draft is named with its title, one of a cluster where no machine has an import base too
// (persistence-api.md §3.8). A draft that is no longer open gives no line.
func TestCheckLibraryNamesOpenDrafts(t *testing.T) {
	b := newBuildEnv(t)
	empty := b.createCluster(b.api, b.human("h-importer"), "k-cluster-no-import-01234")
	draft := id.New(id.Draft)
	mustExec(t, b.db, `INSERT INTO draft (id, cluster, title, state, revision, etag_token, created_at)
		VALUES ($1, $2, 'say "when"', 'open', 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, draft, empty)
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 1, Noted: 2}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "note: ", empty, "draft "+draft+` ("say \"when\""): `, "can only be read and discarded")
	lineWith(t, out, "note: ", b.cluster, "draft "+b.draft, "can only be read and discarded")

	mustExec(t, b.db, `UPDATE draft SET state = 'discarded' WHERE id = $1`, draft)
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 1, Noted: 1}) || strings.Contains(out, draft) {
		t.Fatalf("control: %+v with the draft discarded:\n%s", n, out)
	}
}

// A save starts from the newest release, so a machine is named where that release's own texts now give
// another configuration than it holds, here after a rename. A saved fragment that no release holds
// changes nothing there.
func TestCheckLibraryNamesAChangedConfiguration(t *testing.T) {
	b := newBuildEnv(t)
	b.published()
	inOrder := func(what string) {
		t.Helper()
		if n, out := b.checkLibrary(); n != (LibraryCheck{Checked: 1}) || strings.Contains(out, "\nnote: ") {
			t.Fatalf("%s: %+v:\n%s", what, n, out)
		}
	}
	inOrder("control")
	b.savedNotPublished("k-draft-unpublished-01234", "network", "machine:\n  sysctls:\n    vm.a: \"2\"\n")
	inOrder("a saved fragment that is not published")

	mustExec(t, b.db, `UPDATE machine SET name = 'renamed' WHERE id = $1`, b.machine)
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "note: ", b.cluster, "machine "+b.machine+` ("renamed"): `, "another configuration than its newest release")

	b.secondDraft("k-draft-open-01234567890")
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 1, Noted: 2}) || strings.Count(out, "another configuration") != 1 {
		t.Fatalf("beside an open draft, one line for the release: %+v:\n%s", n, out)
	}
}

// savedNotPublished makes text the head of the named fragment, as a saved shared fragment that no
// release holds yet.
func (b *buildEnv) savedNotPublished(k, name, text string) {
	b.t.Helper()
	b.draft = b.secondDraft(k)
	frv := b.fragment(name, "site", text)
	mustExec(b.t, b.db, `DELETE FROM draft_source_entry WHERE draft = $1`, b.draft)
	mustExec(b.t, b.db, `UPDATE draft SET state = 'discarded' WHERE id = $1`, b.draft)
	mustExec(b.t, b.db, `UPDATE fragment SET head_revision_id = $3, head_revision = head_revision + 1 WHERE cluster = $1 AND name = $2`,
		b.cluster, name, frv)
}

// A newest release that cannot be composed stops a save although the next publication composes: a secret
// of it that cannot be read, and a text of it that the library refuses.
func TestCheckLibraryNewestReleaseDoesNotCompose(t *testing.T) {
	const plain = "machine:\n  sysctls:\n    vm.a: \"1\"\n"
	b := newBuildEnv(t)
	old := b.network
	b.published()
	var gen string
	if err := b.db.QueryRow(`SELECT min(generation) FROM fragment_reference WHERE revision = $1`, old).Scan(&gen); err != nil {
		t.Fatal(err)
	}
	b.savedNotPublished("k-draft-unpublished-01234", "network", plain)
	delete(b.held.values, gen)
	n, out := b.checkLibrary()
	if n != (LibraryCheck{NotChecked: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "not checked: ", "machine "+b.machine, "as its newest release composes it")

	b = newBuildEnv(t)
	b.network = b.fragment("network", "site", plain)
	old = b.network
	b.published()
	b.savedNotPublished("k-draft-unpublished-01234", "network", plain)
	overwrite(t, b, "fragment_revision", old, badDomain)
	n, out = b.checkLibrary()
	if n != (LibraryCheck{Checked: 1, Refused: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "machine "+b.machine, "as its newest release composes it",
		"publish the cluster once with the previous release's servers, with this machine in the release, and check again", "not a domain")

	// What stops the state as it stands gets that state's line alone, none for the release beside it.
	b = newBuildEnv(t)
	b.adopted(b.published())
	mustExec(t, b.db, `ALTER TABLE import_base_revision DISABLE TRIGGER USER`)
	mustExec(t, b.db, `UPDATE import_base_revision SET embedded = '[1]' WHERE id = $1`, b.ibr)
	mustExec(t, b.db, `ALTER TABLE import_base_revision ENABLE TRIGGER USER`)
	if n, out = b.checkLibrary(); n != (LibraryCheck{NotChecked: 1}) || strings.Contains(out, "newest release composes") {
		t.Fatalf("%+v:\n%s", n, out)
	}

	// A line about the import alone says nothing of the release, which still gets its own.
	b = adoptedOn(t, labelled(t, badLabel), labelFragment("edge"))
	// The release holds the fragment's head: break that revision's secret, then save a later one.
	if err := b.db.QueryRow(`SELECT min(f.generation) FROM fragment_reference f JOIN fragment h ON h.head_revision_id = f.revision
		WHERE h.cluster = $1 AND h.name = 'network'`, b.cluster).Scan(&gen); err != nil {
		t.Fatal(err)
	}
	b.savedNotPublished("k-draft-unpublished-01234", "network", labelFragment("worker"))
	delete(b.held.values, gen)
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 2, Refused: 1, NotChecked: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "machine "+b.machine, ", as imported: ", badLabel)
	lineWith(t, out, "not checked: ", "machine "+b.machine, "as its newest release composes it")
}

// A machine whose imported text cannot be read as settings, or is over a bound, is named, and the
// comparison of that machine answers not-settings for the same text.
func TestCheckLibraryNamesAnUnreadableImport(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	const line = "its imported text cannot be read as settings"
	if n, out := e.checkLibrary(); n.Noted != 0 || strings.Contains(out, line) {
		t.Fatalf("control: %+v:\n%s", n, out)
	}
	var document string
	if err := e.db.QueryRow(`SELECT document FROM import_base_revision WHERE id = $1`, e.ibr).Scan(&document); err != nil {
		t.Fatal(err)
	}
	patched := strings.Replace(document, "\nmachine:\n", "\nmachine:\n  sysctls: {$patch: replace, vm.x: \"1\"}\n", 1)
	if patched == document {
		t.Fatal("the stored import has no machine section")
	}
	for _, c := range [][2]string{{"not settings", patched}, {"over a bound", oversized()}} {
		what, text := c[0], c[1]
		overwrite(t, e.buildEnv, "import_base_revision", e.ibr, text)
		raw, b := e.compare(e.human("h-author"))
		if b.Compared == nil || *b.Compared || b.Reason != unreadText || b.Unreadable != unreadableStored {
			t.Fatalf("%s: the comparison: %.600s", what, raw)
		}
		_, out := e.checkLibrary()
		lineWith(t, out, "note: ", e.cluster, "machine "+e.machine, line)
		noneOf(t, out, overMarker)
	}
}

// An interrupted check is an error, never a list that looks whole.
func TestCheckLibraryInterrupted(t *testing.T) {
	b := newBuildEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out strings.Builder
	held := b.held
	held.onKV = cancel
	_, err := CheckLibrary(ctx, b.db, &Publishers{Meta: held, Compiler: held}, &out, t.Logf)
	if !errors.Is(err, context.Canceled) || strings.Contains(out.String(), " refused, ") {
		t.Fatalf("%v:\n%s", err, out.String())
	}
}

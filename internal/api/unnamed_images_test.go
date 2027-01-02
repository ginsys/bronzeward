package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

func unnamedImagesCall(tok, cluster string) call {
	return call{method: "GET", path: prefix + "/clusters/" + cluster + "/unnamed-images", token: tok}
}

// wantUnnamed reads the list as a viewer and requires exactly body, and neither a secret value nor an
// image of any configuration a test stored.
func (b *buildEnv) wantUnnamed(body string) {
	b.t.Helper()
	rec := b.do(b.api, unnamedImagesCall(b.human("h-viewer"), b.cluster))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != body {
		b.t.Fatalf("unnamed images: %d %s; want %s", rec.Code, rec.Body, body)
	}
	for _, text := range []string{buildHeld, "ghcr.io", "registry.k8s.io", "redacted"} {
		if strings.Contains(rec.Body.String(), text) {
			b.t.Errorf("the read holds %q: %s", text, rec.Body)
		}
	}
}

// ginsys/bronzeward#1212, persistence-api.md §3.2: the machines that leave a Kubernetes image to the
// default of their Talos, by what each has: its Applied release, or before any apply its newest
// import.
func TestClusterUnnamedImages(t *testing.T) {
	all := generatedConfig(t, "1.37.1")
	b := newBuildEnv(t)
	b.wantUnnamed(`{"unnamed":[],"unreadable":[]}`)

	// Nothing applied: the newest import counts, and a machine with none has no configuration.
	b.importBase(b.machine, without(all, "KubeSchedulerConfig", "KubeProxyConfig"))
	mustExec(t, b.db, `UPDATE machine SET name = 'w1' WHERE id = $1`, b.machine)
	b.wantUnnamed(`{"unnamed":[{"id":"` + b.machine + `","name":"w1","images":["scheduler","proxy"]}],"unreadable":[]}`)
	ibr := b.importBase(b.machine, all)
	b.wantUnnamed(`{"unnamed":[],"unreadable":[]}`)

	// A machine with no import has no configuration: it is in neither list.
	decode[machineBody](t, b.do(b.api, machineCall(b.human("h-importer"), "k-machine-bare-012345", b.cluster,
		"1c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c")), http.StatusCreated)
	b.wantUnnamed(`{"unnamed":[],"unreadable":[]}`)

	// A stored text that is no configuration is listed apart, not as one that names everything.
	mustExec(t, b.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, b.db, `UPDATE import_base_revision SET document = 'machine: [' WHERE id = $1`, ibr)
	b.wantUnnamed(`{"unnamed":[],"unreadable":[{"id":"` + b.machine + `","name":"w1"}]}`)
}

// The answer holds the machines of the cluster asked for alone: one of another cluster that would be
// listed is not.
func TestClusterUnnamedImagesOfOneCluster(t *testing.T) {
	all := generatedConfig(t, "1.37.1")
	b := newBuildEnv(t)
	ibr := b.importBase(b.machine, without(all, "KubeProxyConfig"))
	elsewhere := id.New(id.Cluster)
	mustExec(t, b.db, `INSERT INTO cluster (id, name, endpoint, contract, talos_cluster_id, created_at)
		VALUES ($1, 'other', 'https://other.test:6443', 'v1.14', 'MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=', now())`, elsewhere)
	theirs := decode[machineBody](t, b.do(b.api, machineCall(b.human("h-importer"), "k-machine-other-01234", elsewhere,
		"2d7c8e3a-4f5b-4071-8c1d-2e3f4a5b6c7d")), http.StatusCreated).ID
	mustExec(t, b.db, `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
		baseline_digest_key, configuration_digest, created_at, author)
		SELECT $1, $2, document, embedded, baseline_ciphertext, baseline_digest, baseline_digest_key, configuration_digest,
		created_at, author FROM import_base_revision WHERE id = $3`, id.New(id.ImportBase), theirs, ibr)
	b.wantUnnamed(`{"unnamed":[{"id":"` + b.machine + `","name":null,"images":["proxy"]}],"unreadable":[]}`)
}

// A published release that is not applied has not reached the machine.
func TestClusterUnnamedImagesBeforeApply(t *testing.T) {
	all := generatedConfig(t, "1.37.1")
	b := newBuildEnv(t)
	b.ibr = b.importBase(b.machine, without(all, "KubeProxyConfig"))
	b.fragment("network", "site", buildFragment(""))
	b.published()
	mustExec(t, b.db, `ALTER TABLE release_machine DISABLE TRIGGER immutable_rows`)
	mustExec(t, b.db, `UPDATE release_machine SET redacted = $2 WHERE machine = $1`, b.machine, all)
	b.wantUnnamed(`{"unnamed":[{"id":"` + b.machine + `","name":null,"images":["proxy"]}],"unreadable":[]}`)
}

// An adoption sends nothing to the machine: until an apply it is judged on the import it was adopted
// with, not on the release, nor on a newer import, which may hold the same configuration and show less
// of it under other marks. After an apply the Applied release counts, and one whose configuration
// cannot be read is listed apart.
func TestClusterUnnamedImagesOfAnAppliedRelease(t *testing.T) {
	all := generatedConfig(t, "1.37.1")
	b := adoptedOn(t, without(all, "KubeProxyConfig"), buildFragment(""))
	listed := `{"unnamed":[{"id":"` + b.machine + `","name":null,"images":["proxy"]}],"unreadable":[]}`
	b.wantUnnamed(listed)
	b.draft = b.secondDraft("k-draft-unnamed-0123456")
	newer := b.importBase(b.machine, all)
	mustExec(t, b.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, b.db, `UPDATE import_base_revision SET configuration_digest =
		(SELECT applied_digest FROM machine_state WHERE machine = $2) WHERE id = $1`, newer, b.machine)
	b.wantUnnamed(listed)

	// A release that names the image has still not reached an adopted machine.
	mustExec(t, b.db, `ALTER TABLE release_machine DISABLE TRIGGER immutable_rows`)
	mustExec(t, b.db, `UPDATE release_machine SET redacted = $2 WHERE machine = $1`, b.machine, all)
	b.wantUnnamed(listed)
	mustExec(t, b.db, `UPDATE machine_state SET applied_source = 'operation' WHERE machine = $1`, b.machine)
	b.wantUnnamed(`{"unnamed":[],"unreadable":[]}`)

	mustExec(t, b.db, `UPDATE release_machine SET redacted = NULL WHERE machine = $1`, b.machine)
	b.wantUnnamed(`{"unnamed":[],"unreadable":[{"id":"` + b.machine + `","name":null}]}`)
}

func TestClusterUnnamedImagesRefusals(t *testing.T) {
	b := newBuildEnv(t)
	viewer := b.human("h-viewer")
	wantProblem(t, b.do(b.api, unnamedImagesCall(viewer, b.machine)), http.StatusNotFound, "not-found")
	q := unnamedImagesCall(viewer, b.cluster)
	q.path += "?x=1"
	wantProblem(t, b.do(b.api, q), http.StatusBadRequest, "invalid-request")
	wantProblem(t, b.do(b.api, unnamedImagesCall("", b.cluster)), http.StatusUnauthorized, "unauthenticated")
}

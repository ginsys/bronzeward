package api

import (
	"net/http"
	"strings"
	"testing"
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
	b.importBase(b.machine, all)
	b.wantUnnamed(`{"unnamed":[],"unreadable":[]}`)
}

// An adopted machine's Applied release counts, also beside a newer import that names what it does not;
// one whose configuration cannot be read is listed apart.
func TestClusterUnnamedImagesOfAnAppliedRelease(t *testing.T) {
	all := generatedConfig(t, "1.37.1")
	b := adoptedOn(t, without(all, "KubeProxyConfig"), buildFragment(""))
	listed := `{"unnamed":[{"id":"` + b.machine + `","name":null,"images":["proxy"]}],"unreadable":[]}`
	b.wantUnnamed(listed)
	b.draft = b.secondDraft("k-draft-unnamed-0123456")
	b.importBase(b.machine, all)
	b.wantUnnamed(listed)

	mustExec(t, b.db, `ALTER TABLE release_machine DISABLE TRIGGER immutable_rows`)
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

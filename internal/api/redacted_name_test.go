package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/provider"
)

// redactedName is a synthetic value that no identifier, layer or fixed text holds, and a valid fragment
// name: a refusal that redacts it in the message shows it nowhere else (ginsys/bronzeward#1703).
const redactedName = "bwsynth-qxz7"

// holdAsPassword makes value the registry password the network fragment refers to, as its provider holds it.
func (b *buildEnv) holdAsPassword(value string) {
	b.t.Helper()
	v, err := provider.NewValue(provider.KindString, value)
	if err != nil {
		b.t.Fatal(err)
	}
	n := 0
	for gen, held := range b.held.values {
		if s, err := held.Decode(); err == nil && s == buildHeld {
			b.held.values[gen], n = v, n+1
		}
	}
	if n == 0 {
		b.t.Fatal("no held value is the registry password")
	}
}

// mergedDifferently selects two site fragments, the second named name, that set one key this library merges
// differently from the cluster's contract: a refusal of the composition, whose input is the second.
func (b *buildEnv) mergedDifferently(name string) {
	b.t.Helper()
	const web = "apiVersion: v1alpha1\nkind: ContainerConfig\nname: web\nimage: docker.io/library/nginx:1.27\nargs:\n  - --a\n"
	b.fragment("web-a", "site", web)
	b.fragment(name, "site", web)
	b.assignFragments(b.machine, "site", "network", "web-a", name)
}

// ingestionRefused selects a fragment named name whose reference holds a value of another kind: ingestion's
// rules refuse it while composing, which names the input by another error type than a refused composition.
func (b *buildEnv) ingestionRefused(name string) {
	b.t.Helper()
	before := maps.Clone(b.held.values)
	b.fragment(name, "site", buildFragment(""))
	v, err := provider.NewValue(provider.KindMapping, map[string]string{"member": "other"})
	if err != nil {
		b.t.Fatal(err)
	}
	for gen := range b.held.values {
		if _, ok := before[gen]; !ok {
			b.held.values[gen] = v
		}
	}
	b.assignFragments(b.machine, "site", "network", name)
}

// A publication refused for a fragment whose name is a resolved value shows that name nowhere: not in the
// stored problem, the operation as it is read or the log.
func TestPublicationRefusalRedactsTheFragmentName(t *testing.T) {
	b := newBuildEnv(t)
	mustExec(t, b.db, `DELETE FROM operation WHERE id = $1`, b.job.op)
	b.mergedDifferently(redactedName)
	b.holdAsPassword(redactedName)

	life, stop := context.WithCancel(t.Context())
	a := b.workerWith("run-1/1/a", life, faultTimers, options{})
	op := decode[operationBody](t, b.publish(a, b.etag, b.key(), `{}`), http.StatusAccepted).ID
	a.startPublisher()
	for deadline := time.Now().Add(2 * time.Minute); !b.finished(op) && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	stopping(a, stop)

	rec := b.do(a, call{method: "GET", path: prefix + "/operations/" + op, token: b.human("h-viewer")})
	if rec.Code != http.StatusOK {
		t.Fatalf("read: %d %s", rec.Code, rec.Body)
	}
	var read struct{ Error map[string]any }
	if err := json.Unmarshal(rec.Body.Bytes(), &read); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"status": float64(http.StatusUnprocessableEntity), "rule": string(compile.RuleMerge),
		"input": "fragment[2]", "fragment": "<redacted>", "layer": "site"} {
		if read.Error[key] != want {
			t.Errorf("%s %q, want %q", key, read.Error[key], want)
		}
	}
	var stored string
	if err := b.db.QueryRow(`SELECT to_jsonb(o)::text FROM operation o WHERE id = $1`, op).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rec.Body.String(), redactedName) || strings.Contains(stored, redactedName) {
		t.Errorf("the operation shows the value: %s", rec.Body)
	}
	if b.logged(redactedName) {
		t.Error("the log shows the value")
	}
}

// The same for a refusal of ingestion's rules, and for a name that only holds a value.
func TestBuildReleaseRefusalRedactsTheFragmentName(t *testing.T) {
	b := newBuildEnv(t)
	b.ingestionRefused("x-" + redactedName + "-y")
	b.holdAsPassword(redactedName)
	_, ref := b.build()
	if ref == nil || ref.extra["rule"] != "kind-mismatch" || ref.extra["input"] != "fragment[1]" {
		t.Fatalf("buildRelease: %+v; want a kind-mismatch refusal of fragment[1]", ref)
	}
	if ref.extra["fragment"] != "<redacted>" || ref.extra["layer"] != "site" {
		t.Errorf("refusal names fragment %v in layer %v; want <redacted> in site", ref.extra["fragment"], ref.extra["layer"])
	}
	b.noSecretIn(ref.detail + " " + strings.Join(stringMembers(ref.extra), " "))
}

// stringMembers is the text of each member of a refusal that is one.
func stringMembers(extra map[string]any) []string {
	var out []string
	for _, v := range extra {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// check-library composes as a publication does and prints the same refusal.
func TestCheckLibraryRedactsTheFragmentName(t *testing.T) {
	b := newBuildEnv(t)
	b.mergedDifferently(redactedName)
	b.holdAsPassword(redactedName)
	_, out := b.checkLibrary() // fails where the output or the log shows a held value
	// The line writes its members as JSON, which escapes the angle brackets.
	lineWith(t, out, "refused: ", `"input":"fragment[2]"`, `"fragment":"\u003credacted\u003e"`, `"layer":"site"`)
}

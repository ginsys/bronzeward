package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// The library panicked on keys like these and ended the server (ginsys/bronzeward#1706). No identifier or
// hexadecimal rendering in a row holds a marker: the key's is long and negative, and the value's holds the
// digit 0 beside letters that are no hexadecimal digits.
const (
	keyMarker   = "-73160942"
	valueMarker = "qzx0valuemarker"
	podLabelKey = "version: v1alpha1\nmachine:\n  type: worker\n  pods:\n    - apiVersion: v1\n      kind: Pod\n" +
		"      metadata:\n        labels:\n          " + keyMarker + ": " + valueMarker + "\n"
	mergedValueKey = "machine:\n  kubelet:\n    extraConfig:\n      a: " + valueMarker + "\n      <<: {x: {" + keyMarker + ": c}}\n"
	// The library panics on the unquoted date too. Its year is what a refusal must not repeat.
	dateValue = "machine:\n  kubelet:\n    extraConfig:\n      a: " + valueMarker + "\n      when: 7316-12-14\n"
)

// An import the server's own runner takes: the operation fails with the claim abandoned, nothing holds
// the text, and the server goes on.
func TestImportTheLibraryCannotCopyLeavesTheServerRunning(t *testing.T) {
	ie := newRunningIngestEnv(t, options{})
	run := func(k, document string) string {
		t.Helper()
		rec := ie.do(ie.api, ingestCall(ie.human("h-importer"), k, ie.currentETag(t), ie.body(map[string]any{"document": document})))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("start: %d %s", rec.Code, rec.Body)
		}
		op := strings.TrimPrefix(rec.Header().Get("Location"), prefix+"/operations/")
		waitTerminal(t, ie.db, op)
		return op
	}
	for i, document := range []string{podLabelKey, mergedValueKey} {
		op := run([]string{"k-pod-label-0123456789", "k-merged-value-012345"}[i], document)
		var claim string
		if err := ie.db.QueryRow(`SELECT ingestion FROM operation WHERE id = $1`, op).Scan(&claim); err != nil {
			t.Fatal(err)
		}
		if p := ie.wantFailed(t, op, claim, http.StatusUnprocessableEntity, "validation-failed"); p["rule"] != "non-string-key" {
			t.Errorf("problem %v", p)
		}
		assertAbsent(t, ie, valueMarker)
		assertAbsent(t, ie, keyMarker)
	}
	if r := readOp(t, ie.db, run("k-after-them-012345678", twoSecrets)); r.state != "succeeded" {
		t.Fatalf("the next import: %+v", r)
	}
}

// A stored text the library cannot copy fails its publication in the publish worker's own run: the
// operation ends, so no restart takes it again, and check-library names the machine before one is tried.
func TestPublicationOfAKeyTheLibraryCannotCopyEnds(t *testing.T) {
	b := newBuildEnv(t)
	mustExec(t, b.db, `DELETE FROM operation WHERE id = $1`, b.job.op)
	b.fragmentOf("network", "site", sanitizedSource{embedded: []byte("[]"), document: "apiVersion: v1alpha1\nkind: KubeStaticPodConfig\nname: example\n" +
		"pod:\n  apiVersion: v1\n  kind: Pod\n  metadata:\n    name: example\n    annotations:\n      " + keyMarker + ": " + valueMarker + "\n"})
	quotesNothing := func(what, text string) {
		t.Helper()
		if strings.Contains(text, keyMarker) || strings.Contains(text, valueMarker) {
			t.Errorf("%s quotes the fragment: %s", what, text)
		}
	}
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 1, Refused: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", "machine "+b.machine, `"rule":"rejected"`, "write it in quotes")
	quotesNothing("the check", out)

	op := b.queuePublish(1)
	life, stop := context.WithCancel(t.Context())
	a := b.worker("run-1/1/a", life, idle)
	a.startPublisher()
	state, gen, _ := b.ended(op)
	stopping(a, stop)
	var rule, message, record, events string
	if err := b.db.QueryRow(`SELECT error->>'rule', error->>'message', to_jsonb(o)::text,
		(SELECT coalesce(string_agg(to_jsonb(e)::text, ' '), '') FROM operation_event e)
		FROM operation o WHERE id = $1`, op).Scan(&rule, &message, &record, &events); err != nil {
		t.Fatal(err)
	}
	if state != "failed" || gen != 1 || rule != "rejected" || !strings.Contains(message, "write it in quotes") {
		t.Fatalf("operation %s at generation %d: %s %q", state, gen, rule, message)
	}
	quotesNothing("the operation", record)
	quotesNothing("an event", events)
	if j, ok := b.claim(b.worker("run-1/2/b", t.Context(), idle)); ok {
		t.Fatalf("taken again: %+v", j)
	}
	if b.logged(keyMarker) || b.logged(valueMarker) {
		t.Error("the log quotes the fragment")
	}
}

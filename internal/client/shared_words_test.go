package client

import (
	"encoding/json"
	"strings"
	"testing"
)

// Each refusal about a shared fragment or profile names its rule, what it refers to and the next step,
// whether the route answers it directly or a failed publication carries it.
func TestSharedRefusalWords(t *testing.T) {
	for _, c := range []struct {
		name  string
		doc   string
		lines []string
	}{
		{"a reference in a shared document", `{"type":"urn:bronzeward:problem:validation-failed","title":"BWSYNTH","status":422,"instance":"req_1","rule":"library-reference"}`,
			[]string{"Refused: rule library-reference.", "Next: a shared document holds no secret reference, so a fragment that holds a secret stays in one cluster"}},
		{"a name the library lost", `{"type":"urn:bronzeward:problem:validation-failed","title":"BWSYNTH","status":422,"instance":"req_1","rule":"library-removed","kind":"fragment","name":"ntp"}`,
			[]string{"rule library-removed, kind fragment, name ntp", "Next: the shared fragment ntp has no head to adopt: bring it back with fragment save or profile save, then adopt it."}},
		{"a name in two scopes", `{"type":"urn:bronzeward:problem:validation-failed","title":"BWSYNTH","status":422,"instance":"req_1","rule":"name-in-two-scopes","kind":"fragment","name":"ntp"}`,
			[]string{"rule name-in-two-scopes", "Next: this cluster holds the fragment ntp as its own and as a shared one: in the same draft remove one of them"}},
		{"two revisions of one name", `{"type":"urn:bronzeward:problem:validation-failed","title":"BWSYNTH","status":422,"instance":"req_1","rule":"library-pin-conflict","fragment":"ntp",` +
			`"sources":[{"profile":"base-set","revision":"frv_a"},{"adoption":"frv_x","revision":"frv_b"}]}`,
			[]string{"fragment ntp, sources profile base-set at frv_a and adoption frv_x at frv_b", "Next: two sources of this release pin different revisions of the fragment ntp"}},
		{"a detached profile's pin", `{"type":"urn:bronzeward:problem:validation-failed","title":"BWSYNTH","status":422,"instance":"req_1","rule":"detach-pin-not-in-view","fragment":"ntp"}`,
			[]string{"Next: a profile of this cluster pins the fragment ntp at a revision the cluster does not hold: adopt that fragment at the pinned revision (bronzewardctl --context 'lab' fragment adopt 'ntp' --revision"}},
		{"a pin's name with shell metacharacters", `{"type":"urn:bronzeward:problem:validation-failed","title":"BWSYNTH","status":422,"instance":"req_1","rule":"detach-pin-not-in-view","fragment":"$(printf BWSYNTH_EXPANDED)"}`,
			[]string{"(bronzewardctl --context 'lab' fragment adopt '$(printf BWSYNTH_EXPANDED)' --revision"}},
		{"a pin with no name", `{"type":"urn:bronzeward:problem:validation-failed","title":"BWSYNTH","status":422,"instance":"req_1","rule":"detach-pin-not-in-view"}`,
			[]string{"(bronzewardctl --context 'lab' fragment adopt <name> --revision"}},
		{"an adoption that moved", `{"type":"urn:bronzeward:problem:stale-input","title":"BWSYNTH","status":409,"instance":"req_1","conflicts":[` +
			`{"machine":"mch_x","expected":"a","actual":"b"},{"head":"frg_ntp","scope":"adoption","expected":3,"actual":4}]}`,
			[]string{"Next: the shared name moved after the draft was read (frg_ntp was at adoption 3 and is at 4): read the draft again with draft show, stage the adoption again in a new draft and publish that."}},
		// A stale source head: the answer does not say whether the draft changes it, so the step
		// covers both (a new draft, or publish again).
		{"a source that moved", `{"type":"urn:bronzeward:problem:stale-input","title":"BWSYNTH","status":409,"instance":"req_1","conflicts":[{"head":"frg_ntp","expected":1,"actual":2}]}`,
			[]string{"Next: another publication changed a source of this release.", "make the change in a new draft, from the current revision (--base)", "Where the draft only uses it, publish again."}},
		// Both kinds in one answer: one plan, so the adoption's step never hides the source's.
		{"an adoption and a source that moved", `{"type":"urn:bronzeward:problem:stale-input","title":"BWSYNTH","status":409,"instance":"req_1","conflicts":[` +
			`{"head":"frg_ntp","scope":"adoption","expected":3,"actual":4},{"head":"prf_base","expected":1,"actual":2}]}`,
			[]string{"Next: the shared name moved after the draft was read (frg_ntp was at adoption 3 and is at 4) and another publication changed a source of this release:", "stage the adoption again in the draft you publish.", "make the change in a new draft, from the current revision (--base), and publish that draft."}},
		{"a write that read an older revision", `{"type":"urn:bronzeward:problem:conflict","title":"BWSYNTH","status":409,"instance":"req_1","rule":"stale-base","name":"ntp","head":"prf_ntp"}`,
			[]string{"Next: read what is published now with bronzewardctl --context 'lab' profile show 'prf_ntp', make your change from the current revision it shows, then run the command again with --base <that revision ID>"}},
		// The head is the server's text: it goes into the suggested command quoted, so a copy cannot substitute.
		{"a head with shell metacharacters", `{"type":"urn:bronzeward:problem:conflict","title":"BWSYNTH","status":409,"instance":"req_1","rule":"stale-base","name":"ntp","head":"frg_$(printf BWSYNTH_EXPANDED)"}`,
			[]string{"Next: read what is published now with bronzewardctl --context 'lab' fragment show 'frg_$(printf BWSYNTH_EXPANDED)', make your change"}},
		// An adoption write that did not name the adoption the cluster holds now: the shared head says which adoptions
		// command reads it, and the name goes in quoted, as the server chose it.
		{"an adoption write that read an older adoption", `{"type":"urn:bronzeward:problem:conflict","title":"BWSYNTH","status":409,"instance":"req_1","rule":"stale-base","scope":"adoption","name":"ntp","head":"frg_ntp"}`,
			[]string{"Next: read what this cluster follows now with bronzewardctl --context 'lab' fragment uses 'ntp' --all, then run the command again with --following <the revision in this cluster's row that has - under VIA>, or without --following where it has no such row."}},
		{"a shared profile's adoption write", `{"type":"urn:bronzeward:problem:conflict","title":"BWSYNTH","status":409,"instance":"req_1","rule":"stale-base","scope":"adoption","name":"$(printf BWSYNTH_EXPANDED)","head":"prf_base"}`,
			[]string{"Next: read what this cluster follows now with bronzewardctl --context 'lab' profile uses '$(printf BWSYNTH_EXPANDED)' --all, then run the command again with --following"}},
		{"a write that named a revision of nothing", `{"type":"urn:bronzeward:problem:conflict","title":"BWSYNTH","status":409,"instance":"req_1","rule":"stale-base","name":"ntp"}`,
			[]string{"Next: nothing is published under this name or machine: run the command again without --base."}},
	} {
		p := &Problem{Doc: map[string]any{}, Status: 422, Route: "PUT /api/v1/x", Where: "lab", Context: &Context{Name: "lab"}}
		if err := json.Unmarshal([]byte(c.doc), &p.Doc); err != nil {
			t.Fatal(err)
		}
		got := p.Error()
		for _, want := range c.lines {
			if !strings.Contains(got, want) {
				t.Errorf("%s: no %q in\n%s", c.name, want, got)
			}
		}
		if next := SharedNext(p.Context, p.Code(), p.Doc); !strings.Contains(got, "Next: "+next) {
			t.Errorf("%s: SharedNext %q is not the line of the problem", c.name, next)
		}
	}
	// Sources of another shape name nothing: no empty "sources" entry and no revision of <nil>.
	for _, srcs := range []any{[]any{}, []any{map[string]any{"other": "x"}}} {
		p := &Problem{Status: 422, Where: "lab", Doc: map[string]any{"type": "urn:bronzeward:problem:validation-failed", "rule": "library-pin-conflict", "sources": srcs}}
		if got := p.Error(); strings.Contains(got, ", sources") {
			t.Errorf("sources %v: the refusal names sources it cannot read:\n%s", srcs, got)
		}
	}
	p := &Problem{Status: 422, Where: "lab", Doc: map[string]any{"type": "urn:bronzeward:problem:validation-failed", "rule": "library-pin-conflict",
		"sources": []any{map[string]any{"profile": "base-set"}}}}
	if got := p.Error(); !strings.Contains(got, "sources profile base-set.") || strings.Contains(got, "<nil>") {
		t.Errorf("a source with no revision:\n%s", got)
	}
	for _, other := range []map[string]any{{"type": "urn:bronzeward:problem:validation-failed", "rule": "other"},
		{"type": "urn:bronzeward:problem:stale-input", "conflicts": []any{map[string]any{"machine": "mch_x", "expected": "a", "actual": "b"}}}} {
		if next := SharedNext(nil, strings.TrimPrefix(other["type"].(string), problemPrefix), other); next != "" {
			t.Errorf("%v: a next step %q for a refusal that is no shared one", other, next)
		}
	}
}

package client

import (
	"strings"
	"testing"
)

// TestWaitingChangeRefusalRoute: the shared next step is left out on the route of a cluster's waiting changes
// alone, not on a route that has that word as a name.
func TestWaitingChangeRefusalRoute(t *testing.T) {
	for route, next := range map[string]bool{
		"POST /api/v1/clusters/cl_a/changes":                        false,
		"DELETE /api/v1/clusters/cl_a/changes/chg_a?baseRevision=1": false,
		"PUT /api/v1/drafts/drf_a/fragments/changes":                true,
		"GET /api/v1/clusters/cl_a?path=/changes":                   true,
	} {
		p := &Problem{Status: 409, Route: route, Where: "lab", Context: &Context{Name: "lab"},
			Doc: map[string]any{"type": problemPrefix + "conflict", "rule": "stale-base", "title": "t", "instance": "req_BWSYNTH"}}
		if got := p.Error(); strings.Contains(got, "Next: ") != next {
			t.Errorf("%s: %q; a next step %v", route, got, next)
		}
	}
}

// TestRecoveryRefusalWithoutScope checks that the refusal of a server started for recovery, which names no
// scope, does not say that a restart ends it before the recovery entry is recorded: that restart is an
// operator error until the entry has committed (execution-recovery.md §7.2).
func TestRecoveryRefusalWithoutScope(t *testing.T) {
	p := &Problem{Status: 409, Doc: map[string]any{"type": problemPrefix + "recovery-mode-active", "title": "Recovery mode active", "instance": "req_BWSYNTH"}}
	got := p.Error()
	for _, want := range []string{
		"the server was started for recovery",
		"A restriction of the process, not of one scope: record the recovery entry first, then restart the server without the flag to end it.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("refusal %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "it ends when the server is restarted without the flag") {
		t.Errorf("refusal %q says a restart ends the restriction with no mention of the entry", got)
	}
}

// TestAutomationTokenRefusal checks that the 401 of an automation token names no cause a restore
// cannot have: a restore keeps the tokens of the backup (persistence-api.md §10.6).
func TestAutomationTokenRefusal(t *testing.T) {
	p := &Problem{Status: 401, Doc: map[string]any{"type": problemPrefix + "unauthenticated", "title": "Unauthenticated", "instance": "req_BWSYNTH"}}
	got := p.Error()
	want := "The automation token was not accepted: it may be revoked, rotated or expired, a restored database may not have it, or a recovery of an earlier version ended it. The operator reissues it with the server-side command."
	if !strings.Contains(got, want) {
		t.Errorf("refusal %q lacks %q", got, want)
	}
}

// TestRuleOfForbiddenAndConflict checks that a 403 forbidden and a 409 conflict name the rule the
// server refused by, which tells the import base text's two refusals apart, and add nothing when
// the answer carries none (client-contracts.md §11.3).
func TestRuleOfForbiddenAndConflict(t *testing.T) {
	for _, tc := range []struct {
		code string
		doc  map[string]any
		want string
	}{
		{"forbidden", map[string]any{"rule": "not-the-importer"}, "\nRefused: rule not-the-importer."},
		{"conflict", map[string]any{"rule": "import-not-reviewed"}, "\nRefused: rule import-not-reviewed."},
		{"conflict", map[string]any{"rule": "a\nb"}, "\nRefused: rule a\\x0ab."},
		{"forbidden", map[string]any{}, ""},
		{"conflict", map[string]any{}, ""},
	} {
		tc.doc["type"], tc.doc["title"], tc.doc["instance"] = problemPrefix+tc.code, "BWSYNTH", "req_BWSYNTH"
		p := &Problem{Status: 403, Doc: tc.doc}
		_, after, _ := strings.Cut(p.Error(), "(instance req_BWSYNTH)")
		if after != tc.want {
			t.Errorf("%s %v: after the instance %q, want %q", tc.code, tc.doc, after, tc.want)
		}
	}
}

// TestForbiddenNamesTheMissingPermission checks that a 403 for a credential that holds a role of the
// route and lacks its permission says which permission, once, beside the roles; a refusal that names
// none says nothing of a permission (persistence-api.md §10.3, ginsys/bronzeward#1223).
func TestForbiddenNamesTheMissingPermission(t *testing.T) {
	doc := func(extra map[string]any) *Problem {
		d := map[string]any{"type": problemPrefix + "forbidden", "title": "BWSYNTH", "instance": "req_BWSYNTH", "roles": []any{"author"}}
		for k, v := range extra {
			d[k] = v
		}
		return &Problem{Status: 403, Doc: d}
	}
	got := doc(map[string]any{"permission": "inventory"}).Error()
	if n := strings.Count(got, "This credential lacks the permission inventory this route needs."); n != 1 || !strings.Contains(got, "Needs one of the roles [author].") {
		t.Errorf("refusal %q: want the roles line and the permission line once", got)
	}
	// A route that takes any one of several permissions names them all.
	either := doc(map[string]any{"permissions": []any{"first-key", "key-replacement"}}).Error()
	if n := strings.Count(either, "This credential lacks the permissions this route needs: any one of first-key, key-replacement."); n != 1 {
		t.Errorf("refusal %q: want the either-permission line once", either)
	}
	if got := doc(map[string]any{"permissions": []any{"a\nb"}}).Error(); !strings.Contains(got, `any one of a\x0ab.`) {
		t.Errorf("a permission name with a control character is not printed safely: %q", got)
	}
	if got := doc(nil).Error(); strings.Contains(got, "permission") {
		t.Errorf("a refusal that names no permission says %q", got)
	}
	if got := doc(map[string]any{"permission": "a\nb"}).Error(); !strings.Contains(got, `permission a\x0ab this route needs`) {
		t.Errorf("a permission with a control character is not printed safely: %q", got)
	}
}

// TestValidationRefusal checks that a validation refusal names the rule and the place in the body
// the server gives, and nothing for a member it does not give.
func TestValidationRefusal(t *testing.T) {
	for _, tc := range []struct {
		doc  map[string]any
		want string
	}{
		{map[string]any{"path": "fragments[1]", "revision": "frv_BWSYNTH"}, "\nRefused: path fragments[1], revision frv_BWSYNTH."},
		{map[string]any{"rule": "unknown-reference", "reference": "s-a"}, "\nRefused: rule unknown-reference, reference s-a."},
		{map[string]any{"rule": "BWSYNTH", "position": float64(2)}, "\nRefused: rule BWSYNTH, position 2."},
		{map[string]any{"rule": "BWSYNTH", "paths": []any{"machine.a", "machine.b"}}, "\nRefused: rule BWSYNTH, paths [machine.a machine.b]."},
		// The input and the server's message (ginsys/bronzeward#1055, part 9b): the page gives both, so the command line does.
		{map[string]any{"rule": "kind-mismatch", "input": "fragment[1]", "message": "a fragment overrode a key"}, "\nRefused: rule kind-mismatch, input fragment[1], message a fragment overrode a key."},
		{map[string]any{"rule": "invalid", "message": "1 error occurred:\n\t* .machine.nodeLabels is already set in v1alpha1 config"}, "\nRefused: rule invalid, message 1 error occurred: * .machine.nodeLabels is already set in v1alpha1 config."},
		{map[string]any{"rule": "invalid", "message": "a\x1b[2Jb"}, "\nRefused: rule invalid, message a\\x1b[2Jb."},
		{map[string]any{}, ""},
	} {
		tc.doc["type"], tc.doc["title"], tc.doc["instance"] = problemPrefix+"validation-failed", "Compilation refused the input", "req_BWSYNTH"
		p := &Problem{Status: 422, Doc: tc.doc, Route: "PUT /api/v1/drafts/drf_BWSYNTH/profiles/workers", Where: "lab"}
		_, after, _ := strings.Cut(p.Error(), "(instance req_BWSYNTH)")
		if after != tc.want {
			t.Errorf("%v: after the instance %q, want %q", tc.doc, after, tc.want)
		}
	}
}

// TestRefusedActNamesEachPlan checks that the refusal of an approval of several plans names each plan it lists in
// its `plans` member, with the cluster and machine the server names, why and the state it reads as, escaped like
// every part from the server, and that a refusal with none adds nothing (ginsys/bronzeward#1509).
func TestRefusedActNamesEachPlan(t *testing.T) {
	for _, tc := range []struct {
		plans any
		want  string
	}{
		{[]any{
			map[string]any{"plan": "pln_a", "cluster": "clu_1", "machine": "mch_1", "reason": "conflict", "state": "cancelled"},
			map[string]any{"plan": "pln_b", "cluster": "clu_2", "reason": "forbidden"},
			map[string]any{"plan": "pln_c", "reason": "not-found"},
			map[string]any{"plan": "pln\nd", "reason": "something-new"},
		}, "\nPlan pln_a of cluster clu_1 for machine mch_1: it can no longer be approved (cancelled)." +
			"\nPlan pln_b of cluster clu_2: you do not hold warden on its cluster." +
			"\nPlan pln_c: it does not exist, or you cannot read it." +
			"\nPlan pln\\x0ad: refused (something-new)."},
		{nil, ""},
		{[]any{map[string]any{"reason": "conflict"}, "x"}, ""},
	} {
		doc := map[string]any{"type": problemPrefix + "conflict", "title": "BWSYNTH", "instance": "req_BWSYNTH"}
		if tc.plans != nil {
			doc["plans"] = tc.plans
		}
		p := &Problem{Status: 409, Doc: doc}
		_, after, _ := strings.Cut(p.Error(), "(instance req_BWSYNTH)")
		if after != tc.want {
			t.Errorf("%v: after the instance %q, want %q", tc.plans, after, tc.want)
		}
	}
}

// TestNameInUseNamesTheHolder checks that a refusal of a machine name another machine holds names that
// machine, which the server gives in the `machine` member and not in its detail (client contracts A9
// item 3), escaped like every part from the server, and that a refusal that names none adds nothing.
func TestNameInUseNamesTheHolder(t *testing.T) {
	for _, tc := range []struct {
		doc  map[string]any
		want string
	}{
		{map[string]any{"machine": "mch_BWSYNTH"}, "\nThe name is held by machine mch_BWSYNTH."},
		{map[string]any{"machine": "a\nb"}, "\nThe name is held by machine a\\x0ab."},
		{map[string]any{}, ""},
	} {
		tc.doc["type"], tc.doc["title"], tc.doc["instance"] = problemPrefix+"name-in-use", "BWSYNTH", "req_BWSYNTH"
		p := &Problem{Status: 409, Doc: tc.doc}
		_, after, _ := strings.Cut(p.Error(), "(instance req_BWSYNTH)")
		if after != tc.want {
			t.Errorf("%v: after the instance %q, want %q", tc.doc, after, tc.want)
		}
	}
}

package clitest

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// ruleID is a standing approval rule's ID in the CLI's output.
var ruleID = regexp.MustCompile(`\brul_[a-z2-7]{26}\b`)

// repeatInput is the input an outcome-unknown block of rule create names for its repeat.
var repeatInput = regexp.MustCompile(`give the same input, with (--cluster .*?) in place of`)

// workerRole rewrites an answer's control plane role to worker: the fixture's node is a control plane,
// and a rule names workers only. A test-only shape: the server records a rule without judging the role
// (persistence-api.md §10.3.3), so only the client reads the rewritten member.
func workerRole(r *http.Response) {
	rewrite(r, `"role":"controlplane"`, `"role":"worker"`)
}

// shellWords are the words of line, which quotes with single quotes as the CLI prints them.
func shellWords(line string) []string {
	var words []string
	for _, w := range strings.Fields(line) {
		words = append(words, strings.Trim(w, "'"))
	}
	return words
}

// rules is the number of rules recorded.
func (e *planEnv) rules(t *testing.T) (n int) {
	t.Helper()
	if err := e.f.db.QueryRow(`SELECT count(*) FROM approval_rule`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestRules runs rule list, show, create and revoke (ginsys/bronzeward#1318) through the CLI against a
// server with a provider and a Talos stand-in: operator-experience.md §5.10 and client contracts §3.2,
// every refusal row of §5.10, the revision gate, and an unknown outcome repeated exactly. The recovery
// start runs last: its entry leaves the machine's scope unaccounted.
func TestRules(t *testing.T) {
	e := newPlanEnv(t)
	f, in := e.f, e.in
	h := []string{"--context", "human"}
	f.want(f.ctl(nil, "", "context", "add", "auto", "--server", in.URL, "--certificate-authority", in.ca, "--automation-token-file", f.tokenFile), 0)
	file := filepath.Join(f.home, "publisher.json")
	f.store(file, f.mint("h-publisher", ""), "")
	f.want(f.ctl(nil, "", "context", "add", "publisher", "--server", in.URL, "--certificate-authority", in.ca, "--issuer", f.iss.URL,
		"--client-id", "BWSYNTH-cli", "--audience", "bronzeward", "--oidc-token-file", file), 0)
	f.want(e.ctl(append(h, "machine", "rename", e.s.machine, "--name", "worker-1")...), 0)
	create := func(ctx string, more ...string) []string {
		return append([]string{"--context", ctx, "rule", "create", "--cluster", "lab-a", "--operation", "apply-config", "--machine", "worker-1",
			"--composed-by", "worker-1", "--reason", "BWSYNTH labels"}, more...)
	}

	t.Run("a control plane is not named", func(t *testing.T) {
		in.set(nil, nil)
		f.want(e.ctlIn("y\n", create("human")...), 2, "worker-1 reads controlplane, not worker", "nothing was sent")
		if n := e.rules(t); n != 0 {
			t.Errorf("%d rules", n)
		}
	})

	var rule string
	t.Run("create asks and records", func(t *testing.T) {
		in.set(nil, workerRole)
		before := f.actCount()
		f.want(e.ctlIn("n\n", create("human")...), 2, "Write it? [y/N]: ", "stopped: the answer is not y or yes; nothing was sent")
		f.want(e.ctlIn("y\n", create("human", "--no-input")...), 2, "which --no-input forbids; nothing was sent")
		if n := f.actCount(); n != before {
			t.Errorf("%d acts by unconfirmed writes", n-before)
		}
		r := e.ctlIn("y\n", create("human")...)
		f.want(r, 0, "Content from release "+e.rel+", the newest of lab-a, published ", "  profile   workers  saved ", "  fragment  labels   saved ", "pinned by workers",
			"worker-1: this release composes only listed revisions.", "a plan to apply without a reboot made for worker-1 of lab-a",
			"every one it composes is among the 2 chosen here", "Written: ")
		rule = ruleID.FindString(r.out)
		if rule == "" || e.rules(t) != 1 || strings.Contains(r.out, "Content from") {
			t.Fatalf("rule %q, %d rules, standard output %q", rule, e.rules(t), r.out)
		}
		var content, machines string
		var seconds int
		if err := f.db.QueryRow(`SELECT array_length(content, 1)::text, array_to_string(machines, ','), extract(epoch FROM expires_at - at)::int
			FROM approval_rule WHERE id = $1`, rule).Scan(&content, &machines, &seconds); err != nil || content != "2" || machines != e.s.machine || seconds != 604800 {
			t.Errorf("recorded %s revisions, machines %s, %ds: %v", content, machines, seconds, err)
		}
		r = e.ctlIn("y\n", create("human", "--expires-in", "24h", "-o", "json")...)
		var got struct{ ID, State string }
		if f.want(r, 0); json.Unmarshal([]byte(r.out), &got) != nil || got.State != "active" || got.ID == "" {
			t.Errorf("-o json: %q", r.out)
		}
	})
	if rule == "" {
		t.FailNow()
	}

	t.Run("list and show", func(t *testing.T) {
		in.set(nil, nil)
		f.want(e.ctl(append(h, "rule", "list", "--cluster", "lab-a")...), 0, "STATE", "Active", "Apply without a reboot", "worker-1", "workers, labels", rule)
		f.want(e.ctl(append(h, "rule", "list")...), 0, "CLUSTER", "lab-a", rule)
		f.want(e.ctl(append(h, "rule", "list", "--cluster", e.s.cluster, "--state", "revoked")...), 0, "None found.")
		f.want(e.ctl("--context", "publisher", "rule", "show", rule), 0, "Rule "+rule, "BWSYNTH labels", "(approver)", "Approved content",
			"the cluster's own", "Identifiers", e.s.cluster)
		r := e.ctl(append(h, "rule", "list", "-o", "json", "--all")...)
		var page struct{ Items []struct{ ID string } }
		if f.want(r, 0); json.Unmarshal([]byte(r.out), &page) != nil || len(page.Items) != 2 {
			t.Errorf("-o json: %q", r.out)
		}
		r = e.ctl(append(h, "rule", "show", rule, "-o", "json")...)
		var got struct{ ID string }
		if f.want(r, 0); json.Unmarshal([]byte(r.out), &got) != nil || got.ID != rule {
			t.Errorf("-o json: %q", r.out)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		in.set(nil, workerRole)
		before := e.rules(t)
		// 403: a person without approver, and an automation token.
		f.want(e.ctlIn("y\n", create("publisher")...), 1, "403", "(forbidden)", "Needs one of the roles [approver].")
		f.want(e.ctlIn("y\n", create("auto")...), 1, "is for a person signed in, not an automation token", "403", "This needs a person signed in, not an automation token.")
		// 422: a revision that is neither the cluster's nor the library's, given by identifier.
		foreign := "frv_" + strings.Repeat("a", 26)
		f.want(e.ctlIn("y\n", "--context", "human", "rule", "create", "--cluster", "lab-a", "--operation", "adopt", "--machine", "worker-1",
			"--fragment", foreign, "--reason", "BWSYNTH"), 1, "422", "Not written", foreign)
		// 404: no such cluster, no such rule.
		absentCluster, absentRule := "cl_"+strings.Repeat("a", 26), "rul_"+strings.Repeat("a", 26)
		f.want(e.ctl(append(h, "rule", "list", "--cluster", absentCluster)...), 1, "404", "no such cluster, or no such rule")
		f.want(e.ctl(append(h, "rule", "show", absentRule)...), 1, "404", "no such cluster, or no such rule")
		f.want(e.ctlIn("y\n", append(h, "rule", "revoke", absentRule, "--reason", "BWSYNTH")...), 1, "404", "no such cluster, or no such rule")
		if n := e.rules(t); n != before {
			t.Errorf("%d rules recorded by refused writes", n-before)
		}
	})

	t.Run("the revision gate", func(t *testing.T) {
		in.set(nil, func(r *http.Response) {
			if strings.HasSuffix(r.Request.URL.Path, "/server") {
				revisionAt(r, 22)
			}
		})
		for _, args := range [][]string{append(h, "rule", "list"), append(h, "rule", "show", rule), create("human"), append(h, "rule", "revoke", rule, "--reason", "r")} {
			f.want(e.ctlIn("y\n", args...), 1, "serves API revision 22", "needs revision 23 or later")
		}
		for _, q := range in.requests() {
			if q != "GET /api/v1/server" && q != "GET /api/v1/identity" {
				t.Errorf("below the gate: %s", q)
			}
		}
		in.set(nil, func(r *http.Response) {
			if strings.HasSuffix(r.Request.URL.Path, "/server") {
				revisionAt(r, 23)
			}
		})
		f.want(e.ctl(append(h, "rule", "list")...), 0, "No rule approves a plan yet on this server (API revision 23).")
	})

	t.Run("an unknown outcome of create is repeated exactly", func(t *testing.T) {
		var s sent
		before := e.rules(t)
		in.set(s.posting(func(_ int, w http.ResponseWriter, r *http.Request) { in.commit(w, r) }), workerRole)
		r := e.ctlIn("y\n", create("human")...)
		f.want(r, 3, "outcome unknown", "rule list --cluster", "without --release and --composed-by", "--idempotency-key ")
		m := repeatInput.FindStringSubmatch(r.err)
		if m == nil {
			t.Fatalf("no input to repeat in:\n%s", r.err)
		}
		args := append([]string{"--context", "human", "rule", "create", "--operation", "apply-config", "--reason", "BWSYNTH labels"}, shellWords(m[1])...)
		in.set(nil, nil)
		again := e.ctlIn("y\n", append(args, repeatFlags(t, r.err)...)...)
		f.want(again, 0, "already done earlier; showing that result", "Written: ")
		if n := e.rules(t); n != before+1 {
			t.Errorf("%d rules recorded, want 1", n-before)
		}
		if slices.ContainsFunc(in.requests(), func(q string) bool { return strings.Contains(q, "/releases") }) {
			t.Errorf("the repeat read a release: %v", in.requests())
		}
	})

	t.Run("revoke asks, records and is refused on an end", func(t *testing.T) {
		in.set(nil, nil)
		f.want(e.ctlIn("n\n", append(h, "rule", "revoke", rule, "--reason", "BWSYNTH done")...), 2, "Rule "+rule, "This records the rule's end, by you.",
			"Revoke it? [y/N]: ", "nothing was sent")
		f.want(e.ctlIn("y\n", "--context", "publisher", "rule", "revoke", rule, "--reason", "BWSYNTH"), 1, "403", "Needs one of the roles [approver].")
		// 409 conflict: another revocation between the question and this write.
		var s sent
		in.set(s.posting(func(_ int, w http.ResponseWriter, r *http.Request) {
			q, _ := http.NewRequest(http.MethodPost, f.base+r.URL.Path, strings.NewReader(`{"reason":"BWSYNTH first"}`))
			q.Header.Set("Authorization", "Bearer "+f.mint("h-approver", ""))
			q.Header.Set("Content-Type", "application/json")
			q.Header.Set("Idempotency-Key", "k-revoke-first-"+rule)
			f.do(q, http.StatusCreated)
			in.proxy.ServeHTTP(w, r)
		}), nil)
		f.want(e.ctlIn("y\n", append(h, "rule", "revoke", rule, "--reason", "BWSYNTH done")...), 1, "409", "This rule already has an end. Nothing changed.",
			"BWSYNTH first")
		in.set(nil, nil)
		f.want(e.ctlIn("y\n", append(h, "rule", "revoke", rule, "--reason", "BWSYNTH again")...), 1, "This rule already has an end. Nothing changed.")
		for _, q := range in.requests() {
			if !strings.HasPrefix(q, "GET ") {
				t.Errorf("an ended rule's revocation sent %s", q)
			}
		}
		f.want(e.ctl(append(h, "rule", "show", rule)...), 0, "Revoked", "BWSYNTH first")
	})

	t.Run("an unknown outcome of revoke is repeated exactly", func(t *testing.T) {
		in.set(nil, workerRole)
		other := ruleID.FindString(e.ctlIn("y\n", create("human")...).out)
		var s sent
		in.set(s.posting(func(_ int, w http.ResponseWriter, r *http.Request) { in.commit(w, r) }), nil)
		r := e.ctlIn("y\n", append(h, "rule", "revoke", other, "--reason", "BWSYNTH unknown")...)
		f.want(r, 3, "outcome unknown", "shows state revoked", "rule show '"+other+"'")
		in.set(nil, nil)
		f.want(e.ctlIn("y\n", append(append(h, "rule", "revoke", other, "--reason", "BWSYNTH unknown"), repeatFlags(t, r.err)...)...), 0,
			"already done earlier; showing that result", "Revocation of rule "+other+" recorded by ")
	})

	// 409 recovery-mode-active: a server started for recovery writes no rule and serves a revocation.
	t.Run("a recovery start", func(t *testing.T) {
		in.set(nil, workerRole)
		last := ruleID.FindString(e.ctlIn("y\n", create("human")...).out)
		f.restart("-recovery-start")
		at := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
		q, _ := http.NewRequest(http.MethodPost, f.base+"/api/v1/recovery/entries", strings.NewReader(`{"restored":[{"family":"database","backup":"BWSYNTH-pg",`+
			`"takenAt":"`+at(time.Hour)+`"}],"stoppedAt":"`+at(time.Minute)+`","reason":"BWSYNTH restore drill"}`))
		q.Header.Set("Authorization", "Bearer "+f.mint("h-recovery", ""))
		q.Header.Set("Content-Type", "application/json")
		q.Header.Set("Idempotency-Key", "k-rules-recovery-entry")
		f.do(q, http.StatusCreated)
		before := e.rules(t)
		f.want(e.ctlIn("y\n", create("human")...), 1, "409", "(recovery-mode-active)",
			"This server was started for recovery: no rule can be written until it is restarted normally.")
		f.want(e.ctl(append(h, "rule", "show", last)...), 0, "Earlier epoch", "written before the recovery; write a new rule")
		f.want(e.ctlIn("y\n", append(h, "rule", "revoke", last, "--reason", "BWSYNTH after recovery")...), 0, "Revocation of rule "+last+" recorded by ")
		if n := e.rules(t); n != before {
			t.Errorf("%d rules written on a recovery start", n-before)
		}
		f.restart()
	})
	f.scanFiles()
}

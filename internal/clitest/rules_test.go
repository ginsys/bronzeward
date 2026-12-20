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

// repeatCommand is the command line an outcome-unknown block ends with, less the program's name.
var repeatCommand = regexp.MustCompile(`(?m)^\s+bronzewardctl (.* --idempotency-key .*)$`)

// shellWord is a word of such a line: a quoted one may hold spaces.
var shellWord = regexp.MustCompile(`'[^']*'|[^\s']+`)

// workerRole rewrites an answer's control plane role to worker: the fixture's node is a control plane,
// and a rule names workers only. A test-only shape: the server records a rule without judging the role
// (persistence-api.md §10.3.3), so only the client reads the rewritten member.
func workerRole(r *http.Response) {
	rewrite(r, `"role":"controlplane"`, `"role":"worker"`)
}

// shellWords are the words of line, which quotes with single quotes as the CLI prints them.
func shellWords(line string) []string {
	var words []string
	for _, w := range shellWord.FindAllString(line, -1) {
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
// every refusal row of §5.10, the client's minimum revision, and an unknown outcome repeated exactly. The recovery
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

	// A daily window (ginsys/bronzeward#1528): the server records it, show and list print it, and a zone it does not know is refused with its own answer.
	t.Run("a window is recorded and printed", func(t *testing.T) {
		in.set(nil, workerRole)
		window := []string{"--window-from", "22:00", "--window-until", "04:00", "--window-zone", "Europe/Brussels"}
		r := e.ctlIn("y\n", create("human", window...)...)
		f.want(r, 0, "every day from 22:00 until 04:00 Europe/Brussels time", "A window cannot be changed: revoke the rule and write another.", "Written: ")
		windowed := ruleID.FindString(r.out)
		var from, until, zone string
		if err := f.db.QueryRow(`SELECT window_from::text, window_until::text, window_zone FROM approval_rule WHERE id = $1`, windowed).Scan(&from, &until, &zone); err != nil ||
			!strings.HasPrefix(from, "22:00") || !strings.HasPrefix(until, "04:00") || zone != "Europe/Brussels" {
			t.Errorf("recorded %s to %s in %s: %v", from, until, zone, err)
		}
		f.want(e.ctl(append(h, "rule", "show", windowed)...), 0, "Window", "every day from 22:00 until 04:00 Europe/Brussels time (ending the next day)")
		f.want(e.ctl(append(h, "rule", "list", "--cluster", "lab-a")...), 0, "WINDOW", "22:00-04:00 Europe/Brussels", "none")
		n := e.rules(t)
		f.want(e.ctlIn("y\n", create("human", "--window-from", "22:00", "--window-until", "04:00", "--window-zone", "Mars/Olympus")...), 1, "validation-failed")
		if e.rules(t) != n {
			t.Errorf("a refused window wrote a rule")
		}
	})

	t.Run("list and show", func(t *testing.T) {
		in.set(nil, nil)
		f.want(e.ctl(append(h, "rule", "list", "--cluster", "lab-a")...), 0, "STATE", "Active", "Apply without a reboot", "worker-1", "workers, labels", rule)
		f.want(e.ctl(append(h, "rule", "list")...), 0, "CLUSTER", "lab-a", rule)
		f.want(e.ctl(append(h, "rule", "list", "--cluster", e.s.cluster, "--state", "revoked")...), 0, "None found.")
		f.want(e.ctl("--context", "publisher", "rule", "show", rule), 0, "Rule "+rule, "BWSYNTH labels", "(warden)", "Approved content",
			"the cluster's own", "Identifiers", e.s.cluster)
		r := e.ctl(append(h, "rule", "list", "-o", "json", "--all")...)
		var page struct{ Items []struct{ ID string } }
		// The rule, the 24 h rule and the windowed rule.
		if f.want(r, 0); json.Unmarshal([]byte(r.out), &page) != nil || len(page.Items) != 3 {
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
		// 403: a person below warden, and an automation token.
		f.want(e.ctlIn("y\n", create("publisher")...), 1, "403", "(forbidden)", "Needs one of the roles [warden admin].")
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

	t.Run("a server below the minimum revision", func(t *testing.T) {
		in.set(nil, func(r *http.Response) {
			if strings.HasSuffix(r.Request.URL.Path, "/server") {
				revisionAt(r, 24)
			}
		})
		for _, args := range [][]string{append(h, "rule", "list"), append(h, "rule", "show", rule), create("human"), append(h, "rule", "revoke", rule, "--reason", "r")} {
			f.want(e.ctlIn("y\n", args...), 1, "API revision 24", "needs revision 44 or later")
		}
		for _, q := range in.requests() {
			if q != "GET /api/v1/server" && q != "GET /api/v1/identity" {
				t.Errorf("below the minimum: %s", q)
			}
		}
	})

	t.Run("an unknown outcome of create is repeated exactly", func(t *testing.T) {
		var s sent
		before := e.rules(t)
		in.set(s.posting(func(_ int, w http.ResponseWriter, r *http.Request) { in.commit(w, r) }), workerRole)
		r := e.ctlIn("y\n", create("human")...)
		f.want(r, 3, "outcome unknown", "rule list --cluster", "To repeat exactly this request, run:")
		m := repeatCommand.FindStringSubmatch(r.err)
		if m == nil {
			t.Fatalf("no command to repeat in:\n%s", r.err)
		}
		args := shellWords(m[1])
		if slices.Contains(args, "--release") || slices.Contains(args, "--composed-by") {
			t.Errorf("the repeat reads a release again: %q", args)
		}
		in.set(nil, nil)
		again := e.ctlIn("y\n", args...)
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
		f.want(e.ctlIn("y\n", "--context", "publisher", "rule", "revoke", rule, "--reason", "BWSYNTH"), 1, "403", "Needs one of the roles [warden admin].")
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

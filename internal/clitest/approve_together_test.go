package clitest

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// actID is an act ID in the CLI's output.
var actID = regexp.MustCompile(`\bact_[a-z2-7]{26}\b`)

// TestApproveTogether is the client journey of ginsys/bronzeward#1509 through bronzewardctl against one server
// holding two clusters: approve shows the plans of both clusters, sends nothing on an n, and on a y records one
// approval for each in one act and, with --start, starts the apply of the plan that has one.
func TestApproveTogether(t *testing.T) {
	a := newPlanEnv(t)
	b := a.addCluster(t, secondCluster)
	f := a.f
	h := []string{"--context", "human"}
	pa := planID.FindString(a.ctl(a.create("adopt")...).out)
	pb := planID.FindString(b.ctl(b.create("apply-config")...).out)
	if pa == "" || pb == "" {
		t.Fatalf("the plans of the two clusters are %q and %q", pa, pb)
	}
	acts := f.actCount()
	together := func(plans ...string) (n int, acts int) {
		if err := f.db.QueryRow(`SELECT count(*), count(DISTINCT act) FROM approval WHERE plan = ANY($1)`, plans).Scan(&n, &acts); err != nil {
			t.Fatal(err)
		}
		return n, acts
	}

	// Both clusters' plans are shown, with the prediction; an n sends nothing.
	r := a.ctlIn("n\n", append(h, "approve", "--all")...)
	f.want(r, 2, "Plan "+pa, "Plan "+pb, "Self-approval  predicted: ", "Approve them? [y/N]", "stopped: the answer is not y or yes; nothing was sent")
	if n, _ := together(pa, pb); n != 0 || f.actCount() != acts {
		t.Errorf("an n recorded %d approvals and %d acts", n, f.actCount()-acts)
	}
	if state, _ := a.planState(t, pa); state != "proposed" {
		t.Errorf("plan %s is %s after an n", pa, state)
	}

	// A plan named twice is one plan: the question counts two plans, not three.
	r = a.ctlIn("n\n", append(h, "approve", pa, pa, pb)...)
	f.want(r, 2, "approval of these 2 plans as you", "nothing was sent")
	if strings.Contains(r.err, "these 3 plans") {
		t.Errorf("a plan named twice was counted twice:\n%s", r.err)
	}

	// A cluster that is not named is not approved, and a name that is none is refused before anything is sent.
	f.want(a.ctlIn("y\n", append(h, "approve", "--cluster", "no-such-cluster")...), 2, "no readable cluster has that name or ID; nothing was sent")
	f.want(a.ctlIn("y\n", append(h, "approve", "--all", pa)...), 2, "approve takes plans, or --cluster <a,b>, or --all, one of them; nothing was sent")

	// A y approves both in one act, and --start starts the apply that has one.
	r = a.ctlIn("y\n", append(h, "approve", "--cluster", firstCluster.name+","+secondCluster.name, "--start")...)
	f.want(r, 0, "Approved 2 plans in one act (act_", pa+": approval apr_", pb+": approval apr_", pa+": an adoption sends nothing", pb+": apply started.")
	if actID.FindString(r.out) == "" {
		t.Errorf("the answer names no act:\n%s", r.out)
	}
	if n, acts := together(pa, pb); n != 2 || acts != 1 {
		t.Errorf("the two plans hold %d approvals in %d acts; want 2 in 1", n, acts)
	}
	if got := f.actCount() - acts; got < 1 {
		t.Errorf("the act count moved by %d", got)
	}
	if _, approval := a.planState(t, pa); approval == "" {
		t.Errorf("plan %s has no approval", pa)
	}
	if !strings.Contains(r.out, "apply started") {
		t.Errorf("no apply started:\n%s", r.out)
	}
}

// TestApproveTogetherStartsInsideAWindow is criterion 5 of ginsys/bronzeward#1514 for the command that approves several
// plans: with --start --from --until each approved apply gets the same window, which the question shows before it
// and the server records; the flags without --start, one flag alone and an empty one send nothing.
func TestApproveTogetherStartsInsideAWindow(t *testing.T) {
	a := newPlanEnv(t)
	b := a.addCluster(t, secondCluster)
	f := a.f
	h := []string{"--context", "human"}
	pa := planID.FindString(a.ctl(a.create("adopt")...).out)
	pb := planID.FindString(b.ctl(b.create("apply-config")...).out)
	if pa == "" || pb == "" {
		t.Fatalf("the plans of the two clusters are %q and %q", pa, pb)
	}
	from, until := time.Now().Add(time.Hour).UTC().Truncate(time.Second), time.Now().Add(2*time.Hour).UTC().Truncate(time.Second)
	win := []string{"--from", from.Format(time.RFC3339), "--until", until.Format(time.RFC3339)}
	acts := f.actCount()
	for _, args := range [][]string{
		append([]string{"approve", "--all"}, win...),
		{"approve", "--all", "--start", "--from", from.Format(time.RFC3339)},
		{"approve", "--all", "--start", "--from", "", "--until", ""},
		{"approve", "--all", "--start", "--from", until.Format(time.RFC3339), "--until", from.Format(time.RFC3339)},
	} {
		r := a.ctlIn("y\n", append(h, args...)...)
		if r.code == 0 {
			t.Errorf("%v succeeded:\n%s", args, r.err)
		}
		if f.actCount() != acts {
			t.Fatalf("%v recorded acts", args)
		}
	}

	r := a.ctlIn("y\n", append(append(h, "approve", "--all", "--start"), win...)...)
	f.want(r, 0, "Window: the controller commits each apply-config plan only from ", "this window does not apply to it.", "Approved 2 plans in one act (act_", pa+": an adoption sends nothing", pb+": apply started; the controller commits it only from ")
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM apply_start s JOIN approval a ON a.id = s.approval WHERE a.plan = $1 AND s.window_from = $2 AND s.window_until = $3`, pb, from, until).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("plan %s has %d starts with the window %s to %s, want 1", pb, n, from, until)
	}
}

// TestApproveTogetherRepeatsAfterALostAnswer: the server commits the act and every answer is lost, so the command
// sets the write aside and prints how to repeat it. That line names the plans the act sent, whatever chose them, since
// the proposed plans --all chose are approved by now; and repeated with them, the command sends the same plans under
// the same key and shows the server's recorded answer, with no second act (ginsys/bronzeward#1509, criterion 5).
func TestApproveTogetherRepeatsAfterALostAnswer(t *testing.T) {
	a := newPlanEnv(t)
	b := a.addCluster(t, secondCluster)
	f := a.f
	h := []string{"--context", "human"}
	pa := planID.FindString(a.ctl(a.create("adopt")...).out)
	pb := planID.FindString(b.ctl(b.create("apply-config")...).out)
	if pa == "" || pb == "" {
		t.Fatalf("the plans of the two clusters are %q and %q", pa, pb)
	}
	var s sent
	a.in.set(s.posting(func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 0 {
			a.in.commit(w, r)
			return
		}
		problem(w, http.StatusServiceUnavailable, "dependency-unavailable", "")
	}), nil)
	acts := f.actCount()
	r := a.ctlIn("y\n", append(h, "approve", "--all")...)
	f.want(r, 3, "outcome unknown: an attempt may have committed")
	m := repeatCommand.FindStringSubmatch(r.err)
	if m == nil || !strings.Contains(m[1], pa) || !strings.Contains(m[1], pb) || strings.Contains(m[1], "--all") {
		t.Errorf("the repeat line does not name both plans and nothing that chose them:\n%s", r.err)
	}
	if n := f.actCount() - acts; n != 1 {
		t.Fatalf("%d acts recorded by the lost answer, want 1", n)
	}

	// The operator runs exactly the printed line: the plans read as approved or committed now, and are sent all the same.
	a.in.set(s.posting(func(_ int, w http.ResponseWriter, r *http.Request) { a.in.proxy.ServeHTTP(w, r) }), nil)
	r = a.ctlIn("y\n", shellWords(m[1])...)
	f.want(r, 0, "Approved 2 plans in one act (act_")
	if n := f.actCount() - acts; n != 1 {
		t.Errorf("%d acts recorded after the repeat, want 1", n)
	}
}

// The line that repeats a lost act carries the window of its starts as UTC instants, never the local times that were typed: the
// line is read in another time zone as often as not, and the same words must name the same window.
func TestApproveTogetherRepeatLineCarriesTheWindowInUTC(t *testing.T) {
	a := newPlanEnv(t)
	h := []string{"--context", "human"}
	if planID.FindString(a.ctl(a.create("adopt")...).out) == "" {
		t.Fatal("no plan")
	}
	var s sent
	a.in.set(s.posting(func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 0 {
			a.in.commit(w, r) // the first attempt commits, and its answer is lost
			return
		}
		problem(w, http.StatusServiceUnavailable, "dependency-unavailable", "")
	}), nil)
	r := a.ctlIn("y\n", append(h, "approve", "--all", "--start", "--from", "2030-01-02 03:04", "--until", "2030-01-02 05:06")...)
	a.f.want(r, 3, "outcome unknown")
	m := repeatCommand.FindStringSubmatch(r.err)
	if m == nil || !regexp.MustCompile(`--from '?\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ'? --until '?\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ'?`).MatchString(m[1]) || strings.Contains(m[1], "2030-01-02 03:04") {
		t.Errorf("the repeat line does not carry the window as UTC instants:\n%s", r.err)
	}
}

// TestApproveTogetherRepeatsAnActOfOnePlan: an act that sent one plan is still an act. Its repeat line names the plan and
// keeps the route of the act, so the server answers from its record under the key. (The repeat of the single-plan
// command, which has its own route, is the AMB cases of approvals_test.go.)
func TestApproveTogetherRepeatsAnActOfOnePlan(t *testing.T) {
	a := newPlanEnv(t)
	f := a.f
	h := []string{"--context", "human"}
	pa := planID.FindString(a.ctl(a.create("adopt")...).out)
	if pa == "" {
		t.Fatal("no plan was created")
	}
	var s sent
	a.in.set(s.posting(func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 0 {
			a.in.commit(w, r)
			return
		}
		problem(w, http.StatusServiceUnavailable, "dependency-unavailable", "")
	}), nil)
	acts := f.actCount()
	r := a.ctlIn("y\n", append(h, "approve", "--all")...)
	f.want(r, 3, "outcome unknown: an attempt may have committed")
	m := repeatCommand.FindStringSubmatch(r.err)
	if m == nil || !strings.Contains(m[1], pa) || strings.Contains(m[1], "--all") {
		t.Fatalf("the repeat line does not name the plan and nothing that chose it:\n%s", r.err)
	}
	a.in.set(s.posting(func(_ int, w http.ResponseWriter, r *http.Request) { a.in.proxy.ServeHTTP(w, r) }), nil)
	r = a.ctlIn("y\n", shellWords(m[1])...)
	f.want(r, 0, "Approved 1 plan in one act (act_")
	if n := f.actCount() - acts; n != 1 {
		t.Errorf("%d acts recorded after the repeat, want 1", n)
	}
}

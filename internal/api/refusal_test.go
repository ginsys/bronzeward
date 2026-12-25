package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/role"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos"
)

// A node that refuses a document of a known kind ends the operation rejected after that one answer,
// its cause naming the kind and nothing else the node said, and the next machine of the cluster can
// start. The control, a refusal of a kind this build does not register, leaves the operation
// unresolved and the cluster's rollout held (execution-recovery.md §5.1).
func TestExecutorNodeRefusal(t *testing.T) {
	t.Parallel()
	const said = "node-words-4Zd"
	for _, c := range []struct {
		name, kind, state string
		held              bool
	}{
		{"a known kind", "UserVolumeConfig", "rejected", false},
		{"an unknown kind (control)", "NoSuchConfig", "unresolved", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			xe := newExecEnv(t)
			xe.node.RefuseApply("1 error occurred:\n\t* " + c.kind + "/cache: unsupported volume type \"" + said + "\"\n\n")
			life, stop := context.WithCancel(t.Context())
			idle := make(chan struct{})
			a := xe.executor(t, life, idle, options{})
			a.startExecutor()
			stopped := false
			defer func() {
				if !stopped {
					stopping(a, stop)
				}
			}()
			waitIdle(t, idle, 1)
			xe.approveThrough(t, a)
			until(t, a, idle, "the refusal is recorded", func() bool { return xe.opState(t) == c.state })
			stopping(a, stop)
			stopped = true

			if n := count(t, xe.db, `SELECT count(*) FROM attempt`); n != 1 || len(xe.node.AppliedRequests()) != 1 {
				t.Fatalf("%d attempts and %d requests; want one of each", n, len(xe.node.AppliedRequests()))
			}
			if c.state == "rejected" {
				want := "the node refused the " + c.kind + " document as invalid, which precedes any mutation"
				if n := count(t, xe.db, `SELECT count(*) FROM operation WHERE plan = $1 AND error->>'cause' = $2`, xe.pid, want); n != 1 {
					t.Fatalf("the operation's error does not say %q", want)
				}
			}
			// Nothing else the node said is stored: the response, the timeline and the operation.
			if n := count(t, xe.db, `SELECT (SELECT count(*) FROM attempt_response r WHERE r::text LIKE '%' || $1 || '%')
				+ (SELECT count(*) FROM machine_event e WHERE e::text LIKE '%' || $1 || '%')
				+ (SELECT count(*) FROM operation o WHERE o::text LIKE '%' || $1 || '%')`, said); n != 0 {
				t.Fatalf("%d rows hold the node's text", n)
			}

			xe.second(t)
			xe.evidence(t, xe.plan2, nil)
			_, err := xe.a.commitPlan(context.Background(), xe.plan2)
			if !c.held {
				if err != nil {
					t.Fatalf("the next machine of the cluster: %v", err)
				}
				return
			}
			var refused *commitRefused
			if !errors.As(err, &refused) || refused.Comparison != "5" {
				t.Fatalf("the next machine of the cluster: %v; want comparison 5", err)
			}
		})
	}
}

// refusalFromNode is the response the sender classifies from a stand-in node's refusal of message.
func refusalFromNode(t *testing.T, message string) talos.Response {
	t.Helper()
	xe := newExecEnv(t)
	xe.node.RefuseApply(message)
	cert, cause, err := xe.a.certFor(t.Context(), xe.cluster, role.Admin, time.Minute)
	if err != nil {
		t.Fatal(cause, err)
	}
	to := node{}
	if err := xe.db.QueryRow(`SELECT m.smbios_uuid::text, c.talos_cluster_id FROM machine m
		JOIN cluster c ON c.id = m.cluster WHERE m.id = $1`, xe.machine).Scan(&to.smbiosUUID, &to.clusterID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	resp := xe.a.send(ctx, cert, attempted{Route: xe.node.Endpoint, Node: to}, provider.NewArtifact([]byte(standInConfig)))
	if n := len(xe.node.AppliedRequests()); n != 1 {
		t.Fatalf("%d requests at the node, class %s; want one", n, resp.Class)
	}
	return resp
}

// An operation that was already unclassified is not reclassified: a later attempt's recognised
// refusal is recorded, so nothing more is retried however many attempts are left, and the
// operation ends failed at a completion observation, not rejected.
func TestRefusedRetryEndsFailed(t *testing.T) {
	t.Parallel()
	ae := newAttemptEnv(t, "")
	mustExec(t, ae.db, `ALTER TABLE plan DISABLE TRIGGER immutable_rows`)
	mustExec(t, ae.db, `UPDATE plan SET max_attempts = 5 WHERE id = $1`, ae.pid)
	mustExec(t, ae.db, `ALTER TABLE plan ENABLE TRIGGER immutable_rows`)
	next, _ := ae.classified(t)
	att, err := next.recordAttempt(context.Background(), ae.op, 2)
	if err != nil {
		t.Fatal(err)
	}
	// The classifier's own answer, so that a refusal it stopped recognising fails here too.
	resp := refusalFromNode(t, "1 error occurred:\n\t* UserVolumeConfig/cache: unsupported volume type\n\n")
	if resp.Class != talos.ClassRejected {
		t.Fatalf("the node's refusal classified %s; want rejected", resp.Class)
	}
	if r, err := next.recordResponse(context.Background(), att.Attempt, resp); err != nil || r.State != "unresolved" {
		t.Fatalf("the refusal of the retry: %+v %v", r, err)
	}
	var before []byte
	if err := ae.db.QueryRow(`SELECT expected_digest FROM plan WHERE id = $1`, ae.pid).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ purpose, outcome, why string }{
		{"recovery", "pending", "an attempt was accepted or definitively rejected"},
		{"completion", "failed", ""},
	} {
		obs := ae.observed(t, func(o *cobs) { o.purpose, o.shift, o.digest = c.purpose, 2*settleWindow, before })
		r, err := next.settleOperation(context.Background(), ae.op, 2, obs)
		if err != nil {
			t.Fatal(err)
		}
		if r.Outcome != c.outcome || !strings.Contains(r.Cause, c.why) {
			t.Fatalf("a %s observation settled %+v; want %s, %q", c.purpose, r, c.outcome, c.why)
		}
	}
}

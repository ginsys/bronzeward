package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/talos"
)

// §10.6 "One lock covers a principal's grants": the acts of an admin, a freeze and an unfreeze read
// the actor's grants again after locking its principal too. In each case h-viewer's role comes from
// a stored admin grant alone, which is revoked while the request waits. The control is the same
// request by h-recovery, whom the mapping makes an admin: it succeeds, so the refusal came from the
// grant.
func TestStoredGrantReadAgainActs(t *testing.T) {
	// act is a route's environment and its request, by a token under a key.
	type act struct {
		e    *env
		api  *API
		call func(token, key string) call
	}
	post := func(path, body string) func(string, string) call {
		return func(token, key string) call {
			return call{method: "POST", path: prefix + path, token: token, key: key, body: body}
		}
	}
	// stopped is an attempt environment with a recorded attempt, in recovery mode.
	stopped := func(t *testing.T, more func(*attemptEnv)) (*attemptEnv, *API) {
		ae := newAttemptEnv(t, "")
		ae.sent(t)
		if more != nil {
			more(ae)
		}
		return ae, ae.enterStopped(t, time.Now().Add(-time.Minute))
	}
	// accounting is the body that accounts each machine on two recovery reads of it.
	accounting := func(t *testing.T, ae *attemptEnv, machines ...string) string {
		scopes := make([]string, len(machines))
		for i, m := range machines {
			start, end := ae.recoveryRead(t, m, 5*time.Minute, "rv1"), ae.recoveryRead(t, m, 6*time.Minute, "rv1")
			scopes[i] = fmt.Sprintf(`{"machine":%q,"start":%q,"end":%q}`, m, start, end)
		}
		return `{"scopes":[` + strings.Join(scopes, ",") + `]}`
	}
	// accounted is a mark environment whose second machine, which no restored operation holds, is
	// accounted, with a controller that reads it as recorded.
	accounted := func(t *testing.T) (*markEnv, string, *API) {
		ae, r := stopped(t, func(ae *attemptEnv) { ae.second(t) })
		body := accounting(t, ae, ae.machine, ae.machine2)
		if rec := ae.account(r, "accounted", body); rec.Code != 201 {
			t.Fatalf("accounting: %d %s", rec.Code, rec.Body)
		}
		me := &markEnv{attemptEnv: ae, x: &fakeExecutor{}}
		me.report(me.recordedIdentity(t, ae.machine2))
		return me, ae.machine2, me.controller(t)
	}
	frozenMachine := func(t *testing.T) (*env, string) {
		e := newEnv(t, options{})
		return e, e.endpointMachine(e.human("h-importer"))
	}
	for _, c := range []struct {
		name  string
		build func(t *testing.T) act
	}{
		{"an identity revocation", func(t *testing.T) act {
			e := newEnv(t, options{})
			return act{e, e.api, post("/identity-revocations",
				`{"iss":"`+e.iss.URL+`","sub":"h-author","reason":"left"}`)}
		}},
		{"a recovery entry", func(t *testing.T) act {
			e := newEnv(t, options{})
			var entered atomic.Int32
			return act{e, recoveryStart(t, e, &entered), post(entryPattern, entryBodyText)}
		}},
		{"a recovery exit", func(t *testing.T) act {
			ae, r := stopped(t, nil)
			mustExec(t, ae.db, `UPDATE machine SET scope_state = 'released'`)
			return act{ae.env, r, post("/recovery/exits", `{"facts":{"note":"every scope released"}}`)}
		}},
		{"a scope accounting", func(t *testing.T) act {
			ae, r := stopped(t, nil)
			return act{ae.env, r, post("/recovery/accountings", accounting(t, ae, ae.machine))}
		}},
		{"a scope mark", func(t *testing.T) act {
			me, m, ctl := accounted(t)
			return act{me.env, ctl, post("/recovery/scopes/"+m+"/marks", `{"facts":{"note":"after the restore"}}`)}
		}},
		{"a scope release", func(t *testing.T) act {
			me, m, ctl := accounted(t)
			if rec := me.mark(ctl, m, "ready"); rec.Code != 201 {
				t.Fatalf("mark: %d %s", rec.Code, rec.Body)
			}
			return act{me.env, ctl, post("/recovery/scopes/"+m+"/releases", `{"facts":{"note":"marked ready"}}`)}
		}},
		{"a takeover", func(t *testing.T) act {
			ae := newAttemptEnv(t, "")
			next := observer(t, ae.env, &fakeExecutor{}, options{})
			return act{ae.env, next, post("/operations/"+ae.op+"/takeovers", `{"generation":1,"reason":"the controller was lost"}`)}
		}},
		{"an attempt's accounting", func(t *testing.T) act {
			ae := newAttemptEnv(t, "")
			att := ae.sent(t)
			if _, err := ae.a.recordResponse(context.Background(), att.Attempt, answer(talos.ClassTransport)); err != nil {
				t.Fatal(err)
			}
			next := ae.takenOverBy(t)
			start := ae.observed(t, func(c *cobs) { c.purpose, c.shift = "recovery", settleWindow })
			end := ae.observed(t, func(c *cobs) { c.purpose, c.shift, c.resource = "recovery", settleWindow+time.Minute, "rv2" })
			return act{ae.env, next, post("/operations/"+ae.op+"/attempts/"+att.Attempt+"/accountings",
				fmt.Sprintf(`{"start":%q,"end":%q,"facts":{"explanation":"the abandoned apply landed"}}`, start, end))}
		}},
		{"a resolution", func(t *testing.T) act {
			ae := newAttemptEnv(t, "")
			next := observer(t, ae.env, &fakeExecutor{}, options{})
			if _, err := next.takeOver(context.Background(), ae.op, 1, "controller-start"); err != nil {
				t.Fatal(err)
			}
			return act{ae.env, next, post("/operations/"+ae.op+"/resolutions", `{"to":"cancelled","reason":"nothing sent"}`)}
		}},
		{"a grant's writing", func(t *testing.T) act {
			e := newEnv(t, options{})
			return act{e, e.api, post("/grants", e.grantFor("h-author", `"role":"viewer","installation":true,"reason":"reads"`))}
		}},
		{"a grant's revocation", func(t *testing.T) act {
			e := newEnv(t, options{})
			g := e.grant("h-author", "publisher")
			return act{e, e.api, post("/grants/"+g+"/revocations", `{"reason":"no longer needed"}`)}
		}},
		{"a freeze", func(t *testing.T) act {
			e, m := frozenMachine(t)
			return act{e, e.api, post("/machines/"+m+"/freezes", `{"reason":"hold"}`)}
		}},
		{"an unfreeze", func(t *testing.T) act {
			e, m := frozenMachine(t)
			if rec := e.do(e.api, scopeAct(e.human("h-author"), "k-freeze-first-012345", "freezes", m, `{"reason":"hold"}`)); rec.Code != 201 {
				t.Fatalf("freeze: %d %s", rec.Code, rec.Body)
			}
			return act{e, e.api, post("/machines/"+m+"/unfreezes", `{"reason":"release"}`)}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			x := c.build(t)
			who := x.e.principalOf("h-viewer")
			g, token := x.e.grant("h-viewer", "admin"), x.e.human("h-viewer")
			rec := x.e.raced("h-viewer", g, func() *httptest.ResponseRecorder { return x.e.do(x.api, x.call(token, "k-grant-raced-012345")) })
			wantProblem(t, rec, http.StatusForbidden, "forbidden")
			if n := count(t, x.e.db, `SELECT count(*) FROM act WHERE principal = $1 AND via = 'api'`, who); n != 0 {
				t.Fatalf("%d acts after the refusal", n)
			}
			if rec := x.e.do(x.api, x.call(x.e.human("h-recovery"), "k-grant-control-0123")); rec.Code/100 != 2 {
				t.Fatalf("control: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

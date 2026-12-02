package client

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// TestConfirmWithoutViewer: a credential that may not read GET /recovery (it holds no viewer on the
// whole installation, §10.6) still has its epoch confirmed, by GET /identity, in the three places
// the client confirms it: before a first send that has seen no epoch, before an operator's repeat,
// and before each repeat of an ambiguous write (§8.4 item 3).
func TestConfirmWithoutViewer(t *testing.T) {
	const e1 = "ep_BWSYNTH-1"
	okPost := func(_ int, w http.ResponseWriter, _ *http.Request) { created(w) }
	repeatOf := func(epoch string) *Repeat {
		return &Repeat{Key: "BWSYNTH-aaaaaaaaaaaaaaa", Epoch: epoch, Principal: "svc_BWSYNTH"}
	}
	t.Run("an operator's repeat", func(t *testing.T) {
		f := &fake{epoch: e1, noViewer: true, post: okPost}
		c, _, _ := writeClient(t, f, e1)
		w := clusterWrite()
		w.Repeat = repeatOf(e1)
		if _, err := c.Send(w); err != nil {
			t.Fatalf("the repeat was not sent: %v", err)
		}
		// The principal read, then the confirming read, both GET /identity.
		want := []string{"GET /api/v1/identity", "GET /api/v1/identity", "GET /api/v1/server", "POST /api/v1/clusters"}
		if got := f.requests(); !slices.Equal(got, want) {
			t.Errorf("requests %v, want %v", got, want)
		}
	})
	t.Run("the repeat of an ambiguous write", func(t *testing.T) {
		f := &fake{epoch: e1, noViewer: true, post: func(n int, w http.ResponseWriter, _ *http.Request) {
			if n == 1 {
				drop(w)
				return
			}
			created(w)
		}}
		c, _, _ := writeClient(t, f, e1)
		if _, err := c.Send(clusterWrite()); err != nil {
			t.Fatalf("the write was set aside: %v", err)
		}
		want := []string{"GET /api/v1/identity", "GET /api/v1/server", "POST /api/v1/clusters", "GET /api/v1/identity", "POST /api/v1/clusters"}
		if got := f.requests(); !slices.Equal(got, want) {
			t.Errorf("requests %v, want %v", got, want)
		}
	})
	t.Run("a first send that has seen no epoch", func(t *testing.T) {
		// No answer before the confirming read shows an epoch: the principal read (the first GET /identity) and GET /server show none.
		f := &fake{epoch: e1, noViewer: true, post: okPost, pathEpoch: map[string]string{"/api/v1/server": ""},
			identity: func(n int) string {
				if n == 1 {
					return ""
				}
				return e1
			}}
		c, _, _ := writeClient(t, f, "")
		if _, err := c.Send(clusterWrite()); err != nil {
			t.Fatalf("the write was not sent: %v", err)
		}
		want := []string{"GET /api/v1/identity", "GET /api/v1/server", "GET /api/v1/identity", "POST /api/v1/clusters"}
		if got := f.requests(); !slices.Equal(got, want) {
			t.Errorf("requests %v, want %v", got, want)
		}
		if p := f.postsSeen(); len(p) != 1 || p[0].Header.Get("Bronzeward-Expected-Epoch") != e1 {
			t.Errorf("posts %v, want one under %s", p, e1)
		}
	})
	t.Run("a credential with no role has its repeat sent, and the server refuses it", func(t *testing.T) {
		f := &fake{epoch: e1, noViewer: true, post: func(_ int, w http.ResponseWriter, _ *http.Request) {
			problemAnswer(w, http.StatusForbidden, "forbidden", `,"roles":["author"]`)
		}}
		c, notices, _ := writeClient(t, f, e1)
		w := clusterWrite()
		w.Repeat = repeatOf(e1)
		_, err := c.Send(w)
		var u *Unknown
		if !errors.As(err, &u) || !strings.Contains(err.Error()+notices.String(), "403 BWSYNTH (forbidden)") || len(f.postsSeen()) != 1 {
			t.Errorf("err %v after %d posts; want the repeat sent once and the 403 shown", err, len(f.postsSeen()))
		}
	})
}

// TestRecoveryModeIsTheLatestAnswers: what status says of a person who may not read GET /recovery is the
// recovery mode the latest authenticated answer carried, so a recovery exit, which keeps the epoch,
// turns it off, while the banner's flag stays on for the command (§9.1, §8.5).
func TestRecoveryModeIsTheLatestAnswers(t *testing.T) {
	f := &fake{epoch: "ep_BWSYNTH-1", modeOn: func(n int) bool { return n == 1 }}
	c, notices, _ := writeClient(t, f, "ep_BWSYNTH-1")
	if _, err := c.Get("/clusters"); err != nil || !c.RecoveryMode() {
		t.Fatalf("first answer in recovery mode: err %v, RecoveryMode %t; want it on", err, c.RecoveryMode())
	}
	if _, err := c.Get("/clusters"); err != nil || c.RecoveryMode() {
		t.Errorf("second answer without the mode: err %v, RecoveryMode %t; want it off", err, c.RecoveryMode())
	}
	// The banner's flag is the other property: it stays on once an answer carried the mode, and the banner
	// is shown once per command, whenever it is asked for again.
	if !c.recovery {
		t.Error("a later answer without the mode cleared the banner's flag")
	}
	c.banner()
	if n := strings.Count(notices.String(), "RECOVERY MODE is on"); n != 1 {
		t.Errorf("the banner was shown %d times, want once:\n%s", n, notices)
	}
}

// TestConfirmDecidesAsGetRecoveryDid: for a credential that reads both routes, the confirming read
// decides as GET /recovery did, since both name the epoch of one installation-state read (§9.1): a
// repeat goes out when it shows the reference epoch and is refused, nothing sent, when it shows another.
func TestConfirmDecidesAsGetRecoveryDid(t *testing.T) {
	const e1, e2 = "ep_BWSYNTH-1", "ep_BWSYNTH-2"
	for _, tc := range []struct{ name, now string }{{"the epoch is the reference epoch", e1}, {"the epoch moved", e2}} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{epoch: tc.now, post: func(_ int, w http.ResponseWriter, _ *http.Request) { created(w) }}
			c, _, _ := writeClient(t, f, e1)
			w := clusterWrite()
			w.Repeat = &Repeat{Key: "BWSYNTH-aaaaaaaaaaaaaaa", Epoch: e1, Principal: "svc_BWSYNTH"}
			_, err := c.Send(w)
			// What GET /recovery shows, read after the decision, on the same server state.
			r, rerr := c.Get("/recovery")
			if rerr != nil {
				t.Fatal(rerr)
			}
			sent := r.Header.Get("Bronzeward-Epoch") == e1
			if sent != (err == nil) || sent != (len(f.postsSeen()) == 1) {
				t.Errorf("GET /recovery shows %s; the repeat's err %v after %d posts, want it sent only when that is %s", r.Header.Get("Bronzeward-Epoch"), err, len(f.postsSeen()), e1)
			}
			if !sent && !errors.As(err, new(RefusedRepeat)) {
				t.Errorf("err %v, want a refused repeat", err)
			}
		})
	}
}

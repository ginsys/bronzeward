package main

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/ginsys/bronzeward/internal/client"
)

// labContext is the selected context of a test that calls a function directly, without a run.
var labContext = &client.Context{Name: "lab"}

// otherCurrent makes another context current, so that a command reaches lab only where it names it.
func otherCurrent(t *testing.T) {
	t.Helper()
	if err := client.UpdateConfig(func(c *client.Config) error {
		c.Contexts = append(c.Contexts, client.Context{Name: "other", Server: "http://127.0.0.1:1",
			Credential: "automation", Automation: &client.Automation{TokenFile: "/nonexistent"}})
		c.Current = "other"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A command printed for the person to run next names the context the run selected, so that it reaches the
// same server whatever context is current when it is pasted.
func TestPrintedCommandsNameTheRunsContext(t *testing.T) {
	t.Run("cluster discover with no context configured names none", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("BRONZEWARD_CONTEXT", "")
		c := discoverFixture(t, twoMembers, nil)
		code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file)
		if want := "  bronzewardctl cluster add --name <name> "; code != 0 || !strings.Contains(out, want) {
			t.Errorf("exit %d, stdout lacks %q\nstdout %q\nstderr %q", code, want, out, errOut)
		}
	})

	// Commands without the context named would reach the current one, another server than the person meant.
	t.Run("cluster discover names a named context that does not exist", func(t *testing.T) {
		automationContext(t, "http://127.0.0.1:1")
		c := discoverFixture(t, twoMembers, nil)
		code, out, errOut := runCtl(t, "--context", "missing", "cluster", "discover", "--talosconfig", c.file)
		if want := "  bronzewardctl --context 'missing' cluster add "; code != 0 || !strings.Contains(out, want) {
			t.Errorf("exit %d, stdout lacks %q\nstdout %q\nstderr %q", code, want, out, errOut)
		}
	})

	// A composite run opens a client for more than one step. A context made current in another shell
	// between two of them moves no later request of the run.
	t.Run("a composite run stays on the context it started with", func(t *testing.T) {
		f := adoptChainServer(t)
		var once sync.Once
		f.rec.fake = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/identity" {
				once.Do(func() { otherCurrent(t) })
			}
			f.ServeHTTP(w, r)
		})
		code, out, errOut := runDrift(t, "drift", "adopt", "mch_BWSYNTH", "--draft", "drf_BWSYNTH")
		if got, want := f.plan.took(), "bronzewardctl --context 'lab' approve 'pln_BWSYNTH'"; code != 0 || len(got) != 1 || !strings.Contains(out, want) {
			t.Errorf("exit %d, plan sent %q, stdout lacks %q\nstdout %q\nstderr %q", code, got, want, out, errOut)
		}
	})

	t.Run("after a refusal", func(t *testing.T) {
		f := applyServer(t)
		f.adoptPlan = true
		otherCurrent(t)
		setStdin(t, "y\n")
		_, out, errOut := runCtl(t, "--context", "lab", "apply", "rel_BWSYNTH", "--all")
		if want := "open it with bronzewardctl --context 'lab' plan show 'pln_prepared'"; !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q\nstdout %q\nstderr %q", want, out, errOut)
		}
	})

	t.Run("after a success", func(t *testing.T) {
		f := planServer(t)
		f.set(func(f *planFake) {
			f.post = func(w http.ResponseWriter, _ string) {
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, approvalJSON, f.drift != "")
			}
		})
		otherCurrent(t)
		setStdin(t, "y\n")
		code, out, errOut := runCtl(t, "--context", "lab", "approve", "pln_BWSYNTH")
		if want := "a warden starts the apply: bronzewardctl --context 'lab' plan apply 'pln_BWSYNTH'"; code != 0 || !strings.Contains(out, want) {
			t.Errorf("exit %d, stdout lacks %q\nstdout %q\nstderr %q", code, want, out, errOut)
		}
	})

	t.Run("the next command, context from the variable", func(t *testing.T) {
		e := newOnboard(t)
		e.api.pauseFirst = true
		otherCurrent(t)
		t.Setenv("BRONZEWARD_CONTEXT", "lab")
		code, out, errOut := e.run("--review")
		if want := "bronzewardctl --context 'lab' import review "; code != 0 || !strings.Contains(out, want) {
			t.Errorf("exit %d, stdout lacks %q\nstdout %q\nstderr %q", code, want, out, errOut)
		}
	})
}

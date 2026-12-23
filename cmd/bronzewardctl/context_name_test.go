package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ginsys/bronzeward/internal/client"
)

// TestContextAddRefusesANameThatCannotBePasted: every command that bronzewardctl prints to run next
// names the context, escaped where it holds a character that does not print as itself, so a pasted
// command would not find the context. context add refuses such a name; a contexts file that holds
// one already keeps working (ginsys/bronzeward#1312).
func TestContextAddRefusesANameThatCannotBePasted(t *testing.T) {
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer live.Close()
	automationContext(t, live.URL)
	has := func(name string) bool {
		cfg, err := client.LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Find(name) != nil
	}
	for _, c := range []struct{ name, shown, drop string }{
		{"a\x1bb", `a\x1bb`, `\x1b`},
		{"a\x7fb", `a\x7fb`, `\x7f`},
		{"a\u0085b", `a\x85b`, `\x85`},
		{"a\u202eb", `a\u202eb`, `\u202e`},
		{"a\xffb", `a\xffb`, `\xff`},
		{"a\"\rb", `a\x22\x0db`, `\x0d`},
	} {
		code, out, errOut := runCtl(t, "context", "add", c.name, "--server", live.URL)
		want := `context name "` + c.shown + `": a printed command cannot hold ` + c.drop + `; give the name without it`
		if code != 2 || !strings.Contains(errOut, want) {
			t.Errorf("%q: exit %d, the output %q lacks %q", c.name, code, out+errOut, want)
		}
		noRawControl(t, c.shown, out+errOut)
		if has(c.name) {
			t.Errorf("%q: the refused context was written", c.name)
		}
	}
	// The name is refused before --from reads anything from the server.
	var asked atomic.Bool
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Store(true)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer from.Close()
	code, out, errOut := runCtl(t, "context", "add", "a\x1bb", "--from", from.URL)
	if code != 2 || !strings.Contains(errOut, `cannot hold \x1b`) || asked.Load() {
		t.Errorf("with --from: exit %d, the server was asked: %t, output %q", code, asked.Load(), out+errOut)
	}
	// A quotation mark, an apostrophe, a letter outside ASCII and U+FFFD itself paste as they are.
	for _, name := range []string{`a"b`, "a'b", "é", "a\ufffdb"} {
		ctl(t, "context", "add", name, "--server", live.URL)
		if !has(name) {
			t.Errorf("%q: the context was not written", name)
		}
	}
	// A contexts file that holds such a name already: it is listed, used and removed.
	const old = "a\x1bb"
	if err := client.UpdateConfig(func(cfg *client.Config) error {
		cfg.Contexts = append(cfg.Contexts, client.Context{Name: old, Server: live.URL, Credential: "automation"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wantIn(t, ctl(t, "context", "list"), `a\x1bb`)
	ctl(t, "context", "use", old)
	if cfg, err := client.LoadConfig(); err != nil || cfg.Current != old {
		t.Fatalf("after context use: %v, the current context is not %q", err, old)
	}
	ctl(t, "context", "remove", old)
	if has(old) {
		t.Errorf("%q: the context was not removed", old)
	}
}

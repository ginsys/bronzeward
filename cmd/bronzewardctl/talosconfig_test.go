package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
)

const tcCluster = "cl_TCSYNTH"

// tcFile is the file the fake hands out; its key is a planted marker no output may hold.
var tcFile = twoContextTalosconfig()

type tcPost struct{ key, body string }

// tcFake is the server of cluster talosconfig's tests.
type tcFake struct {
	mu        sync.Mutex
	posts     []tcPost
	revision  int
	endpoints string
	// answer replies to the n-th POST (from 1); nil is the 201.
	answer func(n int, w http.ResponseWriter, r *http.Request)
	// out is --out; early counts the requests that arrived before it stood there with mode 0600.
	out   string
	early int
	// all counts every request, whatever it asks.
	all int
	// restoreAfterList moves the epoch once the cluster list has been read, as a restore would.
	restoreAfterList, restored bool
}

func (f *tcFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.all++
	if st, err := os.Lstat(f.out); err != nil || st.Mode().Perm() != 0o600 {
		f.early++
	}
	f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	w.Header().Set("Bronzeward-Epoch", "ep_TC-1")
	w.Header().Set("Content-Type", "application/json")
	if f.restored {
		w.Header().Set("Bronzeward-Epoch", "ep_TC-2")
	}
	switch {
	case path == "/clusters" && f.restoreAfterList:
		f.restored = true
		fmt.Fprintf(w, `{"items":[{"id":%q,"name":"lab-a"}]}`, tcCluster)
	case path == "/server":
		fmt.Fprintf(w, `{"version":"TC","apiRevision":%d,"startMode":"normal"}`, f.revision)
	case path == "/identity":
		fmt.Fprint(w, `{"kind":"human","principal":"h_TC","roles":["warden"]}`)
	case path == "/clusters/"+tcCluster:
		fmt.Fprintf(w, `{"id":%q,"name":"lab-a"}`, tcCluster)
	case r.Method == http.MethodPost && path == "/clusters/"+tcCluster+"/talosconfigs":
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.posts = append(f.posts, tcPost{r.Header.Get("Idempotency-Key"), string(body)})
		n := len(f.posts)
		f.mu.Unlock()
		if f.answer != nil {
			f.answer(n, w, r)
			return
		}
		f.handOut(w)
	default:
		http.NotFound(w, r)
	}
}

func (f *tcFake) handOut(w http.ResponseWriter) {
	file, _ := json.Marshal(tcFile)
	w.WriteHeader(http.StatusCreated)
	fmt.Fprintf(w, `{"act":"act_TC","cluster":%q,"context":"lab-a","endpoints":%s,"epoch":"ep_TC-1","notAfter":"2026-12-20T03:00:00Z","serial":"0a1b","talosconfig":%s}`,
		tcCluster, f.endpoints, file)
}

func (f *tcFake) sent() []tcPost {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tcPost(nil), f.posts...)
}

func newTalosconfig(t *testing.T) (*tcFake, string) {
	t.Helper()
	f := &tcFake{revision: 40, endpoints: `["10.0.0.2:50000"]`}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	f.out = filepath.Join(t.TempDir(), "talosconfig")
	return f, f.out
}

func tcArgs(out string, extra ...string) []string {
	return append([]string{"cluster", "talosconfig", tcCluster, "--out", out}, extra...)
}

func noKey(t *testing.T, printed string) {
	t.Helper()
	for _, c := range []string{plantedKeyA, b64(plantedKeyA), plantedKeyB, b64(plantedKeyB)} {
		if strings.Contains(printed, c) {
			t.Error("the key is in what the command printed (withheld)")
		}
	}
}

func noFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file is left at %s (%v)", path, err)
	}
}

// TestTalosconfigSaved: the file is the answer's, mode 0600, and no output form prints it.
func TestTalosconfigSaved(t *testing.T) {
	for _, c := range []struct {
		name  string
		flags []string
		extra []string
		body  string
		shows []string
	}{
		{"table", nil, nil, `{}`, []string{"Saved the talosconfig of cluster lab-a", "2026-12-20 03:00:00", "Nothing revokes it", "10.0.0.2:50000", "0a1b"}},
		{"a lifetime", nil, []string{"--lifetime", "1h30m"}, `{"lifetimeSeconds":5400}`, []string{"Saved"}},
		{"json", []string{"-o", "json"}, nil, `{}`, []string{`"serial":"0a1b"`}},
		{"yaml", []string{"-o", "yaml"}, nil, `{}`, []string{"serial:"}},
		{"verbose", []string{"-v"}, nil, `{}`, []string{"Saved"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, out := newTalosconfig(t)
			code, stdout, stderr := runCtl(t, append(append([]string(nil), c.flags...), tcArgs(out, c.extra...)...)...)
			if code != 0 {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			for _, w := range c.shows {
				if !strings.Contains(stdout, w) {
					t.Errorf("no %q in %q", w, stdout)
				}
			}
			if strings.Contains(stdout, `talosconfig":`) {
				t.Errorf("the answer's file member is printed: %q", stdout)
			}
			noKey(t, stdout+stderr)
			got, err := os.ReadFile(out)
			if err != nil || string(got) != tcFile {
				t.Errorf("the saved file is not the answer's (%v)", err)
			}
			if st, err := os.Stat(out); err != nil || st.Mode().Perm() != 0o600 {
				t.Errorf("mode %v, err %v; want 0600", st.Mode().Perm(), err)
			}
			if p := f.sent(); len(p) != 1 || p[0].body != c.body {
				t.Errorf("sent %+v, want one request with body %s", p, c.body)
			}
			if f.early != 0 {
				t.Errorf("%d requests arrived before --out stood there with mode 0600", f.early)
			}
		})
	}
}

// TestTalosconfigEpochMoved: a cluster read under one epoch is not signed for under another.
func TestTalosconfigEpochMoved(t *testing.T) {
	f, out := newTalosconfig(t)
	f.restoreAfterList = true
	code, stdout, stderr := runCtl(t, "cluster", "talosconfig", "lab-a", "--out", out)
	if code == 0 || stdout != "" || len(f.sent()) != 0 {
		t.Errorf("exit %d, %d requests, stderr %q", code, len(f.sent()), stderr)
	}
	noFile(t, out)
}

// TestTalosconfigUmask:a restrictive umask takes nothing from the file's mode.
func TestTalosconfigUmask(t *testing.T) {
	_, out := newTalosconfig(t)
	old := syscall.Umask(0o777)
	code, _, stderr := runCtl(t, tcArgs(out)...)
	syscall.Umask(old)
	if st, err := os.Stat(out); code != 0 || err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("exit %d, stderr %q, stat %v", code, stderr, err)
	}
}

// TestTalosconfigReplaced: another file put at --out meanwhile is neither removed nor reported as saved.
func TestTalosconfigReplaced(t *testing.T) {
	for _, when := range []string{"during the request", "while writing", "while failing to write"} {
		t.Run(when, func(t *testing.T) {
			f, out := newTalosconfig(t)
			moved := out + ".moved"
			swap := func() {
				// The file the command made is renamed away, and another stands at --out.
				if err := os.Rename(out, moved); err != nil {
					t.Error(err)
				}
				if err := os.WriteFile(out, []byte("theirs"), 0o600); err != nil {
					t.Error(err)
				}
			}
			old := saveHandout
			t.Cleanup(func() { saveHandout = old })
			switch when {
			case "during the request":
				f.answer = func(_ int, w http.ResponseWriter, _ *http.Request) { swap(); f.handOut(w) }
			default:
				saveHandout = func(file *os.File, s string) error {
					swap()
					if when == "while failing to write" {
						return errors.New("no space left on device")
					}
					return old(file, s)
				}
			}
			code, stdout, stderr := runCtl(t, tcArgs(out)...)
			if code != 6 || stdout != "" || !strings.Contains(stderr, "handed out") {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			if b, err := os.ReadFile(out); err != nil || string(b) != "theirs" {
				t.Errorf("the other file is %q (%v)", b, err)
			}
			// Before the write the key goes to no other pathname; the later cases wrote it to the file already renamed.
			if b, err := os.ReadFile(moved); when == "during the request" && (err != nil || len(b) != 0) {
				t.Errorf("the renamed file holds %d bytes (%v)", len(b), err)
			}
		})
	}
}

// TestTalosconfigNoEndpoint: a file that names no address says how talosctl gets one.
func TestTalosconfigNoEndpoint(t *testing.T) {
	f, out := newTalosconfig(t)
	f.endpoints = `[]`
	code, stdout, stderr := runCtl(t, tcArgs(out)...)
	if code != 0 || !strings.Contains(stdout, "names no Talos address: give one to talosctl with -e") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// TestTalosconfigNothingSent: a fault of the input or of --out is found before any request.
func TestTalosconfigNothingSent(t *testing.T) {
	f, out := newTalosconfig(t)
	dir := filepath.Dir(out)
	kept, empty := filepath.Join(dir, "kept"), filepath.Join(dir, "empty")
	for p, content := range map[string]string{kept: "mine", empty: ""} {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name  string
		args  []string
		says  string
		never string
	}{
		{"no --out", []string{"cluster", "talosconfig", tcCluster}, "--out", ""},
		{"standard output", tcArgs("-"), "--out", ""},
		{"an existing file", tcArgs(kept), "already exists", "interrupted"},
		{"an existing empty file", tcArgs(empty), "Remove it only when no run is using it", ""},
		{"no directory", tcArgs(filepath.Join(dir, "none", "x")), "nothing was sent", ""},
		{"a lifetime of nothing", tcArgs(out, "--lifetime", "0s"), "--lifetime", ""},
		{"a lifetime under a second", tcArgs(out, "--lifetime", "500ms"), "--lifetime", ""},
		{"a lifetime with a part second", tcArgs(out, "--lifetime", "1500ms"), "--lifetime", ""},
		{"no duration", tcArgs(out, "--lifetime", "7d"), "--lifetime", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, stdout, stderr := runCtl(t, c.args...)
			if code != 2 || stdout != "" || !strings.Contains(stderr, c.says) || c.never != "" && strings.Contains(stderr, c.never) {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2 and %q", code, stdout, stderr, c.says)
			}
			noFile(t, out)
		})
	}
	if b, err := os.ReadFile(kept); err != nil || string(b) != "mine" {
		t.Errorf("the existing file is %q (%v)", b, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.all != 0 {
		t.Errorf("%d requests sent", f.all)
	}
}

// TestTalosconfigOlderServer: a server that lacks the route is sent nothing.
func TestTalosconfigOlderServer(t *testing.T) {
	f, out := newTalosconfig(t)
	f.revision = 39
	code, _, stderr := runCtl(t, tcArgs(out)...)
	if code != 1 || !strings.Contains(stderr, "needs revision 40 or later") || len(f.sent()) != 0 {
		t.Errorf("exit %d, %d requests, stderr %q", code, len(f.sent()), stderr)
	}
	noFile(t, out)
}

// TestTalosconfigRefusals: each refusal says in words what to do, and leaves no file.
func TestTalosconfigRefusals(t *testing.T) {
	const supply = "Supply a first key for this cluster (cluster first-key)"
	store := "could not read the cluster's key from the secret store"
	for _, c := range []struct {
		name          string
		status        int
		code, members string
		says          string
	}{
		{"above the maximum", 422, "validation-failed", `,"rule":"handout-lifetime-above-maximum","maximumSeconds":86400`, "The longest lifetime this server hands out is 24h."},
		{"past the CA's end", 422, "validation-failed", `,"rule":"handout-lifetime-outlasts-authority","maximumSeconds":5400`, "the longest it can give now is 1h30m0s."},
		{"no key held", 503, "talos-access-unavailable", `,"cause":"absent"`, supply},
		{"an unreadable store", 503, "talos-access-unavailable", `,"cause":"denied"`, store},
		{"a lapsed CA", 503, "talos-access-unavailable", `,"cause":"authority-expired"`, "rotate the Talos CA, then supply a first key"},
		{"not a warden", 403, "forbidden", `,"roles":["warden"]`, "403"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, out := newTalosconfig(t)
			f.answer = func(n int, w http.ResponseWriter, r *http.Request) { refuse(c.status, c.code, c.members)(n, w, r) }
			code, stdout, stderr := runCtl(t, tcArgs(out)...)
			if code != 1 || stdout != "" || !strings.Contains(stderr, c.says) {
				t.Errorf("exit %d, stdout %q, stderr %q; want 1 and %q", code, stdout, stderr, c.says)
			}
			noFile(t, out)
		})
	}
}

// TestTalosconfigLostAnswer: the unknown outcome keeps its repeat line and says a file may be out;
// the repeat either gets the file or says it was handed out.
func TestTalosconfigLostAnswer(t *testing.T) {
	// The answer is lost, and the client's own repeat is refused before the key is looked up.
	lost := func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 1 {
			panic(http.ErrAbortHandler)
		}
		refuse(403, "forbidden", "")(n, w, r)
	}
	replayed := func(n int, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Idempotent-Replayed", "true")
		refuse(409, "conflict", "")(n, w, r)
	}
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprintf("committed %t", committed), func(t *testing.T) {
			f, out := newTalosconfig(t)
			f.answer = lost
			code, stdout, stderr := runCtl(t, tcArgs(out)...)
			if code != 3 || stdout != "" || !strings.Contains(stderr, "A file may have been handed out; it stays valid until it expires and nothing revokes it.") ||
				strings.Contains(stderr, "Run the command again for a new one") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			noFile(t, out)
			// The warning stands above the outcome block, whose last line is the whole repeat command.
			lines := strings.Split(strings.TrimRight(stderr, "\n"), "\n")
			m := regexp.MustCompile(`--idempotency-key (\S+) --expect-epoch '([^']*)' --expect-principal '([^']*)'`).FindStringSubmatch(lines[len(lines)-1])
			if m == nil || strings.Contains(stderr, `\n`) {
				t.Fatalf("the repeat line is not the last one in %q", stderr)
			}
			// A repeat refused before it sends says the first request's file may be out.
			code, stdout, stderr = runCtl(t, tcArgs(out, "--idempotency-key", m[1], "--expect-epoch", m[2], "--expect-principal", "h_OTHER")...)
			if code == 0 || stdout != "" || !strings.Contains(stderr, "A file may have been handed out") {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			noFile(t, out)
			// So is a repeat whose --out is refused before anything is sent.
			kept := out + ".kept"
			if err := os.WriteFile(kept, []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
			code, _, stderr = runCtl(t, tcArgs(kept, "--idempotency-key", m[1], "--expect-epoch", m[2], "--expect-principal", m[3])...)
			if code == 0 || !strings.Contains(stderr, "A file may have been handed out") {
				t.Errorf("exit %d, stderr %q", code, stderr)
			}
			// And so is a repeat whose own input is refused: --out - with the key of a lost request.
			code, _, stderr = runCtl(t, tcArgs("-", "--idempotency-key", m[1], "--expect-epoch", m[2], "--expect-principal", m[3])...)
			if code == 0 || !strings.Contains(stderr, "A file may have been handed out") {
				t.Errorf("exit %d, stderr %q", code, stderr)
			}
			f.answer = nil
			if committed {
				f.answer = replayed
			}
			code, stdout, stderr = runCtl(t, tcArgs(out, "--idempotency-key", m[1], "--expect-epoch", m[2], "--expect-principal", m[3])...)
			if p := f.sent(); p[len(p)-1].key != p[0].key {
				t.Errorf("the repeat carried another key")
			}
			if !committed {
				if got, err := os.ReadFile(out); code != 0 || err != nil || string(got) != tcFile {
					t.Errorf("exit %d, stderr %q, read %v", code, stderr, err)
				}
				return
			}
			if code != 1 || !strings.Contains(stderr, "you did not receive it") || !strings.Contains(stderr, "Run the command again for a new one") ||
				strings.Contains(stderr, "was refused") {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			noFile(t, out)
		})
	}
}

// TestTalosconfigBrokenRepeat: a repeat that is incomplete, or that a Ctrl-C ends during its first
// read, still says the first request's file may be out (ginsys/bronzeward#1312).
func TestTalosconfigBrokenRepeat(t *testing.T) {
	const may = "A file may have been handed out; it stays valid until it expires and nothing revokes it."
	const first = "BWSYNTH-repeat-first"
	t.Run("incomplete", func(t *testing.T) {
		_, out := newTalosconfig(t)
		code, stdout, stderr := runCtl(t, tcArgs(out, "--idempotency-key", first)...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "a repeat needs") || !strings.Contains(stderr, may) {
			t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		noFile(t, out)
	})
	t.Run("cut off at a flag's value", func(t *testing.T) {
		_, out := newTalosconfig(t)
		code, stdout, stderr := runCtl(t, tcArgs(out, "--idempotency-key", first, "--expect-epoch")...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, may) {
			t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		noFile(t, out)
	})
	t.Run("cut off at the first flag", func(t *testing.T) {
		_, out := newTalosconfig(t)
		code, stdout, stderr := runCtl(t, "cluster", "talosconfig", "orchard", "--out", out, "--idempotency-key")
		if code != 2 || stdout != "" || !strings.Contains(stderr, may) {
			t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		noFile(t, out)
	})
	t.Run("interrupted", func(t *testing.T) {
		srv, arrived := stalledServer(t)
		automationContext(t, srv.URL)
		out := filepath.Join(t.TempDir(), "talosconfig")
		go func() {
			<-arrived // the handler is armed before the request is sent
			_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		}()
		code, stdout, stderr := runCtl(t, tcArgs(out, "--idempotency-key", first, "--expect-epoch", "ep_TC-1", "--expect-principal", "h_TC")...)
		if code != 130 || stdout != "" || !strings.Contains(stderr, may) || !strings.Contains(stderr, "Stopped at your request while reading") {
			t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		noFile(t, out)
	})
}

// TestTalosconfigNotSaved: an answer the command cannot save says the file was handed out, and leaves
// no part of it.
func TestTalosconfigNotSaved(t *testing.T) {
	_, out := newTalosconfig(t)
	old := saveHandout
	t.Cleanup(func() { saveHandout = old })
	saveHandout = func(f *os.File, s string) error {
		_, _ = f.WriteString(s[:20])
		return errors.New("no space left on device")
	}
	code, stdout, stderr := runCtl(t, tcArgs(out)...)
	if code != 6 || stdout != "" {
		t.Errorf("exit %d, stdout %q; want 6", code, stdout)
	}
	for _, w := range []string{"handed out and could not be saved", "no space left", "0a1b", "2026-12-20 03:00:00", "nothing revokes it", "Run the command again"} {
		if !strings.Contains(stderr, w) {
			t.Errorf("no %q in %q", w, stderr)
		}
	}
	noKey(t, stderr)
	noFile(t, out)
}

// TestTalosconfigUnreadableAnswer: a 201 whose body holds no file is not a success.
func TestTalosconfigUnreadableAnswer(t *testing.T) {
	file, _ := json.Marshal(tcFile)
	for name, body := range map[string]string{
		"no file":        `{"serial":"0a1b"}`,
		"cut off":        `{"talosconfig":` + string(file),
		"a wrong member": `{"serial":1,"talosconfig":` + string(file) + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			f, out := newTalosconfig(t)
			f.answer = func(_ int, w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusCreated)
				fmt.Fprint(w, body)
			}
			code, stdout, stderr := runCtl(t, append([]string{"-o", "json", "-v"}, tcArgs(out)...)...)
			if code == 0 || stdout != "" || !strings.Contains(stderr, "handed out") {
				t.Errorf("exit %d, %d bytes of stdout, stderr lacks the warning %t", code, len(stdout), !strings.Contains(stderr, "handed out"))
			}
			noKey(t, stdout+stderr)
			noFile(t, out)
		})
	}
}

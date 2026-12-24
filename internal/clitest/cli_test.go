// Package clitest runs bronzewardctl as a process against a disposable bronzeward serve on a
// dbtest database (ginsys/bronzeward#254, verification method 1). It sits outside the client's
// closure patterns (internal/client/closure_test.go) because it links the server's test database
// helper. Faults come from an in-process TLS proxy between the two.
package clitest

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/fixtures/oidc/issuer"
	"github.com/ginsys/bronzeward/internal/dbtest"
)

var (
	buildOnce sync.Once
	binDir    string
	buildErr  error
)

// binaries builds bronzeward and bronzewardctl once per test binary. With BW_BIN_DIR set it takes the two from that
// directory instead: the release archives' own, as the packaged-cli CI job runs them (ginsys/bronzeward#405). TestMain
// removes only a directory this package built, so a directory handed in stays.
func binaries(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("BW_BIN_DIR"); dir != "" {
		for _, name := range []string{"bronzeward", "bronzewardctl"} {
			if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Mode()&0o111 == 0 {
				t.Fatalf("BW_BIN_DIR %s holds no executable %s: %v", dir, name, err)
			}
		}
		return dir
	}
	buildOnce.Do(func() {
		if binDir, buildErr = os.MkdirTemp("", "bw-clitest-"); buildErr != nil {
			return
		}
		out, err := exec.Command("go", "build", "-o", binDir+string(filepath.Separator),
			"github.com/ginsys/bronzeward/cmd/bronzeward", "github.com/ginsys/bronzeward/cmd/bronzewardctl").CombinedOutput()
		if err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return binDir
}

var (
	interruptOnce sync.Once
	interruptDir  string
	interruptErr  error
)

// interruptServer builds bronzeward once more, with the fixtureinterrupt tag, and returns its
// directory: the server a fault case starts, which reads BW_INTERRUPT_CONTROL. The CLI under test
// stays the default build, as an operator's is. With BW_INTERRUPT_BIN_DIR set it takes that
// directory's bronzeward instead, so that a run of two releases starts the release it names and not a
// build of its own source (ginsys/bronzeward#1598).
func interruptServer(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("BW_INTERRUPT_BIN_DIR"); dir != "" {
		if st, err := os.Stat(filepath.Join(dir, "bronzeward")); err != nil || st.Mode()&0o111 == 0 {
			t.Fatalf("BW_INTERRUPT_BIN_DIR %s holds no executable bronzeward: %v", dir, err)
		}
		return dir
	}
	interruptOnce.Do(func() {
		if interruptDir, interruptErr = os.MkdirTemp("", "bw-clitest-interrupt-"); interruptErr != nil {
			return
		}
		out, err := exec.Command("go", "build", "-tags", "fixtureinterrupt", "-o", interruptDir+string(filepath.Separator),
			"github.com/ginsys/bronzeward/cmd/bronzeward").CombinedOutput()
		if err != nil {
			interruptErr = fmt.Errorf("go build -tags fixtureinterrupt: %v\n%s", err, out)
		}
	})
	if interruptErr != nil {
		t.Fatal(interruptErr)
	}
	return interruptDir
}

// interrupt makes the fixture's server the interrupt build, steered by a control file the test
// writes (and removes) with line, and restarts it with flags. The control file is the test's own:
// a process test cannot write under /etc.
func (f *fixture) interrupt(line string, flags ...string) (control string) {
	f.t.Helper()
	control = filepath.Join(f.t.TempDir(), "interrupt")
	if line != "" {
		if err := os.WriteFile(control, []byte(line+"\n"), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	f.srv.dir, f.srv.env = interruptServer(f.t), []string{"BW_INTERRUPT_CONTROL=" + control}
	f.restart(flags...)
	return control
}

func TestMain(m *testing.M) {
	code := m.Run()
	if binDir != "" {
		os.RemoveAll(binDir)
	}
	if interruptDir != "" {
		os.RemoveAll(interruptDir)
	}
	os.Exit(code)
}

// fixture is one disposable server with an automation token holding roles, the fixture issuer
// its humans' tokens come from, and the CLI's own configuration directory.
type fixture struct {
	t                                 *testing.T
	bin, base, home, token, tokenFile string
	iss                               *issuer.Issuer
	idp                               *provider
	db                                *sql.DB
	srv                               *served
}

var tokenPattern = regexp.MustCompile(`bwt_\S+`)

func start(t *testing.T, roles string) *fixture {
	t.Helper()
	return startFor(t, roles, "", "bronzeward")
}

// startFor is start with the server trusting issuerURL for audience; "" is the fixture issuer.
func startFor(t *testing.T, roles, issuerURL, audience string) *fixture {
	t.Helper()
	return startConfig(t, roles, issuerURL, audience, "")
}

// startConfig is startFor with extra appended to the server's configuration.
func startConfig(t *testing.T, roles, issuerURL, audience, extra string) *fixture {
	t.Helper()
	return startConfigExec(t, roles, issuerURL, audience, "", extra)
}

// startConfigExec is startConfig with execution, members after maxTransportDeadline in the
// execution mapping, such as ", driftInterval: 1s".
func startConfigExec(t *testing.T, roles, issuerURL, audience, execution, extra string) *fixture {
	t.Helper()
	db, dsn := dbtest.New(t)
	f := &fixture{t: t, bin: binaries(t), home: t.TempDir(), db: db}
	f.iss, f.idp = serveIssuer(t)
	if issuerURL == "" {
		issuerURL = f.iss.URL
	}
	cfg := filepath.Join(t.TempDir(), "bronzeward.yaml")
	// listenOn writes the server's configuration listening on addr.
	listenOn := func(addr string) {
		body := "listen: " + addr + "\ndatabase:\n  dsn: " + dsn + "\nauth:\n  oidc:\n    issuer: " + issuerURL + "\n    audience: " + audience + "\n" +
			"  roles: {viewer: [{group: bw-viewers, installation: true}], author: [{group: bw-authors, installation: true}], " +
			"publisher: [{group: bw-publishers, installation: true}], warden: [{group: bw-approvers, installation: true}], " +
			"admin: [{group: bw-recovery, installation: true}]}\n" +
			"  deniedSubjects: [{iss: \"" + f.iss.URL + "\", sub: h-denied}]\n" +
			"execution: {maxTransportDeadline: 5m" + execution + "}\n" + extra
		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	listenOn("127.0.0.1:0")
	f.server("migrate", "-config", cfg)
	f.token = tokenPattern.FindString(f.server("token", "issue", "-config", cfg, "-name", "ci", "-roles", roles,
		"-responsible", "h-all", "-operator", "h-operator"))
	if f.token == "" {
		t.Fatal("token issue printed no token")
	}
	f.tokenFile = filepath.Join(f.home, "token")
	if err := os.WriteFile(f.tokenFile, []byte(f.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.srv = &served{cfg: cfg}
	t.Cleanup(func() {
		f.srv.stop()
		if t.Failed() {
			t.Logf("serve log:\n%s", f.srv.log.String())
		}
	})
	// serve binds the port the kernel picks and reports it (ginsys/bronzeward#948); the configuration
	// then names that address, so a restart binds the same port again.
	addr := f.serveUp()
	f.base = "http://" + addr
	listenOn(addr)
	return f
}

// served is the fixture's bronzeward serve: its configuration, its process, and the output of
// every process a restart started.
type served struct {
	cfg  string
	dir  string   // the directory of the server binary; empty is the fixture's own
	env  []string // added to the server's environment
	cmd  *exec.Cmd
	done chan struct{} // closed once cmd has exited and its output is copied
	addr chan string   // the address the running process reported, once
	log  serveLog
}

// serveLog is the text serve wrote, safe to read while it runs.
type serveLog struct {
	mu   sync.Mutex
	text string
}

func (l *serveLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text += string(p)
	return len(p), nil
}

func (l *serveLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text
}

// reportScanner copies serve's output to the log and sends the address of the first complete
// "listening on <address>" line on addr, once. A partial line is held until its newline arrives.
type reportScanner struct {
	log  *serveLog
	addr chan string
	buf  string
	sent bool
}

func (w *reportScanner) Write(p []byte) (int, error) {
	_, _ = w.log.Write(p)
	if w.sent {
		return len(p), nil
	}
	w.buf += string(p)
	for {
		line, rest, ok := strings.Cut(w.buf, "\n")
		if !ok {
			return len(p), nil
		}
		w.buf = rest
		if a, ok := strings.CutPrefix(line, "listening on "); ok {
			w.sent = true
			w.addr <- a
			return len(p), nil
		}
	}
}

// serveUp starts bronzeward serve on the fixture's configuration, with flags such as
// -recovery-start, waits until it reports its address and answers /livez, and returns the address.
func (f *fixture) serveUp(flags ...string) string {
	f.t.Helper()
	dir := f.srv.dir
	if dir == "" {
		dir = f.bin
	}
	if err := f.srv.start(dir, flags...); err != nil {
		f.t.Fatal(err)
	}
	addr, err := f.srv.reported()
	if err == nil {
		err = awaitLive("http://"+addr, f.srv.done)
	}
	if err != nil {
		f.srv.stop() // the log is complete only after the process, and its copy of the output, ended
		f.t.Fatalf("%v\n%s", err, f.srv.log.String())
	}
	return addr
}

// reported waits for the address the running serve reports, which it does before its database work.
func (s *served) reported() (string, error) {
	select {
	case a := <-s.addr:
		return a, nil
	case <-s.done:
		return "", errors.New("serve exited before it reported its address")
	case <-time.After(30 * time.Second):
		return "", errors.New("serve reported no address in 30 seconds")
	}
}

// awaitLive polls base's /livez until it answers 204 or serve (done) has exited.
func awaitLive(base string, done <-chan struct{}) error {
	c := &http.Client{Timeout: 2 * time.Second}
	var last error
	for range 100 {
		select {
		case <-done:
			return errors.New("serve exited before it was up")
		default:
		}
		r, err := c.Get(base + "/livez")
		if err == nil {
			r.Body.Close()
			if r.StatusCode == http.StatusNoContent {
				return nil
			}
			err = fmt.Errorf("/livez answered %d", r.StatusCode)
		}
		last = err
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("serve did not answer /livez: %v", last)
}

// start runs the bronzeward serve of the directory dir on the configuration, with flags. It is the
// one place that sets cmd, done and addr, so a served with a cmd always has a done for stop to wait
// on. One writer takes both output streams, so its writes never overlap.
func (s *served) start(dir string, flags ...string) error {
	cmd := exec.Command(filepath.Join(dir, "bronzeward"), append([]string{"serve", "-config", s.cfg}, flags...)...)
	cmd.Env = append(os.Environ(), s.env...)
	addr := make(chan string, 1)
	w := &reportScanner{log: &s.log, addr: addr}
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	s.cmd, s.done, s.addr = cmd, done, addr
	go func() { cmd.Wait(); close(done) }()
	return nil
}

// stop kills serve, as a crash would, and waits for it to exit.
func (s *served) stop() {
	if s.cmd != nil {
		s.cmd.Process.Kill()
		<-s.done
		s.cmd = nil
	}
}

// restart kills serve and starts it again on the same database and port, started with flags. With
// no flags it is a test-only stand-in for a server that crashed and came back (PROT-06); with
// -recovery-start it is a recovery start after the restore it stands in for.
func (f *fixture) restart(flags ...string) {
	f.t.Helper()
	f.srv.stop()
	if addr := f.serveUp(flags...); "http://"+addr != f.base {
		f.t.Fatalf("serve restarted on %s, want %s", addr, f.base)
	}
}

// server runs a bronzeward subcommand and returns its standard output.
func (f *fixture) server(args ...string) string {
	f.t.Helper()
	var out, errb bytes.Buffer
	cmd := exec.Command(filepath.Join(f.bin, "bronzeward"), args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		f.t.Fatalf("bronzeward %s: %v\n%s", args[0], err, errb.String())
	}
	return out.String()
}

type result struct {
	out, err string
	code     int
}

// ctl runs bronzewardctl with a clean environment plus env, and scans its argv, standard output
// and standard error for the fixture's token and any token given on standard input (§11.5
// item 1).
func (f *fixture) ctl(env []string, stdin string, args ...string) result {
	f.t.Helper()
	r := f.exec(env, stdin, args...)
	for _, where := range r.leaked(f.token, stdin, args) {
		f.t.Errorf("bronzewardctl %v: %s holds a token", args, where)
	}
	return r
}

func (f *fixture) exec(env []string, stdin string, args ...string) result {
	f.t.Helper()
	cmd := f.command(env, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	r := result{}
	var exit *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exit) {
		r.code = exit.ExitCode()
	} else if err != nil {
		// Errorf, not Fatal: commands also run from goroutines.
		f.t.Errorf("bronzewardctl %v: %v", args, err)
		r.code = -1
	}
	r.out, r.err = out.String(), errb.String()
	return r
}

// command is bronzewardctl with a clean environment plus env and the fixture's home.
func (f *fixture) command(env []string, args ...string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(f.bin, "bronzewardctl"), args...)
	cmd.Env = append([]string{"HOME=" + f.home, "XDG_CONFIG_HOME=" + f.home, "PATH=" + os.Getenv("PATH")}, env...)
	return cmd
}

// leaked names the captures (argv, stdout, stderr) that hold token or a token in stdin.
func (r result) leaked(token, stdin string, args []string) []string {
	var where []string
	for _, w := range []struct{ name, s string }{{"argv", strings.Join(args, " ")}, {"stdout", r.out}, {"stderr", r.err}} {
		for _, tok := range append(tokenPattern.FindAllString(stdin, -1), token) {
			if leaks(w.s, tok) {
				where = append(where, w.name)
				break
			}
		}
	}
	return where
}

// want fails unless r exited with code and its output holds every part.
func (f *fixture) want(r result, code int, parts ...string) {
	f.t.Helper()
	if r.code != code {
		f.t.Errorf("exit %d, want %d\nstdout: %s\nstderr: %s", r.code, code, r.out, r.err)
	}
	for _, p := range parts {
		if !strings.Contains(r.out+r.err, p) {
			f.t.Errorf("output lacks %q\nstdout: %s\nstderr: %s", p, r.out, r.err)
		}
	}
}

// titled is a pattern for id with the optional title in parentheses the CLI prints after it.
func titled(id string) string { return regexp.QuoteMeta(id) + `( \([^)]*\))?` }

// wantMatch fails unless the output holds a match of pattern, which pins a line's order and adjacency
// where want's separate substrings would not.
func (f *fixture) wantMatch(r result, pattern string) {
	f.t.Helper()
	if !regexp.MustCompile(pattern).MatchString(r.out + r.err) {
		f.t.Errorf("output lacks a match of %q\nstdout: %s\nstderr: %s", pattern, r.out, r.err)
	}
}

// leaks reports whether s holds token or its secret part.
func leaks(s, token string) bool {
	_, secret, _ := strings.Cut(token, ".")
	return strings.Contains(s, token) || secret != "" && strings.Contains(s, secret)
}

// TestLeakScanFindsTheToken is the scan's positive control.
func TestLeakScanFindsTheToken(t *testing.T) {
	tok := "bwt_tok_abc.BWSYNTH-secret"
	if !leaks("x "+tok+" y", tok) || !leaks("BWSYNTH-secret", tok) || leaks("bwt_tok_abc only", tok) {
		t.Fatal("the leak scan misses the token or its secret, or flags the token ID alone")
	}
}

// acts is the act count and the newest act, compared around read commands (verification
// method 2).
func (f *fixture) acts() string {
	f.t.Helper()
	q, _ := http.NewRequest(http.MethodGet, f.base+"/api/v1/acts?limit=500", nil)
	q.Header.Set("Authorization", "Bearer "+f.token)
	b := f.do(q, http.StatusOK)
	var page struct {
		Items []json.RawMessage `json:"items"`
		Next  string            `json:"next"`
	}
	if err := json.Unmarshal(b, &page); err != nil || page.Next != "" {
		f.t.Fatalf("acts: %v, next %q", err, page.Next)
	}
	if len(page.Items) == 0 {
		return "0"
	}
	return fmt.Sprintf("%d %s", len(page.Items), page.Items[len(page.Items)-1])
}

func (f *fixture) do(q *http.Request, status int) []byte {
	f.t.Helper()
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		f.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != status {
		f.t.Fatalf("%s %s: %s, want %d: %s", q.Method, q.URL.Path, r.Status, status, b)
	}
	return b
}

// injector is a TLS proxy to the server. hook may answer a request itself; edit may change a
// proxied answer. seen lists the requests it received since the last set; writes lists every
// request it ever received that was not a GET, which fails the test unless writing is set. With
// dropNext set, the next connection accepted is closed before its TLS handshake.
type injector struct {
	*httptest.Server
	mu           sync.Mutex
	hook         func(http.ResponseWriter, *http.Request) bool
	edit         func(*http.Response)
	seen, writes []string
	ca           string
	proxy        http.Handler
	writing      bool
	dropNext     atomic.Bool
}

// dropping closes the connection it accepts while its injector's dropNext is set, once.
type dropping struct {
	net.Listener
	in *injector
}

func (l dropping) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil || !l.in.dropNext.CompareAndSwap(true, false) {
			return c, err
		}
		c.Close()
	}
}

func newInjector(t *testing.T, target string) *injector {
	u, _ := url.Parse(target)
	in := &injector{}
	rp := newBackendProxy(t, u)
	in.proxy = rp
	rp.ModifyResponse = func(r *http.Response) error {
		in.mu.Lock()
		edit := in.edit
		in.mu.Unlock()
		if edit != nil {
			edit(r)
		}
		return nil
	}
	in.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in.mu.Lock()
		in.seen = append(in.seen, r.Method+" "+r.URL.Path)
		if r.Method != http.MethodGet {
			in.writes = append(in.writes, r.Method+" "+r.URL.Path)
		}
		hook := in.hook
		in.mu.Unlock()
		if hook == nil || !hook(w, r) {
			rp.ServeHTTP(w, r)
		}
	}))
	in.Listener = dropping{in.Listener, in}
	in.StartTLS()
	t.Cleanup(func() {
		in.Close()
		if len(in.writes) > 0 && !in.writing {
			t.Errorf("read commands sent %v", in.writes)
		}
	})
	in.ca = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(in.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: in.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return in
}

func (in *injector) set(hook func(http.ResponseWriter, *http.Request) bool, edit func(*http.Response)) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.hook, in.edit, in.seen = hook, edit, nil
}

func (in *injector) requests() []string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return slices.Clone(in.seen)
}

// rewrite replaces old with new in a proxied answer's body.
// controlShown is whether s, a command's output, holds a control character other than a newline.
func controlShown(s string) bool {
	return strings.ContainsFunc(s, func(c rune) bool { return unicode.IsControl(c) && c != '\n' })
}

func rewrite(r *http.Response, old, new string) {
	b, _ := io.ReadAll(r.Body)
	b = bytes.ReplaceAll(b, []byte(old), []byte(new))
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	r.Header.Set("Content-Length", fmt.Sprint(len(b)))
}

// servedRevision is a GET /server answer's apiRevision member, whatever revision it names.
var servedRevision = regexp.MustCompile(`"apiRevision":[0-9]+`)

// revisionOne rewrites a GET /server answer to API revision 1, below the client's minimum.
func revisionOne(r *http.Response) { revisionAt(r, 1) }

// revisionAt rewrites a GET /server answer to API revision n.
func revisionAt(r *http.Response, n int) {
	b, _ := io.ReadAll(r.Body)
	b = servedRevision.ReplaceAll(b, fmt.Appendf(nil, `"apiRevision":%d`, n))
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	r.Header.Set("Content-Length", fmt.Sprint(len(b)))
}

// serverVersion rewrites a GET /server answer's version member to v, a JSON string body.
func serverVersion(r *http.Response, v string) {
	b, _ := io.ReadAll(r.Body)
	b = regexp.MustCompile(`"version":"[^"]*"`).ReplaceAll(b, []byte(`"version":"`+v+`"`))
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	r.Header.Set("Content-Length", fmt.Sprint(len(b)))
}

func problem(w http.ResponseWriter, status int, code string, extra string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"type":"urn:bronzeward:problem:%s","title":"Injected refusal","status":%d,"instance":"req_injected"%s}`, code, status, extra)
}

// refuse answers the read of path with a problem.
func refuse(path string, status int, code, extra string) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if !on(path)(r) {
			return false
		}
		problem(w, status, code, extra)
		return true
	}
}

func on(path string) func(*http.Request) bool {
	return func(r *http.Request) bool { return r.URL.Path == "/api/v1"+path }
}

// sharedCases are the client-contracts.md §12 cases this changeset runs; testdata/cases.yaml
// holds their records, and TestSharedCases runs exactly the cases recorded there.
var sharedCases = map[string]func(*testing.T, *fixture, *injector){
	"TLS-01": func(t *testing.T, f *fixture, in *injector) {
		in.set(nil, nil)
		f.want(f.ctl(nil, "", "context", "add", "untrusted", "--server", in.URL), 1,
			"untrusted ("+in.URL+")", "is not trusted by the system trust store", "subject", "issuer", "nothing was sent")
		if seen := in.requests(); len(seen) != 0 {
			t.Errorf("the injector received %v", seen)
		}
		f.want(f.ctl(nil, "", "context", "add", "trusted", "--server", in.URL, "--certificate-authority", in.ca,
			"--automation-token-file", f.tokenFile), 0, "the bundle "+in.ca)
	},
	"TLS-02": func(t *testing.T, f *fixture, in *injector) {
		var hits atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
		defer target.Close()
		in.set(func(w http.ResponseWriter, r *http.Request) bool {
			if !on("/identity")(r) {
				return false
			}
			http.Redirect(w, r, target.URL+"/api/v1/identity", http.StatusTemporaryRedirect)
			return true
		}, nil)
		f.want(f.ctl(nil, "", "--context", "trusted", "whoami"), 1, "307", target.URL+"/api/v1/identity", "follows no redirect")
		if hits.Load() != 0 || strings.Count(strings.Join(in.requests(), "\n"), "/api/v1/identity") != 1 {
			t.Errorf("target hits %d, injector saw %v: want none, and the identity read once", hits.Load(), in.requests())
		}
	},
	"COMP-01": func(t *testing.T, f *fixture, in *injector) {
		in.set(nil, func(r *http.Response) {
			if on("/server")(r.Request) {
				revisionOne(r)
			}
		})
		f.want(f.ctl(nil, "", "--context", "trusted", "whoami"), 1, "API revision 1", "needs revision 44 or later")
		if slices.Contains(in.requests(), "GET /api/v1/identity") {
			t.Error("the identity read was sent after the refusal")
		}
	},
	"COMP-02": func(t *testing.T, f *fixture, in *injector) {
		in.set(nil, func(r *http.Response) { r.Header.Set("Deprecation", "@1798761600") })
		r := f.ctl(nil, "", "--context", "trusted", "whoami")
		f.want(r, 0, "GET /api/v1/identity is deprecated (Deprecation: @1798761600)")
		if n := strings.Count(r.err, "/identity is deprecated"); n != 1 {
			t.Errorf("the identity deprecation was shown %d times", n)
		}
		// Each page of a list is a read of one route, so it warns once.
		r = f.ctl(nil, "", "--context", "trusted", "machine", "list", "--limit", "1", "--all")
		f.want(r, 0, "GET /api/v1/machines is deprecated (Deprecation: @1798761600)")
		pages := len(slices.DeleteFunc(in.requests(), func(q string) bool { return q != "GET /api/v1/machines" }))
		if n := strings.Count(r.err, "is deprecated"); pages < 2 || n != 2 {
			t.Errorf("%d page reads, %d deprecations shown, want 2 or more and 2 (GET /server and the list):\n%s", pages, n, r.err)
		}
		// The header's value is the server's text, shown escaped (#383). Go's client refuses a header
		// line with an ASCII control, so a C1 control and a byte that is not UTF-8 stand for them.
		in.set(nil, func(r *http.Response) { r.Header.Set("Deprecation", "@1798761600\u009b2J\xff") })
		r = f.ctl(nil, "", "--context", "trusted", "whoami")
		f.want(r, 0, `GET /api/v1/identity is deprecated (Deprecation: @1798761600\x9b2J\xff)`)
		if controlShown(r.err) || strings.Contains(r.err, "\xff") {
			t.Errorf("the deprecation notice showed a control character:\n%q", r.err)
		}
		in.set(nil, nil)
	},
}

// recordTests are the tests that run testdata/cases.yaml records: "" is TestSharedCases.
var recordTests = []string{"", "TestLoginIdentityProvider"}

// recorded returns, in file order, the IDs of the testdata/cases.yaml records that test runs: the
// records whose test member names it, or for "" the records without one, which TestSharedCases runs.
// A record naming any other test fails every caller, so that no record claims a case nothing runs.
func recorded(t *testing.T, test string) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/cases.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var records []struct {
		ID   string `yaml:"id"`
		Test string `yaml:"test"`
	}
	if err := yaml.Unmarshal(b, &records); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range records {
		if !slices.Contains(recordTests, r.Test) {
			t.Fatalf("testdata/cases.yaml record %s names test %q, which runs no records", r.ID, r.Test)
		}
		if r.Test == test {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

func TestSharedCases(t *testing.T) {
	f := start(t, "viewer")
	in := newInjector(t, f.base)
	ids := recorded(t, "")
	for id := range sharedCases {
		if !slices.Contains(ids, id) {
			t.Errorf("case %s runs without a record", id)
		}
	}
	f.ctl(nil, "", "context", "add", "lab", "--server", f.base, "--automation-token-file", f.tokenFile)
	// The sign-in cases' oidc context, through the injector so that each case sees its requests.
	f.want(f.ctl(nil, "", "context", "add", "human", "--server", in.URL, "--certificate-authority", in.ca,
		"--issuer", f.iss.URL, "--client-id", "BWSYNTH-cli", "--audience", "bronzeward", "--oidc-token-file", f.humanFile()), 0, "credential oidc")
	f.inventory()
	f.revoke("h-author") // AUTH-05's setup, before the act count
	before := f.acts()
	for _, id := range ids {
		run := sharedCases[id]
		if run == nil {
			t.Errorf("record %s has no case", id)
			continue
		}
		t.Run(id, func(t *testing.T) {
			g := *f
			g.t = t
			run(t, &g, in)
		})
	}
	if after := f.acts(); after != before {
		t.Errorf("acts changed around the read commands:\nbefore %s\nafter  %s", before, after)
	}
}

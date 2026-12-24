package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/baotest"
)

// The live renewal tests are the required verification of compilation.md §1.1.1, with lifetimes of
// seconds. Every token is synthetic and made by the test.

// renewing is the two policies a file token holds: an identity's, here one that may read transit key
// state, and the renewal's.
var renewing = []string{"read-transit-keys", "bw-token-self"}

// renewed is a FileToken over a new token made with params, checked against addr.
func renewed(t *testing.T, b *baotest.Bao, addr string, params map[string]any, policies ...string) (*FileToken, *signLog, []string) {
	t.Helper()
	tok, accessor := b.TokenWith(params, policies...)
	f, log := newFileTokenAt(t, addr, tok)
	return f, log, []string{tok, accessor}
}

// use is one call with f's token, through the clients' transport.
func use(t *testing.T, b *baotest.Bao, addr string, f *FileToken) error {
	t.Helper()
	c, err := newClient(addr, b.Ns(), f)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.do(context.Background(), http.MethodGet, "/v1/transit/keys/bw-digest", nil, false)
	return err
}

// running runs f until the test ends.
func running(t *testing.T, f *FileToken) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

// classes is the status of each logged line, in order.
func classes(lines []string) []string {
	var out []string
	for _, l := range lines {
		_, after, _ := strings.Cut(l, " status=")
		class, _, _ := strings.Cut(after, " ")
		out = append(out, class)
	}
	return out
}

func wantClasses(t *testing.T, log *signLog, want ...string) {
	t.Helper()
	if got := classes(log.all()); !slices.Equal(got, want) {
		t.Errorf("status lines %v, want %v:\n%s", got, want, strings.Join(log.all(), "\n"))
	}
}

// leaked is every line that holds one of the secrets.
func leaked(lines, secrets []string) []string {
	var out []string
	for _, l := range lines {
		for _, s := range secrets {
			if strings.Contains(l, s) {
				out = append(out, l)
				break
			}
		}
	}
	return out
}

func noSecrets(t *testing.T, log *signLog, secrets []string) {
	t.Helper()
	// Positive control: the scan finds each secret in a planted line.
	for i, s := range secrets {
		if len(leaked([]string{"planted " + s}, secrets)) != 1 {
			t.Fatalf("the scan misses planted secret %d", i)
		}
	}
	if found := leaked(log.all(), secrets); len(found) != 0 {
		t.Errorf("%d log lines hold a token or an accessor", len(found))
	}
}

func TestLiveRenewPeriodic(t *testing.T) {
	t.Parallel()
	b := live(t)
	f, log, secrets := renewed(t, b, b.Addr, map[string]any{"period": "6s"}, renewing...)
	unrenewed, _, _ := renewed(t, b, b.Addr, map[string]any{"period": "6s"}, renewing...)
	if err := use(t, b, b.Addr, f); err != nil {
		t.Fatalf("control: the first use: %v", err)
	}
	running(t, f)
	time.Sleep(14 * time.Second)
	if err := use(t, b, b.Addr, f); err != nil {
		t.Errorf("after two lifetimes: %v", err)
	}
	if err := use(t, b, b.Addr, unrenewed); !errors.Is(err, ErrDenied) {
		t.Errorf("control: an unrenewed twin after two lifetimes: %v, want ErrDenied", err)
	}
	wantClasses(t, log, "renewed")
	noSecrets(t, log, secrets)
}

// A token with no grant and a revoked one give one denied line, however often they are checked, and
// another a day later. Each denied check makes one request and rereads nothing.
func TestLiveRenewDenied(t *testing.T) {
	t.Parallel()
	b := live(t)
	ctx := t.Context()
	proxy := b.Proxy(t)
	self := func() int { return proxy.Count("/v1/auth/token/") }
	f, log, secrets := renewed(t, b, proxy.Addr, map[string]any{"ttl": "5m"}, "read-transit-keys")
	now := time.Now()
	f.now = func() time.Time { return now }
	for i := range 3 {
		before := self()
		if _, err := f.check(ctx); !errors.Is(err, ErrDenied) {
			t.Fatalf("check %d without the grant: %v, want ErrDenied", i, err)
		}
		if n := self() - before; n != 1 {
			t.Errorf("check %d made %d requests, want 1", i, n)
		}
	}
	wantClasses(t, log, "denied")
	now = now.Add(24 * time.Hour)
	f.check(ctx)
	wantClasses(t, log, "denied", "denied")
	noSecrets(t, log, secrets)

	g, glog, gsecrets := renewed(t, b, proxy.Addr, map[string]any{"ttl": "5m"}, renewing...)
	if _, err := g.check(ctx); err != nil {
		t.Fatalf("control: a granted token: %v", err)
	}
	b.Revoke(gsecrets[0])
	for i := range 2 {
		before := self()
		if _, err := g.check(ctx); !errors.Is(err, ErrDenied) {
			t.Fatalf("check %d of a revoked token: %v, want ErrDenied", i, err)
		}
		if n := self() - before; n != 1 {
			t.Errorf("check %d of a revoked token made %d requests, want 1", i, n)
		}
	}
	wantClasses(t, glog, "renewed", "denied")
	noSecrets(t, glog, gsecrets)
}

// The checks are made by hand, so no schedule can fall behind a busy host: the token's end leaves 10s
// for the first check to get the whole lifetime, and about 19s past the sleep for the second.
func TestLiveRenewEnding(t *testing.T) {
	t.Parallel()
	b := live(t)
	ctx := t.Context()
	f, log, secrets := renewed(t, b, b.Addr, map[string]any{"ttl": "30s", "explicit_max_ttl": "40s"}, renewing...)
	if _, err := f.check(ctx); err != nil {
		t.Fatal(err)
	}
	wantClasses(t, log, "renewed")
	time.Sleep(11 * time.Second) // under 30s are left before the token's end
	if _, err := f.check(ctx); err != nil {
		t.Fatal(err)
	}
	wantClasses(t, log, "renewed", "ending")
	if err := use(t, b, b.Addr, f); err != nil {
		t.Errorf("control: the token still works when it is reported ending: %v", err)
	}
	if lines := log.all(); len(lines) == 2 && strings.Contains(lines[1], "expires=-") {
		t.Errorf("the ending line names no expiry: %s", lines[1])
	}
	// Past the expiry by this process's clock, with OpenBao refusing the token.
	b.Revoke(secrets[0])
	f.now = func() time.Time { return time.Now().Add(time.Minute) }
	if _, err := f.check(ctx); !errors.Is(err, ErrDenied) {
		t.Fatalf("a check of the token past its end: %v, want ErrDenied", err)
	}
	wantClasses(t, log, "renewed", "ending", "expired")
	noSecrets(t, log, secrets)
}

func TestLiveRenewNotRenewable(t *testing.T) {
	t.Parallel()
	b := live(t)
	proxy := b.Proxy(t)
	f, log, secrets := renewed(t, b, proxy.Addr, map[string]any{"ttl": "1h", "renewable": false}, renewing...)
	for range 2 {
		if _, err := f.check(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	wantClasses(t, log, "ending")
	if n := proxy.Count("/v1/auth/token/renew-self"); n != 0 {
		t.Errorf("%d renewals of a non-renewable token", n)
	}
	noSecrets(t, log, secrets)
}

// A replaced file is used without a restart: at the next check, and on a 403 with one repeat. A
// replacement with a looser mode is unreadable and the held token stays in use.
func TestLiveReplacedFile(t *testing.T) {
	t.Parallel()
	b := live(t)
	ctx := t.Context()
	proxy := b.Proxy(t)
	calls := func() int { return proxy.Count("/v1/transit/") }
	token := func() (string, string) { return b.TokenWith(map[string]any{"ttl": "5m"}, renewing...) }
	a, accessorA := token()
	f, log := newFileTokenAt(t, proxy.Addr, a)
	check := func() {
		t.Helper()
		if _, err := f.check(ctx); err != nil {
			t.Fatalf("check: %v", err)
		}
	}
	check()

	second, accessorB := token()
	replaceToken(t, f.cfg.Path, second, 0o600)
	check()
	b.Revoke(a)
	before := calls()
	if err := use(t, b, proxy.Addr, f); err != nil || calls()-before != 1 {
		t.Fatalf("after the check took the replacement: %v, %d requests, want 1", err, calls()-before)
	}

	third, accessorC := token()
	replaceToken(t, f.cfg.Path, third, 0o600)
	b.Revoke(second)
	before = calls()
	if err := use(t, b, proxy.Addr, f); err != nil || calls()-before != 2 {
		t.Fatalf("on a 403: %v, %d requests, want 2", err, calls()-before)
	}
	check()

	loose, accessorD := token()
	replaceToken(t, f.cfg.Path, loose, 0o644)
	check()
	wantClasses(t, log, "renewed", "unreadable")
	before = calls()
	if err := use(t, b, proxy.Addr, f); err != nil || calls()-before != 1 {
		t.Errorf("the held token beside an unreadable file: %v, %d requests, want 1", err, calls()-before)
	}
	b.Revoke(third)
	before = calls()
	if err := use(t, b, proxy.Addr, f); !errors.Is(err, ErrDenied) || calls()-before != 1 {
		t.Errorf("refused beside an unreadable file: %v, %d requests, want ErrDenied and 1", err, calls()-before)
	}
	noSecrets(t, log, []string{a, accessorA, second, accessorB, third, accessorC, loose, accessorD})
}

// A renewal OpenBao applied and did not answer, followed by no answer until the old expiry has
// passed, is followed by a lookup and a renewal that succeed. With a period of 20 s: check at 0, the
// dropped renewal at 12 s, a check that reads expired at 21 s, while the server holds the token to
// 32 s. A run that overran those bounds proves nothing and is made once more.
func TestLiveRenewAnswerLost(t *testing.T) {
	t.Parallel()
	b := live(t)
	proxy := b.Proxy(t)
	scenario := func() (failure error, overran bool) {
		ctx := context.Background()
		start := time.Now()
		f, log, secrets := renewed(t, b, proxy.Addr, map[string]any{"period": "20s"}, renewing...)
		defer noSecrets(t, log, secrets)
		defer proxy.Down(false)
		defer proxy.Lose("")
		if _, err := f.check(ctx); err != nil {
			return fmt.Errorf("the first check: %w", err), false
		}
		time.Sleep(time.Until(start.Add(12 * time.Second)))
		proxy.Lose("/v1/auth/token/renew-self")
		sent := time.Since(start)
		_, err := f.check(ctx)
		if !errors.Is(err, ErrUnavailable) {
			return fmt.Errorf("the dropped renewal: %v, want ErrUnavailable", err), sent > 19*time.Second
		}
		proxy.Down(true)
		time.Sleep(time.Until(start.Add(21 * time.Second)))
		f.check(ctx)
		if got := classes(log.all()); !slices.Equal(got, []string{"renewed", "unavailable", "expired"}) {
			return fmt.Errorf("status lines %v before the server answers again", got), sent > 19*time.Second
		}
		proxy.Down(false)
		proxy.Lose("")
		asked := time.Since(start)
		lookups, renewals := proxy.Count("/v1/auth/token/lookup-self"), proxy.Count("/v1/auth/token/renew-self")
		late := sent > 19*time.Second || asked > 30*time.Second
		if _, err := f.check(ctx); err != nil {
			return fmt.Errorf("the check after the lost answer: %w", err), late
		}
		if proxy.Count("/v1/auth/token/lookup-self") != lookups+1 || proxy.Count("/v1/auth/token/renew-self") != renewals+1 {
			return errors.New("the check after the lost answer did not look the token up and renew it"), late
		}
		if got := classes(log.all()); got[len(got)-1] != "renewed" {
			return fmt.Errorf("status lines %v, want renewed last", got), late
		}
		return nil, late
	}
	err, overran := scenario()
	if err != nil && overran {
		t.Logf("the run overran its window, repeating: %v", err)
		err, _ = scenario()
	}
	if err != nil {
		t.Error(err)
	}
}

// A periodic token works past the token mount's maximum. Only tuning the root's token/ mount lowers
// that maximum (a tune inside a namespace is accepted and has no effect on 2.6.1), and that changes
// every token of the server while it stands, so the test runs only alone, against a server nothing
// else uses at that moment (mise run go-db runs it after the other tests).
func TestLiveRenewPastMountMax(t *testing.T) {
	if os.Getenv("BW_TEST_BAO_EXCLUSIVE") != "1" {
		t.Skip("BW_TEST_BAO_EXCLUSIVE unset: this test tunes the whole server's token mount")
	}
	b := live(t)
	tune := func(def, max string) {
		t.Helper()
		status, _, err := b.Do(b.Admin(), http.MethodPost, "/v1/sys/auth/token/tune", map[string]string{"default_lease_ttl": def, "max_lease_ttl": max})
		if err != nil || status/100 != 2 {
			t.Fatalf("tuning token/ to %s, %s: status %d, %v", def, max, status, err)
		}
	}
	// The server's defaults, not the values found: a killed run's tune must not be kept. Registered
	// before the tune, so that it runs however the test ends.
	t.Cleanup(func() { tune("0", "0") })
	tune("4s", "8s")
	f, log, secrets := renewed(t, b, b.Addr, map[string]any{"period": "6s"}, renewing...)
	ordinary, _, _ := renewed(t, b, b.Addr, map[string]any{"ttl": "1h"}, renewing...)
	running(t, f)
	running(t, ordinary)
	time.Sleep(14 * time.Second)
	if err := use(t, b, b.Addr, f); err != nil {
		t.Errorf("a periodic token past the 8 s maximum: %v", err)
	}
	if err := use(t, b, b.Addr, ordinary); !errors.Is(err, ErrDenied) {
		t.Errorf("control: an ordinary renewed token past the maximum: %v, want ErrDenied", err)
	}
	wantClasses(t, log, "renewed")
	noSecrets(t, log, secrets)
}

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Credential is what a client authenticates with: a fixed Token, a FileToken, renewed and read
// again from its file, or a SignIn, whose token is replaced when OpenBao refuses it.
type Credential interface {
	// current is the token to send.
	current(ctx context.Context) (Token, error)
}

// replacer is a credential that may hold another token once OpenBao has refused one.
type replacer interface {
	// replace is the token to repeat a call with after OpenBao refused refused, which the call sent
	// at sent: refused itself where there is no other.
	replace(ctx context.Context, refused Token, sent time.Time) (Token, error)
}

func (t Token) current(context.Context) (Token, error) { return t, nil }

// SignInConfig is one identity's pod sign-in (compilation.md §1.1).
type SignInConfig struct {
	Address, Namespace string
	// Mount is the Kubernetes auth method's path below auth/, Role this identity's role in it and
	// TokenFile the projected ServiceAccount token.
	Mount, Role, TokenFile string
	// Identity names the identity in the log.
	Identity string
	// Logf gets one line each time the sign-in's outcome changes.
	Logf func(string, ...any)
}

// SignIn is one identity's OpenBao token, held in memory only and replaced by signing in with the
// pod's token: on first use, and after OpenBao refuses a call with it.
type SignIn struct {
	cfg SignInConfig
	c   *client // no credential: the sign-in request carries no token

	mu       sync.Mutex
	tok      Token
	flight   *flight // the sign-in under way, shared by every caller that needs it
	signedIn atomic.Bool
	last     outcome
	// failure is the last sign-in that failed and failedAt when it did.
	failure  error
	failedAt time.Time
}

type flight struct {
	done chan struct{}
	tok  Token
	err  error
}

type outcome struct {
	status int
	class  string
}

// signInError is a failed sign-in: what a call that needed the token fails with.
type signInError struct{ requestError }

// NewSignIn prepares one identity's sign-in without contacting the provider. The pod token file
// must be readable now: one that is not is a configuration error.
func NewSignIn(cfg SignInConfig) (*SignIn, error) {
	c, err := dial(cfg.Address, cfg.Namespace)
	if err != nil {
		return nil, err
	}
	if err := CheckMount(cfg.Mount); err != nil {
		return nil, err
	}
	if cfg.Role == "" || cfg.Logf == nil {
		return nil, errors.New("provider: a sign-in needs a role and a log")
	}
	if _, err := readPodToken(cfg.TokenFile); err != nil {
		return nil, err
	}
	return &SignIn{cfg: cfg, c: c}, nil
}

// SignedIn reports whether any sign-in has succeeded. It takes no lock: the lock is held across a
// log write, and the readiness probe asking has a deadline.
func (s *SignIn) SignedIn() bool { return s.signedIn.Load() }

// Await signs in, again every interval, until one sign-in has succeeded or ctx ends.
func (s *SignIn) Await(ctx context.Context, every time.Duration) error {
	for {
		_, err := s.current(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
	}
}

func (s *SignIn) current(ctx context.Context) (Token, error) {
	s.mu.Lock()
	if tok := s.tok; tok.p != nil {
		s.mu.Unlock()
		return tok, nil
	}
	return s.join(ctx)
}

// replace is the token that has already replaced refused, or a new sign-in's, which concurrent
// callers share. A sign-in that failed while the call was on its way is the call's too.
func (s *SignIn) replace(ctx context.Context, refused Token, sent time.Time) (Token, error) {
	s.mu.Lock()
	if tok := s.tok; tok.p != refused.p {
		s.mu.Unlock()
		return tok, nil
	}
	if s.flight == nil && s.failedAt.After(sent) {
		defer s.mu.Unlock()
		return Token{}, s.failure
	}
	return s.join(ctx)
}

// join waits for the sign-in under way, starting one if there is none. It is called with mu held
// and releases it. The sign-in runs apart from every caller's context, so one caller giving up
// does not fail the others; the request timeout bounds it.
func (s *SignIn) join(ctx context.Context) (Token, error) {
	f := s.flight
	if f == nil {
		f = &flight{done: make(chan struct{})}
		s.flight = f
		go s.run(context.WithoutCancel(ctx), f)
	}
	s.mu.Unlock()
	select {
	case <-f.done:
		return f.tok, f.err
	case <-ctx.Done():
		return Token{}, s.failed(0, ErrUnavailable, ctx.Err())
	}
}

func (s *SignIn) run(ctx context.Context, f *flight) {
	tok, status, err := s.login(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	o := outcome{status, "signed-in"}
	switch {
	case err == nil:
		s.tok = tok
		s.signedIn.Store(true)
	case errors.Is(err, ErrDenied):
		o.class = "denied"
	default:
		o.class = "unavailable"
	}
	if err != nil {
		s.failure, s.failedAt = err, time.Now()
	}
	if o != s.last {
		s.last = o
		s.cfg.Logf("openbao sign-in: identity=%s role=%s mount=%s status=%d class=%s", s.cfg.Identity, s.cfg.Role, s.cfg.Mount, o.status, o.class)
	}
	f.tok, f.err = tok, err
	s.flight = nil
	close(f.done)
}

func (s *SignIn) path() string { return "/v1/auth/" + s.cfg.Mount + "/login" }

// failed is a sign-in that got no token. The words are this package's own: never a token, nor any
// text of OpenBao's.
func (s *SignIn) failed(status int, kind, cause error) error {
	return &signInError{requestError{method: http.MethodPost, path: s.path(), status: status, kind: kind,
		detail: "the " + s.cfg.Identity + " identity could not sign in", cause: cause}}
}

// login signs in once: POST auth/<mount>/login with the role and the pod token, read again. A 400
// (no such role) or 403 is ErrDenied; every other failure is ErrUnavailable. status is what
// OpenBao answered, 0 when nothing was read.
func (s *SignIn) login(ctx context.Context) (Token, int, error) {
	jwt, err := readPodToken(s.cfg.TokenFile)
	if err != nil {
		return Token{}, 0, s.failed(0, ErrUnavailable, nil)
	}
	body, err := json.Marshal(struct {
		Role string `json:"role"`
		JWT  string `json:"jwt"`
	}{s.cfg.Role, jwt.value()})
	if err != nil {
		return Token{}, 0, s.failed(0, ErrUnavailable, nil)
	}
	a, err := s.c.exchange(ctx, http.MethodPost, s.path(), body, Token{})
	switch {
	// A refusal is one whatever became of its body.
	case a.status == http.StatusBadRequest || a.status == http.StatusForbidden:
		return Token{}, a.status, s.failed(a.status, ErrDenied, nil)
	case err != nil || a.status != http.StatusOK || len(a.body) > maxResponse:
		return Token{}, a.status, s.failed(a.status, ErrUnavailable, nil)
	}
	var out struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	if json.Unmarshal(a.body, &out) != nil || !printable(out.Auth.ClientToken) {
		return Token{}, a.status, s.failed(a.status, ErrUnavailable, nil)
	}
	return Token{p: &out.Auth.ClientToken}, a.status, nil
}

// readPodToken reads the projected ServiceAccount token. The kubelet publishes it through symlinks
// and chooses its mode, so symlinks are followed and the mode is not checked. It must resolve to a
// regular file of at most 64 KiB holding printable ASCII; one trailing newline is removed.
func readPodToken(path string) (Token, error) {
	// O_NONBLOCK: as ReadTokenFile, so a FIFO is refused and not waited for.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Token{}, fmt.Errorf("provider: pod token file: %w", err)
	}
	defer f.Close()
	return readToken(f, "pod token file")
}

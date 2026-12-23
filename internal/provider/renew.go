package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"
)

// The bounds of the wait between two checks of a file token (compilation.md §1.1.1).
const (
	minCheckWait = time.Second
	maxCheckWait = time.Hour
	retryWait    = time.Minute
)

// FileTokenConfig is one identity's token file (compilation.md §1.1.1).
type FileTokenConfig struct {
	Address, Namespace string
	// Identity names the identity in the log.
	Identity, Path string
	// Logf gets one line each time the token's status changes, and once a day while the status is
	// not renewed. nil logs nothing.
	Logf func(string, ...any)
}

// FileToken is one identity's token read from a file: looked up and renewed by Run or Check, and
// replaced by what the file holds at each check and when OpenBao refuses a call with it.
type FileToken struct {
	cfg      FileTokenConfig
	c        *client // no credential: each request names its token
	now      func() time.Time
	readFile func(string) (Token, error)
	// taken holds one value once a refused call has taken up another token, which Run then checks.
	taken chan struct{}

	// read serialises the reads of the file; readAt is when the last one ended.
	read   sync.Mutex
	readAt time.Time

	mu    sync.Mutex
	tok   Token
	lease lease // what OpenBao said of tok
	// class and logged are the status last written to the log and when.
	class  string
	logged time.Time
}

// lease is what the checks of one token have learnt of it.
type lease struct {
	// answered is that the last check succeeded, so the next needs no lookup.
	answered bool
	// found is that a lookup succeeded at least once: the fields below are OpenBao's.
	found  bool
	expiry time.Time // zero: none
	// renewable, and bounded: not periodic, or with an explicit maximum.
	renewable, bounded bool
	creation, granted  time.Duration // the lifetime it was made with, and the last renewal's
}

// NewFileToken reads the file at once, so that one that cannot be read ends the start. It contacts
// no server.
func NewFileToken(cfg FileTokenConfig) (*FileToken, error) {
	c, err := dial(cfg.Address, cfg.Namespace)
	if err != nil {
		return nil, err
	}
	tok, err := ReadTokenFile(cfg.Path)
	if err != nil {
		return nil, err
	}
	return &FileToken{cfg: cfg, c: c, tok: tok, now: time.Now, readFile: ReadTokenFile, taken: make(chan struct{}, 1)}, nil
}

func (f *FileToken) current(context.Context) (Token, error) { return f.held(), nil }

func (f *FileToken) held() Token {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tok
}

// reload reads the file and takes up a token that differs from the one held, reporting whether it
// did. A file that cannot be read leaves the held token. It is called with read held.
func (f *FileToken) reload() (bool, error) {
	tok, err := f.readFile(f.cfg.Path)
	f.readAt = time.Now()
	if err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if tok.value() == f.tok.value() {
		return false, nil
	}
	f.tok, f.lease = tok, lease{}
	return true, nil
}

// replace rereads the file for a call OpenBao refused. Calls refused at the same time share one
// read. It never fails: with no other token the refused one is returned, and the call's answer
// stands.
func (f *FileToken) replace(_ context.Context, refused Token, _ time.Time) (Token, error) {
	at := time.Now()
	f.read.Lock()
	defer f.read.Unlock()
	if tok := f.held(); tok.p != refused.p || f.readAt.After(at) {
		return tok, nil
	}
	if changed, _ := f.reload(); changed {
		select {
		case f.taken <- struct{}{}:
		default:
		}
	}
	return f.held(), nil
}

// Run checks the token at once, then when half of the lifetime it has left has passed, at least a
// second and at most an hour after the last check, until ctx ends. It returns for nothing else.
func (f *FileToken) Run(ctx context.Context) {
	for {
		wait, _ := f.check(ctx)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-f.taken:
			timer.Stop()
		}
	}
}

// Check makes one check. It returns the lookup or renewal that failed, if one did.
func (f *FileToken) Check(ctx context.Context) error {
	_, err := f.check(ctx)
	return err
}

// check reads the file, looks up a token it has not looked up or whose last check did not succeed,
// and renews one that is renewable and has an expiry. wait is how long until the next check.
func (f *FileToken) check(ctx context.Context) (wait time.Duration, err error) {
	f.read.Lock()
	_, unreadable := f.reload()
	// This check sees every replacement made so far, so a wake-up still pending is answered by it.
	// Under read, no refused call can take up another token between the two.
	select {
	case <-f.taken:
	default:
	}
	f.mu.Lock()
	tok, l := f.tok, f.lease
	f.mu.Unlock()
	f.read.Unlock()
	// No lock is held across a request: a check delays no call.
	status, err := f.renewOnce(ctx, tok, &l)
	if ctx.Err() != nil {
		return 0, err
	}

	f.mu.Lock()
	if f.tok.p != tok.p {
		// Replaced meanwhile: this answer is of the old token. The replacement woke Run, so the wait
		// only has to be long enough not to check the new one a second time.
		f.mu.Unlock()
		return minCheckWait, err
	}
	f.lease = l
	now := f.now()
	line := f.note(now, l.status(now, unreadable, err), status)
	f.mu.Unlock()
	// Written with no lock held: every call takes mu, and a log that blocks delays none.
	if line != nil {
		line()
	}
	return nextCheck(now, l.expiry, err != nil), err
}

// renewOnce does the requests of one check on tok, and records what they answer in l. status is the
// last answer's HTTP status, 0 when there was none or no request.
func (f *FileToken) renewOnce(ctx context.Context, tok Token, l *lease) (status int, err error) {
	if !l.answered {
		if status, err = f.lookup(ctx, tok, l); err != nil {
			return status, err
		}
	}
	l.answered = false
	// A token replaced during the lookup is no longer the file's, and is not renewed.
	if f.held().p != tok.p {
		return status, nil
	}
	if l.renewable && !l.expiry.IsZero() {
		if status, err = f.renew(ctx, tok, l); err != nil {
			return status, err
		}
	}
	l.answered = true
	return status, nil
}

// lookup asks what tok is. The answer holds the token itself, as id: only the fields named here are
// decoded.
func (f *FileToken) lookup(ctx context.Context, tok Token, l *lease) (int, error) {
	var out struct {
		Data struct {
			TTL            int64           `json:"ttl"`
			ExpireTime     json.RawMessage `json:"expire_time"`
			Renewable      bool            `json:"renewable"`
			Period         int64           `json:"period"`
			ExplicitMaxTTL int64           `json:"explicit_max_ttl"`
			CreationTTL    int64           `json:"creation_ttl"`
		} `json:"data"`
	}
	sent := f.now()
	r, status, err := f.self(ctx, http.MethodGet, "/v1/auth/token/lookup-self", tok)
	if err != nil {
		return status, err
	}
	if err := r.decode(&out); err != nil {
		return status, err
	}
	d := out.Data
	if d.ExpireTime == nil {
		return status, r.bad("the lookup names no expire_time")
	}
	l.found, l.expiry = true, time.Time{}
	if string(d.ExpireTime) != "null" {
		l.expiry = sent.Add(time.Duration(d.TTL) * time.Second)
	}
	l.renewable, l.bounded = d.Renewable, d.Period == 0 || d.ExplicitMaxTTL != 0
	l.creation = time.Duration(d.CreationTTL) * time.Second
	l.granted = l.creation
	return status, nil
}

// renew renews tok without an increment, so that OpenBao grants what the token was made with.
func (f *FileToken) renew(ctx context.Context, tok Token, l *lease) (int, error) {
	sent := f.now()
	r, status, err := f.self(ctx, http.MethodPost, "/v1/auth/token/renew-self", tok)
	if err != nil {
		return status, err
	}
	var out struct {
		Auth struct {
			LeaseDuration int64 `json:"lease_duration"`
		} `json:"auth"`
	}
	if err := r.decode(&out); err != nil {
		return status, err
	}
	if out.Auth.LeaseDuration <= 0 {
		return status, r.bad("the renewal grants no lifetime")
	}
	l.granted = time.Duration(out.Auth.LeaseDuration) * time.Second
	l.expiry, l.answered = sent.Add(l.granted), true
	return status, nil
}

// self sends one request about tok itself. It uses exchange and never send: a 403 here is the
// token's status, not a call to repeat with another one.
func (f *FileToken) self(ctx context.Context, method, path string, tok Token) (*response, int, error) {
	a, err := f.c.exchange(ctx, method, path, nil, tok)
	fail := func(kind error, detail string) (*response, int, error) {
		return nil, a.status, &requestError{method: method, path: path, status: a.status, kind: kind, detail: detail}
	}
	switch {
	case a.status == http.StatusForbidden:
		return fail(ErrDenied, "")
	case err != nil:
		return nil, a.status, err
	case a.status == http.StatusServiceUnavailable || a.status == http.StatusTooManyRequests:
		return fail(ErrUnavailable, "")
	case a.status != http.StatusOK:
		return fail(ErrStatus, "")
	case len(a.body) > maxResponse:
		return fail(ErrProtocol, "the response exceeds 4 MiB")
	}
	return &response{method: method, path: path, status: a.status, body: a.body}, a.status, nil
}

// status is the first of compilation.md §1.1.1's statuses that applies after a check.
func (l lease) status(now time.Time, unreadable, err error) string {
	switch {
	case !l.expiry.IsZero() && !now.Before(l.expiry):
		return "expired"
	case unreadable != nil:
		return "unreadable"
	case errors.Is(err, ErrDenied):
		return "denied"
	case err != nil:
		return "unavailable"
	case !l.expiry.IsZero() && (!l.renewable || l.bounded && l.granted < l.creation):
		return "ending"
	}
	return "renewed"
}

// note returns the write of the line compilation.md §1.1.1 asks for, on a change of status and once
// a day while it is not renewed, or nil where none is due. It is called with mu held, the write
// without it. The line holds this package's own words, numbers and a time: no token, no accessor and
// no text of OpenBao's.
func (f *FileToken) note(now time.Time, class string, status int) func() {
	if f.lease.found && f.lease.expiry.IsZero() {
		return nil // a token with no expiry
	}
	if class == f.class && (class == "renewed" || now.Sub(f.logged) < 24*time.Hour) {
		return nil
	}
	f.class, f.logged = class, now
	if f.cfg.Logf == nil {
		return nil
	}
	expires := "-"
	if !f.lease.expiry.IsZero() {
		expires = f.lease.expiry.UTC().Format(time.RFC3339)
	}
	return func() {
		f.cfg.Logf("openbao token: identity=%s status=%s http=%d expires=%s", f.cfg.Identity, class, status, expires)
	}
}

// nextCheck is how long after a check the next one is made: half of the lifetime left, at least a
// second and at most an hour; after a check that failed, at most a minute; and a minute once the
// expiry has passed, which may be too early where a renewal's answer was lost.
func nextCheck(now, expiry time.Time, failed bool) time.Duration {
	longest := maxCheckWait
	if failed {
		longest = retryWait
	}
	if expiry.IsZero() {
		return longest
	}
	left := expiry.Sub(now)
	if left <= 0 {
		return retryWait
	}
	return max(min(left/2, longest), minCheckWait)
}

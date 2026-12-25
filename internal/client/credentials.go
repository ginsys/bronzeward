package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Tokens are an OIDC context's stored sign-in (client-contracts.md §9.2 item 3). No command prints
// them, and none goes into argv, the contexts file or the environment (§9.2 item 4).
type Tokens struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken,omitempty"`
}

// renewBefore is how long before its expiry an access token is renewed (§9.5 item 1).
var renewBefore = 60 * time.Second // a variable for tests

// TokenFile is the context's D2 (b) token file, "" without the opt-in. BRONZEWARD_TOKEN_FILE
// overrides its path only in a context that has one (§9.2 item 3).
func (x *Context) TokenFile() string {
	if x.OIDC == nil || x.OIDC.TokenFile == "" {
		return ""
	}
	if p := os.Getenv("BRONZEWARD_TOKEN_FILE"); p != "" {
		return p
	}
	return x.OIDC.TokenFile
}

// ReadTokens reads a token file; a missing file is no sign-in. A file holding an automation token
// is refused: it is the operator's, never this client's own credential. An error shows the path,
// which the contexts file chose, escaped.
func ReadTokens(p string) (tok *Tokens, err error) {
	defer func() { err = printableError(err) }()
	b, err := readOwnerOnly(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("token file %s: %w", printable(p), err)
	}
	if automation(b) {
		return nil, automationFile(p)
	}
	var t Tokens
	if !own(b) || json.Unmarshal(b, &t) != nil {
		return nil, fmt.Errorf("token file %s holds neither bronzewardctl's tokens nor an automation token; bronzewardctl leaves it as it is. "+
			"Point oidc.tokenFile, or BRONZEWARD_TOKEN_FILE, at bronzewardctl's own token file, or move this file away", printable(p))
	}
	if t.AccessToken == "" {
		return &t, fmt.Errorf("token file %s: %w", printable(p), ErrNotTokenFile)
	}
	return &t, nil
}

// own: b is the client's own document, one JSON object with no key but the ones it writes, spelled
// as it writes them, each once and a string; ReadTokens' json.Unmarshal refuses anything after it
// but JSON whitespace. Any other file at the path is someone else's, and is never used or removed.
func own(b []byte) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		k, err := d.Token()
		key, _ := k.(string)
		if err != nil || key != "accessToken" && key != "refreshToken" || seen[key] {
			return false
		}
		seen[key] = true
		v, err := d.Token()
		if _, ok := v.(string); err != nil || !ok {
			return false
		}
	}
	t, err := d.Token()
	return err == nil && t == json.Delim('}')
}

// ErrNotTokenFile is the client's own token document without an access token; ReadTokens returns
// it with the document, whose refresh token logout still revokes.
var ErrNotTokenFile = errors.New("it holds no access token")

// automation is the content of a file holding an automation token, as automationToken reads one.
func automation(b []byte) bool { return bytes.HasPrefix(bytes.TrimSpace(b), []byte("bwt_")) }

func automationFile(p string) error {
	return fmt.Errorf("token file %s holds an automation token; bronzewardctl neither signs in with it nor writes or clears it", printable(p))
}

// operators refuses to replace or remove a file that holds an automation token (§9.2 item 3).
func operators(p string) error {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 4096)
	n, _ := io.ReadFull(f, head)
	if automation(head[:n]) {
		return automationFile(p)
	}
	return nil
}

// WriteTokens replaces the token file whole, owner-only, through a rename.
func WriteTokens(p string, t *Tokens) (err error) {
	defer func() { err = printableError(err) }()
	if err := operators(p); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".bronzewardctl-tokens-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// ClearTokens removes the token file, as logout and an identity-revoked answer do (§8.2), under
// the renewal lock, so that a renewal in another process finds it gone instead of writing it back.
// It returns the tokens it removed, read under the lock, and nil when there was no file. A file of
// this client's that holds no access token is removed too, reported as ErrNotTokenFile; any other
// file is left as it is, and so is one that match, when given, refuses (ErrOtherSignIn).
func ClearTokens(p string, match func(*Tokens) bool) (tok *Tokens, err error) {
	defer func() { err = printableError(err) }()
	if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
		return nil, nil // nothing to clear, so no lock file is made either
	}
	unlock, err := renewalLock(p + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	t, err := ReadTokens(p)
	if err != nil && !errors.Is(err, ErrNotTokenFile) || t == nil && err == nil {
		return nil, err
	}
	if match != nil && !match(t) {
		return t, ErrOtherSignIn
	}
	if rm := os.Remove(p); rm != nil && !errors.Is(rm, os.ErrNotExist) {
		return nil, rm
	}
	return t, err
}

// ErrOtherSignIn: the store holds another sign-in than the one a clear was to remove.
var ErrOtherSignIn = errors.New("another sign-in is stored now")

// Claims are an access token's payload, read without verification: the client's own reading
// (§9.2 item 5, §9.6), never the server's reason.
type Claims struct {
	Issuer   string          `json:"iss"`
	Subject  string          `json:"sub"`
	Audience audience        `json:"aud"`
	Expiry   float64         `json:"exp"`
	IssuedAt float64         `json:"iat"`
	Groups   json.RawMessage `json:"groups"`
	ID       string          `json:"jti"`
	// Present, even as null, they mark an ID token, as the server counts them (auth.go idToken).
	Nonce  json.RawMessage `json:"nonce"`
	AtHash json.RawMessage `json:"at_hash"`
}

type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*a = audience{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(a))
}

// ReadClaims decodes a JWT's payload; nil when it is no JWT.
func ReadClaims(token string) *Claims {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	var c Claims
	if err != nil || json.Unmarshal(b, &c) != nil {
		return nil
	}
	return &c
}

// ExpiresAt is the token's exp.
func (c *Claims) ExpiresAt() time.Time { return time.Unix(int64(c.Expiry), 0) }

// signIn is an OIDC context's sign-in for one command.
type signIn struct {
	store  *store
	tokens *Tokens
	failed bool // a renewal failed; this command does not try again
}

// openSignIn reads the context's stored sign-in. Without a store (D2 (a)) each command signs in
// for itself, unless --no-input forbids it: in this host's browser on a desktop, else with the
// device grant (decision D4 (a)). With --no-input the credential store shows no unlock prompt
// either: a locked one is refused. A store that exists and fails, a locked one included, stops the
// command before any sign-in starts, with or without --no-input (store.load).
func openSignIn(x *Context, noInput bool, prompts, verbose io.Writer) (*signIn, error) {
	s := &signIn{store: openStore(x, noInput)}
	t, err := s.store.load()
	switch {
	case err != nil:
		return nil, err
	case t == nil && s.store.none == "":
		return nil, fmt.Errorf("not signed in: nothing is stored in %s; sign in with %s", s.store.kept(), x.Command("login"))
	case t == nil && noInput:
		return nil, fmt.Errorf("not signed in: the sign-in is kept in %s, so each command signs in for itself, which --no-input forbids", s.store.kept())
	case t == nil:
		if t, err = Login(x, !desktop(), prompts, verbose); err != nil {
			return nil, err
		}
	}
	s.tokens = t
	return s, nil
}

// expiring: less than renewBefore of the access token's life is left, by this host's clock.
func (s *signIn) expiring() bool {
	c := ReadClaims(s.tokens.AccessToken)
	return c != nil && time.Until(c.ExpiresAt()) < renewBefore
}

// dropBound bounds the revocation of a dropped refresh token, which the command that renewed waits
// for (§9.5 item 5).
const dropBound = 10 * time.Second

// renew replaces the access token (§9.5). A failure leaves the current token in use. A refresh
// token the provider did not rotate is revoked once the renewal is stored and its lock released
// (§9.5 item 5); a revocation that fails is a notice and not the renewal's failure.
func (c *Client) renew() error {
	dropped, err := c.replace()
	c.signIn.failed = c.signIn.failed || err != nil
	if dropped != "" {
		if rerr := Revoke(c.Context, dropped, dropBound, c.verbose); rerr != nil {
			fmt.Fprintf(c.Notices, "%s: the dropped refresh token is not revoked, so it stays usable until the identity provider expires it: %s.\n",
				c.Context.Where(), Shown(rerr))
		}
	}
	return err
}

// replace is renew under the token file's renewal lock (decision T6 of #254): once it holds the
// lock it reads the stored sign-in again and uses the pair another process stored meanwhile instead
// of refreshing, since a rotated refresh token works once. dropped is the unrotated refresh token
// the stored sign-in no longer holds, "" for none and after any failure.
func (c *Client) replace() (dropped string, err error) {
	s := c.signIn
	unlock, err := s.store.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	old := s.tokens
	// Strictly: a credential store that fails now must not read as empty, or the refresh token it
	// still holds would be redeemed and the rotated one never kept.
	t, err := s.store.readHeld()
	if err != nil {
		return "", err
	}
	if t == nil && s.store.none == "" {
		// Logout or an identity-revoked answer removed it meanwhile: never write it back.
		s.tokens = &Tokens{AccessToken: old.AccessToken}
		return "", errors.New("the stored sign-in was removed meanwhile, so it is not renewed")
	}
	if t != nil && *t != *old {
		c.adopt(t)
		return "", nil
	}
	if old.RefreshToken == "" {
		return "", errors.New("no refresh token is kept, so the sign-in cannot be renewed")
	}
	t, err = refresh(c.Context, old.RefreshToken, c.verbose)
	if err != nil {
		return "", err
	}
	if t.RefreshToken == old.RefreshToken {
		// Without rotation no refresh token is kept (§9.1 item 3).
		dropped, t.RefreshToken = t.RefreshToken, ""
		fmt.Fprintf(c.Notices, "%s: the identity provider did not rotate the refresh token, so none is kept%s.\n", c.Context.Where(), atExpiry(t.AccessToken))
	}
	if err := s.store.save(t); err != nil {
		return "", err
	}
	c.adopt(t)
	return dropped, nil
}

// adopt switches to t, showing a different subject or issuer as a new sign-in (§9.5 item 2).
func (c *Client) adopt(t *Tokens) {
	was, now := ReadClaims(c.signIn.tokens.AccessToken), ReadClaims(t.AccessToken)
	if was != nil && now != nil && (was.Subject != now.Subject || was.Issuer != now.Issuer) {
		fmt.Fprintf(c.Notices, "%s: a new sign-in: the renewed token is for %s at %s, not %s at %s.\n",
			c.Context.Where(), printable(now.Subject), printable(now.Issuer), printable(was.Subject), printable(was.Issuer))
	}
	c.signIn.tokens, c.token = t, t.AccessToken
}

// renewalLock takes a renewal lock (§9.2 item 3), the file l, which holds nothing secret. A token
// file's is the file p.lock beside it: it belongs to the file, not the context, so contexts that
// share a token file (BRONZEWARD_TOKEN_FILE overrides every one) renew one at a time.
//
// It waits at most lockBound (§9.2 item 3, ginsys/bronzeward#437): longer than a holder can
// legitimately keep it, a renewal's bounded read, refresh and write together, so a holder that
// still has it is taken to hang. The wait is a blocking flock, not a LOCK_NB poll: the kernel
// then hands the lock to waiters in its own order, and lists each waiter in /proc/locks, which the
// process tests read to order their steps. A flock given up on is left to finish, and the lock it
// then takes is released at once.
func renewalLock(l string) (unlock func(), err error) {
	defer func() { err = printableError(err) }() // the path comes from the contexts file
	if err := os.MkdirAll(filepath.Dir(l), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(l, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	got := make(chan error, 1)
	go func() { got <- syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }()
	select {
	case err := <-got:
		if err != nil {
			f.Close()
			return nil, err
		}
		return func() { f.Close() }, nil
	case <-time.After(lockBound):
		released := lateReleased
		go func() { <-got; f.Close(); released(f) }()
		return nil, fmt.Errorf("another bronzewardctl process holds the renewal lock %s and did not release it within four minutes, so the stored sign-in was not changed", l)
	}
}

// lockBound is how long renewalLock waits for another process's lock. lateReleased runs once a
// given-up wait's late lock is released, with the lock's file, so a test can wait for that release
// and keep the file from a finalizer that closes it.
var (
	lockBound    = 4 * time.Minute
	lateReleased = func(*os.File) {}
)

// discover reads the provider's discovery document through issuerClient; it returns that client
// and a context that carries it, which ends after d. The issuer is checked first, as context add
// checks it: logout reaches here without Open, and a hand-edited plain http issuer would let an
// on-path host name the endpoint the refresh token is sent to.
func discover(x *Context, d time.Duration, verbose io.Writer) (context.Context, context.CancelFunc, *http.Client, *oidc.Provider, error) {
	if err := endpoint(x.OIDC.Issuer, "oidc.issuer"); err != nil {
		return nil, nil, nil, nil, err
	}
	hc, err := issuerClient(x, verbose)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(context.Background(), hc), d)
	p, err := oidc.NewProvider(ctx, x.OIDC.Issuer)
	if err != nil {
		cancel()
		return nil, nil, nil, nil, discoveryError(x.OIDC.Issuer, err)
	}
	return ctx, cancel, hc, p, nil
}

// discoveryError is a failed discovery as shown. A transport error is shown as remoteFailure shows
// it. go-oidc's other errors quote what the provider sent (its reason phrase, its response body, the
// issuer it names), which is not shown: only the status of a refusal, which go-oidc puts first,
// followed by the reason phrase or, when the status line has none, by a colon.
func discoveryError(iss string, err error) error {
	var ue *url.Error
	var me *oidc.IssuerMismatchError
	var rr *refusedRedirect
	switch s := err.Error(); {
	case errors.As(err, &rr):
		return fmt.Errorf("the identity provider %s: %w", iss, rr)
	case errors.As(err, &ue):
		return fmt.Errorf("cannot reach the identity provider %s: %w", iss, remoteFailure(err))
	case errors.As(err, &me):
		return fmt.Errorf("the identity provider %s: its discovery document names another issuer", iss)
	case len(s) > 4 && (s[3] == ' ' || s[3] == ':'):
		if status, e := strconv.Atoi(s[:3]); e == nil && http.StatusText(status) != "" {
			return fmt.Errorf("the identity provider %s refused its discovery: %s", iss, refusal(status, ""))
		}
	}
	return fmt.Errorf("the identity provider %s: its discovery document could not be read", iss)
}

// ErrNoRevocation: the provider's discovery names no revocation_endpoint.
var ErrNoRevocation = errors.New("the identity provider offers no revocation endpoint")

// Revoke revokes a refresh token at the provider's revocation endpoint (RFC 7009, §9.7 item 1), as
// a public client: its ID in the form, no secret. A redirect is not followed: it would resend the
// token elsewhere, or turn the POST into a GET whose 200 revokes nothing. Only the status and the
// provider's error code are shown, never its response body. Discovery and revocation together end
// after bound.
func Revoke(x *Context, rt string, bound time.Duration, verbose io.Writer) error {
	ctx, cancel, hc, p, err := discover(x, bound, verbose)
	if err != nil {
		return err
	}
	defer cancel()
	var d struct {
		URL string `json:"revocation_endpoint"`
	}
	if err := p.Claims(&d); err != nil {
		return errors.New("the identity provider's revocation_endpoint is not a string")
	}
	if d.URL == "" {
		return ErrNoRevocation
	}
	if err := providerEndpoint(d.URL, "the identity provider's revocation_endpoint"); err != nil {
		return err
	}
	form := url.Values{"token": {rt}, "token_type_hint": {"refresh_token"}, "client_id": {x.OIDC.ClientID}}
	q, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	once := *hc
	once.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r, err := once.Do(q)
	if err != nil {
		return fmt.Errorf("revoking at the identity provider %s: %w", x.OIDC.Issuer, remoteFailure(err))
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusOK {
		return nil
	}
	var e struct {
		Code string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&e) // a body that is no error document names no code
	return fmt.Errorf("the identity provider %s refused the revocation: %s", x.OIDC.Issuer, refusal(r.StatusCode, e.Code))
}

// refresh redeems the refresh token at the provider's token endpoint, found by its discovery.
func refresh(x *Context, rt string, verbose io.Writer) (*Tokens, error) {
	i, cancel, err := openIDP(x, time.Minute, verbose)
	if err != nil {
		return nil, err
	}
	defer cancel()
	// AuthStyleInParams (openIDP): auto-detection would redeem a refused token twice.
	t, err := i.conf.TokenSource(i.ctx, &oauth2.Token{RefreshToken: rt}).Token()
	if err != nil {
		return nil, i.refusal(x, "renewal", "renewing", err)
	}
	return &Tokens{AccessToken: t.AccessToken, RefreshToken: t.RefreshToken}, nil
}

// issuerClient is the http client toward the identity provider: the TLS rules of §6, trust from
// oidc.certificateAuthority, and redirects followed only to https or loopback (§6 item 7). verbose,
// when set, is told of a proxy.
func issuerClient(x *Context, verbose io.Writer) (*http.Client, error) {
	y := *x
	y.CertificateAuthority = x.OIDC.CertificateAuthority
	hc, err := httpClient(&y, verbose)
	if err != nil {
		return nil, err
	}
	hc.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		// Go drops an empty fragment from the target and percent-encodes a C1 control in its path,
		// so the Location header is checked as sent, too.
		l := ""
		if r.Response != nil {
			l = r.Response.Header.Get("Location")
		}
		if len(via) >= 10 || strings.Contains(l, "#") || printable(l) != l || providerEndpoint(r.URL.String(), "redirect") != nil {
			return &refusedRedirect{to: r.URL, many: len(via) >= 10}
		}
		return nil
	}
	return hc, nil
}

// lifetimeRefusal is what both clients say of a token that lives longer than the server accepts
// (§9.6), from seconds; web/src/lifetime-cases.json holds the cases of both.
func lifetimeRefusal(lives, max float64) string {
	accepted := duration(max)
	return fmt.Sprintf("Not accepted: this sign-in token lives %s, and this server accepts at most %s. Have the identity provider's access-token lifetime shortened to %s or less, or have the server's auth.oidc.maxTokenLifetime raised.",
		duration(lives), accepted, accepted)
}

// duration is whole seconds in words: "1 hour 30 minutes".
func duration(seconds float64) string {
	var parts []string
	rest := int64(seconds)
	for _, u := range []struct {
		seconds int64
		name    string
	}{{3600, "hour"}, {60, "minute"}, {1, "second"}} {
		if n := rest / u.seconds; n > 0 {
			rest %= u.seconds
			if n > 1 {
				parts = append(parts, fmt.Sprintf("%d %ss", n, u.name))
			} else {
				parts = append(parts, "1 "+u.name)
			}
		}
	}
	return strings.Join(parts, " ")
}

// reading is the client's own reading of an access token the server answered 401 to (§9.6),
// labelled as such; the server's 401 carries no reason but the lifetime (signedIn).
func (c *Client) reading() string {
	x, t := c.Context, ReadClaims(c.token)
	say := func(s string) string {
		return "bronzewardctl's own reading of the token, not the server's reason: " + s
	}
	switch {
	case t == nil:
		// Without a signed JWT's three parts the server refuses every token the provider issues so.
		if opaque(c.token) {
			return say("The access token is not a signed JWT; the identity provider must issue JWT access tokens to this client, and signing in again does not help.")
		}
	case time.Now().After(t.ExpiresAt()):
		return say("Your sign-in expired: sign in again.")
	case t.Issuer != x.OIDC.Issuer:
		return say(fmt.Sprintf("The token is from %s; this context expects %s. Check the context or the server's configuration.", t.Issuer, x.OIDC.Issuer))
	case x.OIDC.Audience != "" && !slices.Contains(t.Audience, x.OIDC.Audience):
		return say(fmt.Sprintf("The token is not issued for %s; the identity provider needs an audience mapping.", x.OIDC.Audience))
	case x.MaxTokenLifetimeSeconds > 0 && t.Expiry-t.IssuedAt > float64(x.MaxTokenLifetimeSeconds):
		return say(lifetimeRefusal(t.Expiry-t.IssuedAt, float64(x.MaxTokenLifetimeSeconds)))
	case t.Nonce != nil || t.AtHash != nil || t.ID == "":
		return say("The identity provider sent an ID token, or an access token without jti; the client or the provider's configuration is at fault.")
	}
	return say(fmt.Sprintf("Not accepted by %s: sign in again.", x.Where()))
}

// signedIn completes a refusal of a sign-in (§8.2, §9.6): a 401 with the cause the server named,
// else with the client's own reading, and an identity-revoked answer by clearing the stored
// sign-in, which is not replaced: signing in again cannot restore access the installation revoked.
func (c *Client) signedIn(p *Problem) {
	if c.signIn == nil {
		return
	}
	switch {
	case p.Status == http.StatusUnauthorized:
		max, named := p.Doc["maxTokenLifetimeSeconds"].(float64)
		if t := ReadClaims(c.token); named && t != nil && t.Expiry > t.IssuedAt {
			p.Reading = lifetimeRefusal(t.Expiry-t.IssuedAt, max)
		} else {
			p.Reading = c.reading()
		}
	case p.Code() == "identity-revoked" && c.signIn.store.none == "":
		// Only the refused identity's sign-in is cleared: another process may have stored a new
		// sign-in, for another subject or issuer, while this request was in flight.
		t, err := c.signIn.store.clear(func(t *Tokens) bool { return sameIdentity(t.AccessToken, c.token) })
		switch {
		case errors.Is(err, ErrOtherSignIn):
			if now := ReadClaims(t.AccessToken); now != nil {
				p.Cleared = fmt.Sprintf("The stored sign-in is now for %s at %s, not the refused identity, and is kept.", now.Subject, now.Issuer)
			} else {
				p.Cleared = "The stored sign-in now holds no readable identity, so it is not known to be the refused one, and is kept."
			}
		case err != nil && !errors.Is(err, ErrNotTokenFile):
			p.Cleared = fmt.Sprintf("Clearing the stored sign-in failed: %v.", err)
		default:
			p.Cleared = "The stored sign-in was cleared; signing in again does not restore access."
		}
	}
}

// sameIdentity: the stored access token is the refused one, or both carry the same subject at the
// same issuer. A token whose claims cannot be read, such as a document's without an access token,
// is not known to be the refused identity, so it does not match.
func sameIdentity(stored, refused string) bool {
	if stored != "" && stored == refused {
		return true
	}
	a, b := ReadClaims(stored), ReadClaims(refused)
	return a != nil && b != nil && a.Subject == b.Subject && a.Issuer == b.Issuer
}

// Subject is the signed-in subject by the client's reading, "" for automation.
func (c *Client) Subject() string {
	if t := ReadClaims(c.token); c.signIn != nil && t != nil {
		return t.Subject
	}
	return ""
}

// TokenClaims is the client's reading of an OIDC context's access token, nil for automation.
func (c *Client) TokenClaims() *Claims {
	if c.signIn == nil {
		return nil
	}
	return ReadClaims(c.token)
}

// opaque is a provider's token without a signed JWT's three parts, which the server refuses however
// often the operator signs in (§9.6). The automation prefix takes another check (internal/auth).
func opaque(token string) bool {
	return strings.Count(token, ".") != 2 && !strings.HasPrefix(token, "bwt_")
}

// atExpiry is the renewal notice's hint, left out where a new sign-in would be refused the same way.
func atExpiry(token string) string {
	if opaque(token) {
		return ""
	}
	return "; sign in again when this access token expires"
}

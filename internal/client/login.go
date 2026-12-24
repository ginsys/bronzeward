package client

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// idp is a context's identity provider, read from its discovery document for one command.
type idp struct {
	ctx  context.Context
	hc   *http.Client
	p    *oidc.Provider
	conf oauth2.Config
}

// openIDP reads the discovery document (discover), within d. Every endpoint it uses must be https
// or loopback (§6 item 1), and the client, being public, sends its ID in the form.
func openIDP(x *Context, d time.Duration, verbose io.Writer) (*idp, context.CancelFunc, error) {
	ctx, cancel, hc, p, err := discover(x, d, verbose)
	if err != nil {
		return nil, nil, err
	}
	var keys struct {
		URI string `json:"jwks_uri"`
	}
	if err := p.Claims(&keys); err != nil {
		// json's error would quote the document's value.
		cancel()
		return nil, nil, fmt.Errorf("the identity provider %s: its discovery document's jwks_uri could not be read", x.OIDC.Issuer)
	}
	ep := p.Endpoint()
	ep.AuthStyle = oauth2.AuthStyleInParams
	for _, u := range [][2]string{{"authorization_endpoint", ep.AuthURL}, {"token_endpoint", ep.TokenURL}, {"device_authorization_endpoint", ep.DeviceAuthURL}, {"jwks_uri", keys.URI}} {
		if u[1] != "" {
			if err := providerEndpoint(u[1], "the identity provider's "+u[0]); err != nil {
				cancel()
				return nil, nil, err
			}
		}
	}
	scopes := x.OIDC.Scopes
	if !slices.Contains(scopes, "openid") {
		scopes = append([]string{"openid"}, scopes...)
	}
	return &idp{ctx: ctx, hc: hc, p: p, conf: oauth2.Config{ClientID: x.OIDC.ClientID, Endpoint: ep, Scopes: scopes}}, cancel, nil
}

// refusal shows a token endpoint's refusal by its status and error code only, never its body
// (refusal); doing names the attempt in any other failure. A transport error or a timeout is
// shown as remoteFailure shows it; any other error is oauth2's reading of the answer, which may
// quote the answer's tokens, so it is not.
func (i *idp) refusal(x *Context, what, doing string, err error) error {
	var re *oauth2.RetrieveError
	var ue *url.Error
	switch {
	case errors.As(err, &re):
		return fmt.Errorf("the identity provider %s refused the %s: %s", x.OIDC.Issuer, what, refusal(re.Response.StatusCode, re.ErrorCode))
	case errors.As(err, &ue), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return fmt.Errorf("%s at the identity provider %s: %w", doing, x.OIDC.Issuer, remoteFailure(err))
	}
	return fmt.Errorf("%s at the identity provider %s: its answer could not be read", doing, x.OIDC.Issuer)
}

// Login signs in to x's identity provider (§9.2 items 1-2): the authorization-code grant with
// PKCE S256, state and nonce on a loopback redirect, or with device the device-authorization
// grant. What the operator must do goes to prompts, and -v output to verbose. Its errors do not
// name the context; the caller does.
func Login(x *Context, device bool, prompts, verbose io.Writer) (*Tokens, error) {
	if x.Credential != "oidc" || x.OIDC == nil {
		return nil, errors.New("an automation context has no sign-in")
	}
	i, cancel, err := openIDP(x, 10*time.Minute, verbose)
	if err != nil {
		return nil, err
	}
	defer cancel()
	var t *oauth2.Token
	if device {
		t, err = i.device(x, prompts)
	} else {
		t, err = i.loopback(x, prompts)
	}
	if err != nil {
		return nil, err
	}
	return &Tokens{AccessToken: t.AccessToken, RefreshToken: t.RefreshToken}, nil
}

func (i *idp) device(x *Context, prompts io.Writer) (*oauth2.Token, error) {
	if i.conf.Endpoint.DeviceAuthURL == "" {
		return nil, fmt.Errorf("the identity provider %s offers no device authorization", x.OIDC.Issuer)
	}
	d, err := i.deviceAuth(x)
	if err != nil {
		return nil, err
	}
	// RFC 8628 lets the verification URI carry a query.
	if err := providerEndpoint(d.VerificationURI, "the identity provider's verification_uri"); err != nil {
		return nil, err
	}
	u, _ := url.Parse(d.VerificationURI)
	// The host stands alone, so a look-alike prompt stands out (D4 (a)).
	fmt.Fprintf(prompts, "To sign in to %s, open %s on any device and enter the code %s.\n\n    Check that the page's host is: %s\n\nWaiting for the sign-in...\n",
		x.Where(), d.VerificationURI, printable(d.UserCode), strings.ToUpper(u.Host))
	t, err := i.conf.DeviceAccessToken(i.ctx, d)
	if err != nil {
		return nil, i.refusal(x, "device sign-in", "device sign-in", err)
	}
	return t, nil
}

// maxInterval and maxExpiry, in seconds, bound the polling interval and the lifetime a device
// authorization may give: oauth2 hands the interval to time.NewTicker, which panics on a negative
// one and on one that overflows a time.Duration.
const maxInterval, maxExpiry = 3600, 24 * 3600

// deviceAuth requests a device code (RFC 8628 §3.1) and reads the answer itself: oauth2 panics on a
// null answer and on an interval out of range. An answer without the fields the grant needs is
// refused as unreadable, like the token endpoint's.
func (i *idp) deviceAuth(x *Context) (*oauth2.DeviceAuthResponse, error) {
	form := url.Values{"client_id": {i.conf.ClientID}, "scope": {strings.Join(i.conf.Scopes, " ")}}
	q, err := http.NewRequestWithContext(i.ctx, http.MethodPost, i.conf.Endpoint.DeviceAuthURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	q.Header.Set("Accept", "application/json")
	// The code's lifetime counts from before the request, as golang.org/x/oauth2 counted it, so a
	// slow answer does not lengthen the polling past the lifetime the provider gave.
	sent := time.Now()
	r, err := i.hc.Do(q)
	if err != nil {
		return nil, fmt.Errorf("device authorization at the identity provider %s: %w", x.OIDC.Issuer, remoteFailure(err))
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("device authorization at the identity provider %s: %w", x.OIDC.Issuer, remoteFailure(err))
	}
	if r.StatusCode != http.StatusOK {
		var e struct {
			Code string `json:"error"`
		}
		_ = json.Unmarshal(body, &e) // a body that is no error document names no code
		return nil, fmt.Errorf("the identity provider %s refused the device authorization: %s", x.OIDC.Issuer, refusal(r.StatusCode, e.Code))
	}
	var d struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		VerificationURL string `json:"verification_url"`
		ExpiresIn       int64  `json:"expires_in"`
		Interval        int64  `json:"interval"`
	}
	err = json.Unmarshal(body, &d)
	if d.VerificationURI == "" {
		// Some providers send the URI under this older name, which golang.org/x/oauth2 accepts too.
		d.VerificationURI = d.VerificationURL
	}
	if err != nil || d.DeviceCode == "" || d.UserCode == "" || d.VerificationURI == "" ||
		d.ExpiresIn < 0 || d.ExpiresIn > maxExpiry || d.Interval < 0 || d.Interval > maxInterval {
		return nil, fmt.Errorf("device authorization at the identity provider %s: its answer could not be read", x.OIDC.Issuer)
	}
	a := &oauth2.DeviceAuthResponse{DeviceCode: d.DeviceCode, UserCode: d.UserCode, VerificationURI: d.VerificationURI, Interval: d.Interval}
	if d.ExpiresIn > 0 {
		a.Expiry = sent.Add(time.Duration(d.ExpiresIn) * time.Second)
	}
	return a, nil
}

func (i *idp) loopback(x *Context, prompts io.Writer) (*oauth2.Token, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer l.Close()
	conf := i.conf
	conf.RedirectURL = fmt.Sprintf("http://%s/callback", l.Addr())
	verifier, state, nonce := oauth2.GenerateVerifier(), random(), random()
	authURL := conf.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce))
	if openBrowser(authURL) {
		fmt.Fprintf(prompts, "Sign in to %s in the browser that opened, or open this address on this host:\n\n    %s\n\nWaiting for the sign-in...\n",
			x.Where(), authURL)
	} else {
		fmt.Fprintf(prompts, "Sign in to %s in the browser: open this address on this host:\n\n    %s\n\n"+
			"On a host without a browser, stop this and run %s instead.\n\nWaiting for the sign-in...\n",
			x.Where(), authURL, x.Command("login --device"))
	}
	// One callback carrying this sign-in's state. One carrying another, which any local process
	// that finds the port can send, is ignored, and the wait goes on; anything else on the listener
	// is not found.
	got := make(chan url.Values, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.URL.Query().Get("state") != state {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintln(w, "This answer is not the sign-in bronzewardctl waits for, and is ignored.")
			return
		}
		fmt.Fprintln(w, "bronzewardctl received the sign-in answer; you can close this page.")
		select {
		case got <- r.URL.Query():
		default:
		}
	})}
	go srv.Serve(l)
	// Shutdown, not Close: the callback's page is still being written when its answer arrives.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			srv.Close()
		}
	}()
	var q url.Values
	select {
	case q = <-got:
	case <-i.ctx.Done():
		return nil, errors.New("no sign-in answer arrived in time")
	}
	switch {
	case q.Get("error") != "":
		// Only an error code as RFC 6749 allows one: the rest of the answer is not shown.
		code := q.Get("error")
		if !oauthCodes[code] {
			code = "an error code that is not shown"
		}
		return nil, fmt.Errorf("the identity provider %s refused the sign-in: %s", x.OIDC.Issuer, code)
	case q.Get("code") == "":
		return nil, errors.New("the sign-in answer carries no code")
	}
	t, err := conf.Exchange(i.ctx, q.Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, i.refusal(x, "code exchange", "code exchange", err)
	}
	// The ID token proves the nonce; it is checked and dropped, never sent to the API (§9.1).
	raw, _ := t.Extra("id_token").(string)
	if raw == "" {
		return nil, errors.New("the identity provider answered without an ID token, so the nonce cannot be checked")
	}
	id, err := i.p.Verifier(&oidc.Config{ClientID: x.OIDC.ClientID}).Verify(i.ctx, raw)
	// go-oidc's errors quote what the provider sent: a failed key fetch its status and response
	// body, the others the token's header and claims, which may hold a token. None is shown.
	var expired *oidc.TokenExpiredError
	switch {
	case err != nil && strings.HasPrefix(err.Error(), "failed to verify signature"):
		return nil, fmt.Errorf("the identity provider %s: its keys (jwks_uri) could not be read, or do not verify the ID token", x.OIDC.Issuer)
	case errors.As(err, &expired):
		return nil, fmt.Errorf("the identity provider %s: its ID token has expired; check this host's clock", x.OIDC.Issuer)
	case err != nil:
		return nil, fmt.Errorf("the identity provider %s: its ID token could not be verified", x.OIDC.Issuer)
	}
	if id.Nonce != nonce {
		return nil, errors.New("the ID token carries another nonce, so it is not this sign-in's")
	}
	return t, nil
}

func random() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// desktop: this host has a desktop whose browser openBrowser can open.
func desktop() bool {
	return runtime.GOOS == "linux" && (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "")
}

// openBrowser opens u in the desktop's browser, where there is a desktop (§9.2 item 1).
func openBrowser(u string) bool {
	if !desktop() {
		return false
	}
	cmd := exec.Command("xdg-open", u)
	if cmd.Start() != nil {
		return false
	}
	go cmd.Wait()
	return true
}

// SignIn runs Login and keeps the sign-in under the renewal lock, so that neither a renewal nor
// an identity-revoked clear in another process interleaves with the write; it returns where it is
// kept. A credential store that answers and then fails, and a token file that is not this
// client's (ownTokenFile), are refused before the sign-in, so nothing is issued that cannot be
// kept; a sign-in whose write still fails, or whose context was removed or changed while it ran,
// has its refresh token revoked. -v output goes to verbose.
func SignIn(x *Context, device bool, prompts, verbose io.Writer) (*Tokens, string, error) {
	if err := x.Check(); err != nil {
		return nil, "", x.fail(err)
	}
	if x.Credential != "oidc" {
		return nil, "", x.fail(errors.New("an automation context has no sign-in"))
	}
	// login waits for the operator anyway: --no-input refuses it before this (bronzewardctl).
	s := openStore(x, false)
	switch {
	case s.file != "":
		if err := ownTokenFile(s.file); err != nil {
			return nil, "", x.fail(err)
		}
	case s.none == "":
		// An entry that cannot be read is no reason to refuse: the sign-in replaces it.
		if _, err := s.read(); err != nil && !errors.Is(err, ErrNotTokenFile) && !errors.Is(err, errEntryUnreadable) {
			return nil, "", x.fail(fmt.Errorf("the system credential store failed, so a sign-in could not be kept there: %w", err))
		}
	}
	t, err := Login(x, device, prompts, verbose)
	if err != nil {
		return nil, "", x.fail(err)
	}
	keep := func() error {
		if s.none != "" {
			return nil
		}
		unlock, err := s.lock()
		if err != nil {
			return err
		}
		defer unlock()
		// Under the lock, as context remove reads it before removing an entry (ClearStored).
		cfg, err := LoadConfig()
		if err != nil {
			return err
		}
		if y := cfg.Find(x.Name); y == nil || !y.sameSignIn(x) {
			return fmt.Errorf("context \"%s\" was removed or changed during the sign-in", quoted(x.Name))
		}
		// Read again under the lock: the file may have been replaced during the sign-in.
		if s.file != "" {
			if err := ownTokenFile(s.file); err != nil {
				return err
			}
		}
		return s.save(t)
	}
	if err := keep(); err != nil {
		err = fmt.Errorf("keeping the sign-in in %s: %w", s.kept(), err)
		if t.RefreshToken == "" {
			return nil, "", x.fail(fmt.Errorf("%w; the identity provider issued no refresh token", err))
		}
		switch rerr := Revoke(x, t.RefreshToken, time.Minute, verbose); {
		case rerr == nil:
			err = fmt.Errorf("%w; its refresh token is revoked at the identity provider", err)
		case errors.Is(rerr, ErrNoRevocation):
			err = fmt.Errorf("%w; its refresh token is not revoked: the identity provider offers no revocation endpoint, so it stays usable until the provider expires it", err)
		default:
			err = errors.Join(fmt.Errorf("%w; its refresh token is not revoked, so it stays usable until the identity provider expires it", err), rerr)
		}
		return nil, "", x.fail(err)
	}
	return t, s.kept(), nil
}

// CheckSignIn asks the server once whether it accepts the access token of a sign-in just made
// (§9.2): GET /identity, the one route that needs no role. A token the server refuses, a 401 or
// identity-revoked, is the error, with no renewal. Any other failure says nothing of the token and
// is the notice.
func CheckSignIn(x *Context, t *Tokens, notices, verbose io.Writer) (notice string, err error) {
	const could = "Whether the server accepts this sign-in could not be checked: "
	hc, err := httpClient(x, verbose)
	if err != nil {
		return could + Shown(x.fail(err)), nil
	}
	c := &Client{Context: x, Notices: notices, hc: hc, warned: map[string]bool{}, verbose: verbose,
		token: t.AccessToken, signIn: &signIn{store: openStore(x, false), tokens: t, failed: true}}
	_, _, err = c.once(context.Background(), "/identity")
	var p *Problem
	switch {
	case err == nil:
		return "", nil
	case c.status == http.StatusUnauthorized, errors.As(err, &p) && p.Code() == "identity-revoked":
		return "", err
	}
	return could + Shown(err), nil
}

// ownTokenFile refuses a token file that login must not overwrite: anything but a missing file or
// this client's own document, a refresh-only one included (ReadTokens). A symbolic link is refused
// too: the write would replace the link, leaving the file it named, and its refresh token, as
// they are.
func ownTokenFile(p string) error {
	if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("token file %s is a symbolic link; bronzewardctl keeps a sign-in only in a regular file. "+
			"Point oidc.tokenFile, or BRONZEWARD_TOKEN_FILE, at the file itself", printable(p))
	}
	if _, err := ReadTokens(p); err != nil && !errors.Is(err, ErrNotTokenFile) {
		return err
	}
	return nil
}

// sameSignIn: x signs in where y does, to the same server through the same provider and client,
// with the same scopes, kept in the same place.
func (x *Context) sameSignIn(y *Context) bool {
	return y.Server == x.Server && y.Credential == x.Credential && y.OIDC != nil && x.OIDC != nil &&
		y.OIDC.Issuer == x.OIDC.Issuer && y.OIDC.ClientID == x.OIDC.ClientID && y.OIDC.TokenFile == x.OIDC.TokenFile &&
		slices.Equal(y.OIDC.Scopes, x.OIDC.Scopes)
}

// SignOut removes x's stored sign-in, one without an access token too, and revokes its refresh
// token at the provider's revocation endpoint where discovery names one (RFC 7009, §9.7 item 1).
// An access token already issued stays valid at the server until it expires, plus its leeway. It
// returns what it did, for the operator; a failed revocation still signs out, and is returned
// beside that text. With noInput a locked credential store is refused, not prompted. -v output goes
// to verbose.
func SignOut(x *Context, noInput bool, verbose io.Writer) (string, error) {
	// Only what reaching the store needs: a refused server or issuer still has its sign-in removed.
	if err := x.checkName(); err != nil {
		return "", x.fail(err)
	}
	if x.Credential == "oidc" && x.OIDC == nil {
		return "", x.fail(errors.New("an oidc context needs its issuer and client ID"))
	}
	if x.Credential != "oidc" {
		return "", x.fail(errors.New("an automation context has no sign-in; its token file is the operator's and is left as it is"))
	}
	s := openStore(x, noInput)
	if s.file == "" && s.none != "" {
		return fmt.Sprintf("Not signed in to %s: the sign-in is kept in %s, so none is stored.%s", x.Where(), s.kept(), unreached()), nil
	}
	// Read under the renewal lock: a renewal it waited for may have stored a newer token.
	t, err := s.clear(nil)
	noAccess := errors.Is(err, ErrNotTokenFile)
	if err != nil && !noAccess {
		return "", x.fail(err)
	}
	if t == nil {
		return fmt.Sprintf("Not signed in to %s: %s.", x.Where(), s.gone()), nil
	}
	// A document without an access token says nothing about one issued earlier, which may still be
	// valid for its whole lifetime.
	valid := "An access token issued earlier with this sign-in may stay valid at the server until it expires, plus the server's 60 s leeway."
	if c := ReadClaims(t.AccessToken); c != nil && time.Now().Before(c.ExpiresAt()) {
		valid = "The access token already issued stays valid at the server until " + c.ExpiresAt().UTC().Format("2006-01-02 15:04:05 MST") + ", plus the server's 60 s leeway."
	} else if c != nil {
		valid = "The access token already issued expired at " + c.ExpiresAt().UTC().Format("2006-01-02 15:04:05 MST") + "; the server accepts it for at most 60 s after that."
	} else if !noAccess {
		valid = "The access token already issued stays valid at the server until it expires, plus the server's 60 s leeway."
	}
	var failed error
	revoked := ""
	if t.RefreshToken != "" {
		switch err := Revoke(x, t.RefreshToken, time.Minute, verbose); {
		case err == nil:
			revoked = " The refresh token is revoked at the identity provider."
		case errors.Is(err, ErrNoRevocation):
			revoked = " The refresh token is not revoked: the identity provider offers no revocation endpoint, so it stays usable until the provider expires it."
		default:
			revoked = " The refresh token is not revoked, so it stays usable until the identity provider expires it."
			failed = x.fail(err)
		}
	}
	return fmt.Sprintf("Signed out of %s: %s. %s%s", x.Where(), s.removed(err), valid, revoked), failed
}

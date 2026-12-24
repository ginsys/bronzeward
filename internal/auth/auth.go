// Package auth authenticates API requests (persistence-api.md §10): OIDC access tokens for
// humans (§10.1), Bronzeward-issued tokens for service identities (§10.2), and the refusal of
// revoked and deployment-denied subjects (§10.4). Route authorization is the API's (§10.3).
package auth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/ginsys/bronzeward/internal/config"
)

type Kind string

const (
	Human   Kind = "human"
	Service Kind = "service"
)

type Role string

const (
	Viewer    Role = "viewer"
	Author    Role = "author"
	Publisher Role = "publisher"
	Warden    Role = "warden"
	Admin     Role = "admin"
)

// allRoles is the ladder of persistence-api.md §10.3.4, lowest first; a principal's roles are listed
// in it.
var allRoles = []Role{Viewer, Author, Publisher, Warden, Admin}

// ParseRoles splits a comma-separated role list without validating it.
func ParseRoles(s string) []Role {
	if s == "" {
		return nil
	}
	var rs []Role
	for _, r := range strings.Split(s, ",") {
		rs = append(rs, Role(strings.TrimSpace(r)))
	}
	return rs
}

// Permission is a right of a service identity that no role grants (persistence-api.md §10.3.1,
// design §13.9): a token holds permissions beside its roles, none by default. A route that names
// one admits a service only when it holds the permission and a role the route lists.
type Permission string

const (
	Inventory      Permission = "inventory"       // record clusters and machines, replace an endpoint or name, discover
	FirstKey       Permission = "first-key"       // supply the first key of a cluster that has none
	KeyReplacement Permission = "key-replacement" // replace a cluster's key
)

// ParsePermissions splits a comma-separated permission list without validating it. "" is nil, no
// list at all, so a rotation keeps what the token holds; "none" is the empty set, so it clears them.
func ParsePermissions(s string) []Permission {
	switch s {
	case "":
		return nil
	case "none":
		return []Permission{}
	}
	var ps []Permission
	for _, p := range strings.Split(s, ",") {
		ps = append(ps, Permission(strings.TrimSpace(p)))
	}
	return ps
}

// effective is the roles a request holds (§10.3.4, choice §17.61): the granted ones and every role
// below any of them, in ladder order; nil for none. It is the one place roles are expanded, and
// only downward, so a credential never reaches a role above what it was granted.
func effective(granted map[Role]bool) []Role {
	for i := len(allRoles) - 1; i >= 0; i-- {
		if granted[allRoles[i]] {
			return slices.Clone(allRoles[:i+1])
		}
	}
	return nil
}

// Principal is who a request is from, with its effective roles (effective). Authenticate gives a
// human the roles its token maps to; the API adds those of its stored grants (WithStored).
type Principal struct {
	Kind    Kind
	ID      string // idn identifier; empty for a human with no row yet (§10: the first admitted mutating request creates it)
	Issuer  string // human only
	Subject string // human only
	Display string // human only: the display claim of its token, empty when it has none (§10, choice §17.40)
	TokenID string // service only
	Epoch   string // service only: the epoch its token was issued in, rechecked under later reads (§10.2)
	Roles   []Role
	// ClusterRoles are the effective roles a human's grants of clusters give on each cluster, beyond
	// Roles (persistence-api.md §10.6); nil for none, and for a service.
	ClusterRoles map[string][]Role
	Expiry       time.Time // the credential's end: an event stream ends no later (§8.3)
	Checked      time.Time // the database's now() that Expiry was checked against (PA §5 rule 4): Expiry minus Checked is the time left
	// CheckedLocal is this process's clock just before Checked was read. The time left runs from it,
	// so the time the verification and routing took counts against the token, not after its exp.
	CheckedLocal time.Time
	// Permissions are a service token's, in the order stored; a human holds none (§10.3.1).
	Permissions []Permission
}

// RolesOn is the effective roles p holds on cluster: those it holds installation-wide and those its
// grants of clusters give there. The empty cluster is the installation: Roles alone.
func (p Principal) RolesOn(cluster string) []Role {
	on := p.ClusterRoles[cluster]
	if cluster == "" || len(on) == 0 {
		return p.Roles
	}
	return effective(rolesSet(p.Roles, on))
}

// HoldsAnywhere reports whether p holds role installation-wide or on some cluster.
func (p Principal) HoldsAnywhere(role Role) bool {
	if slices.Contains(p.Roles, role) {
		return true
	}
	for _, on := range p.ClusterRoles {
		if slices.Contains(on, role) {
			return true
		}
	}
	return false
}

func rolesSet(lists ...[]Role) map[Role]bool {
	has := map[Role]bool{}
	for _, l := range lists {
		for _, r := range l {
			has[r] = true
		}
	}
	return has
}

var (
	// ErrUnauthenticated is 401: no credential, or one that fails a token check.
	ErrUnauthenticated = errors.New("unauthenticated")
	// ErrIdentityRevoked is 403 identity-revoked: a valid credential naming a revoked or denied subject.
	ErrIdentityRevoked = errors.New("identity revoked")
	// ErrUnavailable: the issuer's discovery document or the database could not be read.
	ErrUnavailable = errors.New("authentication unavailable")
)

// LifetimeError is the one cause of ErrUnauthenticated the API names to its caller (client
// contracts §9.6): a token that passed the signature, issuer, audience and time checks and lives
// longer than Max.
type LifetimeError struct{ Max time.Duration }

func (e *LifetimeError) Error() string {
	return fmt.Sprintf("%v: lifetime over %s", ErrUnauthenticated, e.Max)
}

func (e *LifetimeError) Unwrap() error { return ErrUnauthenticated }

// KeySet verifies a JWS against the issuer's published keys; *oidc.RemoteKeySet is one.
type KeySet interface {
	VerifySignature(ctx context.Context, jwt string) ([]byte, error)
}

const skew = 60 * time.Second

// asymmetric is every accepted signature algorithm: no "none", no HMAC (§10.1).
var asymmetric = []jose.SignatureAlgorithm{
	jose.RS256, jose.RS384, jose.RS512, jose.PS256, jose.PS384, jose.PS512,
	jose.ES256, jose.ES384, jose.ES512, jose.EdDSA,
}

// mapping is one role a group gives and where: on the clusters it names, or, with none, on the
// whole installation (persistence-api.md §10.6 "The mapping").
type mapping struct {
	role     Role
	clusters []string
}

type Verifier struct {
	oidc   config.OIDC
	groups map[string][]mapping
	denied Denied
	db     *sql.DB
	keys   KeySet
	clock  func(context.Context) (time.Time, error) // the database's now() (PA §5 rule 4); tests replace it
}

func NewVerifier(a config.Auth, db *sql.DB, keys KeySet) *Verifier {
	groups := map[string][]mapping{}
	for role, entries := range map[Role][]config.RoleEntry{
		Viewer: a.Roles.Viewer, Author: a.Roles.Author, Publisher: a.Roles.Publisher,
		Warden: a.Roles.Warden, Admin: a.Roles.Admin,
	} {
		for _, e := range entries {
			// config.Load admits exactly one scope. An entry built by hand with both gives the narrower
			// one, and one with neither gives nothing: a scope is never widened here.
			switch {
			case len(e.Clusters) > 0:
				groups[e.Group] = append(groups[e.Group], mapping{role: role, clusters: slices.Clone(e.Clusters)})
			case e.Installation:
				groups[e.Group] = append(groups[e.Group], mapping{role: role})
			}
		}
	}
	clock := func(ctx context.Context) (time.Time, error) {
		var now time.Time
		err := db.QueryRowContext(ctx, `SELECT now()`).Scan(&now)
		return now, err
	}
	return &Verifier{oidc: a.OIDC, groups: groups, denied: NewDenied(a.DeniedSubjects), db: db, keys: keys, clock: clock}
}

// Authenticate verifies an Authorization header value. The wrapped reason is for logs, never
// for the client, except a *LifetimeError's maximum. It never writes: a human's principal row is
// the API's to create (§10).
func (v *Verifier) Authenticate(ctx context.Context, authorization string) (Principal, error) {
	scheme, raw, ok := strings.Cut(authorization, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return Principal{}, fmt.Errorf("%w: no bearer token", ErrUnauthenticated)
	}
	if strings.HasPrefix(raw, tokenPrefix) {
		return v.automation(ctx, raw)
	}
	return v.human(ctx, raw)
}

// human verifies an OIDC access token (§10.1). ValidateWithLeeway treats exp and iat as optional
// (go-jose v4 jwt/validation.go), so their presence is checked here.
func (v *Verifier) human(ctx context.Context, raw string) (Principal, error) {
	if _, err := jwt.ParseSigned(raw, asymmetric); err != nil {
		return Principal{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}
	payload, err := v.keys.VerifySignature(ctx, raw)
	if errors.Is(err, ErrUnavailable) {
		return Principal{}, err
	}
	if err != nil {
		return Principal{}, fmt.Errorf("%w: signature: %v", ErrUnauthenticated, err)
	}
	var c jwt.Claims
	if err := json.Unmarshal(payload, &c); err != nil { // a numeric sub fails here
		return Principal{}, fmt.Errorf("%w: claims: %v", ErrUnauthenticated, err)
	}
	// Time checks use the database's clock, never this process's (PA §5 rule 4, §10.1 "now()").
	local := time.Now()
	now, err := v.clock(ctx)
	if err != nil {
		return Principal{}, fmt.Errorf("%w: clock: %v", ErrUnavailable, err)
	}
	if err := c.ValidateWithLeeway(jwt.Expected{Issuer: v.oidc.Issuer, AnyAudience: jwt.Audience{v.oidc.Audience}, Time: now}, skew); err != nil {
		return Principal{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}
	switch {
	case c.Expiry == nil:
		return Principal{}, fmt.Errorf("%w: no exp", ErrUnauthenticated)
	case c.IssuedAt == nil:
		return Principal{}, fmt.Errorf("%w: no iat", ErrUnauthenticated)
	case c.Subject == "":
		return Principal{}, fmt.Errorf("%w: no sub", ErrUnauthenticated)
	case c.Expiry.Time().Sub(c.IssuedAt.Time()) > v.oidc.MaxTokenLifetime:
		return Principal{}, &LifetimeError{Max: v.oidc.MaxTokenLifetime}
	case idToken(payload):
		return Principal{}, fmt.Errorf("%w: an ID token: it carries nonce or at_hash", ErrUnauthenticated)
	case c.ID == "":
		return Principal{}, fmt.Errorf("%w: no jti", ErrUnauthenticated)
	}
	roles, onClusters, all, err := v.roles(payload)
	if err != nil {
		return Principal{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}
	if v.denied.Human(c.Issuer, c.Subject) {
		return Principal{}, fmt.Errorf("%w: %s is in deniedSubjects", ErrIdentityRevoked, c.Subject)
	}
	p := Principal{Kind: Human, Issuer: c.Issuer, Subject: c.Subject, Display: v.display(all), Roles: roles, ClusterRoles: onClusters, Expiry: c.Expiry.Time(), Checked: now, CheckedLocal: local}
	var revoked bool
	err = v.db.QueryRowContext(ctx, `SELECT id, revoked FROM principal WHERE kind = 'human' AND iss = $1 AND sub = $2`,
		c.Issuer, c.Subject).Scan(&p.ID, &revoked)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		p.ID = ""
	case err != nil:
		return Principal{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	case revoked:
		return Principal{}, fmt.Errorf("%w: %s", ErrIdentityRevoked, p.ID)
	}
	return p, nil
}

// roles maps the groups claim to roles (§10.1). A missing or null claim grants none; one that is
// not an array whose every element is a string is a defect. It decodes into []any, not
// []string: encoding/json leaves a string untouched for a JSON null element, without error
// (encoding/json/decode.go:94-97, Go 1.27). It also returns the decoded claims.
func (v *Verifier) roles(payload []byte) ([]Role, map[string][]Role, map[string]any, error) {
	var all map[string]any
	if err := json.Unmarshal(payload, &all); err != nil {
		return nil, nil, nil, err
	}
	claim := all[v.oidc.GroupsClaim]
	if claim == nil {
		return nil, nil, all, nil
	}
	elems, ok := claim.([]any)
	if !ok {
		return nil, nil, nil, fmt.Errorf("claim %s is not an array", v.oidc.GroupsClaim)
	}
	has := map[Role]bool{}
	on := map[string]map[Role]bool{}
	for _, e := range elems {
		g, ok := e.(string)
		if !ok {
			return nil, nil, nil, fmt.Errorf("claim %s holds a non-string element", v.oidc.GroupsClaim)
		}
		for _, m := range v.groups[g] {
			if m.clusters == nil {
				has[m.role] = true
				continue
			}
			for _, c := range m.clusters {
				if on[c] == nil {
					on[c] = map[Role]bool{}
				}
				on[c][m.role] = true
			}
		}
	}
	var onClusters map[string][]Role
	if len(on) > 0 {
		onClusters = make(map[string][]Role, len(on))
		for c, granted := range on {
			onClusters[c] = effective(granted)
		}
	}
	return effective(has), onClusters, all, nil
}

// display is a human's display name from its token (§10, choice §17.40): the claim
// auth.oidc.displayClaim names, or, unset, name, else preferred_username. A claim that is
// missing, empty or not a string counts as absent, and so does one holding a NUL character, which
// a PostgreSQL text column cannot store. None leaves the stored name as it is; a display name
// refuses no request.
func (v *Verifier) display(claims map[string]any) string {
	names := []string{"name", "preferred_username"}
	if v.oidc.DisplayClaim != "" {
		names = []string{v.oidc.DisplayClaim}
	}
	for _, n := range names {
		if s, ok := claims[n].(string); ok && s != "" && !strings.ContainsRune(s, 0) {
			return s
		}
	}
	return ""
}

// idToken reports whether a token carries nonce or at_hash, present even as null: claims only an
// ID token carries (OIDC Core §2, §3.1.3.6). An ID token is never an access token (§10.1); where
// neither the token type nor the audience tells them apart, these claims and jti do (RFC 9068
// §2.2, docs/design/research/20261026-id-token-as-access-token.md). A payload it cannot decode
// counts as one.
func idToken(payload []byte) bool {
	var c struct {
		Nonce  json.RawMessage `json:"nonce"`
		AtHash json.RawMessage `json:"at_hash"`
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		return true
	}
	return c.Nonce != nil || c.AtHash != nil
}

// Discover returns the issuer's key set, found through its discovery document on first use and
// looked for again once discoveryRetryInterval has passed after a failure, so the server starts
// while the issuer is down.
func Discover(o config.OIDC) KeySet {
	d := &discovered{issuer: o.Issuer, oidc: o, refetch: keyRefetchInterval, retry: discoveryRetryInterval,
		discovering: make(chan struct{}, 1), proxy: http.ProxyFromEnvironment}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = d.proxyFor
	d.client = &http.Client{Timeout: issuerTimeout, CheckRedirect: d.secureRedirect, Transport: t}
	return d
}

// proxyFor chooses the proxy for a request to the issuer. A plain-http request goes direct:
// config.OIDC.Transport admits it only to this host or a listed host whose network path the
// operator trusts, and a proxy on that path could answer with its own key (§10.1). An https
// request keeps the ambient proxy, which only tunnels its TLS.
func (d *discovered) proxyFor(r *http.Request) (*url.URL, error) {
	if r.URL.Scheme == "http" {
		return nil, nil
	}
	return d.proxy(r)
}

// secureRedirect refuses a redirect that leaves the transport config.OIDC.Transport permits,
// where an on-path attacker could answer in the issuer's place.
func (d *discovered) secureRedirect(r *http.Request, via []*http.Request) error {
	if !d.oidc.Transport(r.URL) {
		return fmt.Errorf("refusing a redirect to %s: not https, not this host and not in auth.oidc.plainHTTPHosts", r.URL.Redacted())
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

const (
	// issuerTimeout bounds each request to the issuer. go-oidc fetches keys in the background
	// with no cancellation, sharing one fetch between waiters: an unbounded fetch the issuer
	// never answers would refuse every token until a restart.
	issuerTimeout = 10 * time.Second
	// keyRefetchInterval is the least time between successful key set fetches. go-oidc fetches
	// again for every token whose signature the cached keys do not verify, so without it any
	// caller could make each request a fetch from the issuer. A token signed with a key the
	// issuer published since the last fetch is refused until the interval has passed.
	keyRefetchInterval = time.Minute
	// discoveryRetryInterval is how long a failed discovery is answered without asking the issuer
	// again, so requests are not forwarded to an issuer that is down at request rate, nor queued
	// behind one timed-out attempt after another. Tokens are refused for up to this long after
	// the issuer recovers.
	discoveryRetryInterval = 5 * time.Second
	// issuerBodyLimit bounds the discovery document and key set, which are read into memory:
	// the timeout bounds how long an answer takes, not how large it is.
	issuerBodyLimit = 1 << 20
)

// boundedBody fails the read of a response body longer than limit bytes.
type boundedBody struct {
	next  http.RoundTripper
	limit int64
}

func (b *boundedBody) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := b.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = &cappedReader{ReadCloser: resp.Body, left: b.limit}
	return resp, nil
}

type cappedReader struct {
	io.ReadCloser
	left int64 // bytes still allowed
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1] // one byte past the limit shows the body is longer
	}
	n, err := c.ReadCloser.Read(p)
	if c.left -= int64(n); c.left < 0 {
		return 0, fmt.Errorf("issuer answer longer than %d bytes", issuerBodyLimit)
	}
	return n, err
}

type discovered struct {
	issuer  string
	oidc    config.OIDC                           // its Transport decides which URLs discovery may reach
	client  *http.Client                          // bounds every request to the issuer
	proxy   func(*http.Request) (*url.URL, error) // the ambient proxy: http.ProxyFromEnvironment
	refetch time.Duration                         // the least time between successful key set fetches
	retry   time.Duration                         // how long a failed discovery is answered without asking the issuer
	// discovering holds a value while one request runs discovery. It is a lock a waiter can give
	// up on: a request queued behind a slow discovery fails at its own deadline.
	discovering chan struct{}
	keys        *oidc.RemoteKeySet
	failed      error // the last discovery failure, answered until failedAt + retry
	failedAt    time.Time
}

// limitedFetch refuses a key set fetch within every of the last successful one: a 200 whose body
// decodes as a key set. A failed fetch sets no limit, so the key set recovers as soon as the
// issuer does.
type limitedFetch struct {
	next  http.RoundTripper
	every time.Duration
	mu    sync.Mutex
	last  time.Time
}

func (l *limitedFetch) RoundTrip(r *http.Request) (*http.Response, error) {
	l.mu.Lock()
	limited := !l.last.IsZero() && time.Since(l.last) < l.every
	l.mu.Unlock()
	if limited {
		return nil, fmt.Errorf("key set fetched less than %s ago", l.every)
	}
	resp, err := l.next.RoundTrip(r)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	// go-oidc decodes the body only after this returns, so decode it here too: a truncated or
	// malformed answer is a failed fetch.
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if keySetDecodes(body) {
		l.mu.Lock()
		l.last = time.Now()
		l.mu.Unlock()
	}
	return resp, nil
}

// keySetDecodes reports whether go-oidc accepts body as a key set, by its own steps (v3.21.0
// jwks.go:244-300): it skips a key whose alg it does not support or whose type go-jose does not
// know, and fails the whole set on any other key that does not decode.
func keySetDecodes(body []byte) bool {
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if json.Unmarshal(body, &set) != nil {
		return false
	}
	for _, k := range set.Keys {
		var meta struct {
			Alg string `json:"alg"`
		}
		if json.Unmarshal(k, &meta) != nil {
			return false
		}
		if meta.Alg != "" && !oidcAlgs[meta.Alg] {
			continue
		}
		var jwk jose.JSONWebKey
		if err := json.Unmarshal(k, &jwk); err != nil && !errors.Is(err, jose.ErrUnsupportedKeyType) {
			return false
		}
	}
	return true
}

// oidcAlgs are the algorithms go-oidc's key set supports (v3.21.0 jose.go allAlgs).
var oidcAlgs = map[string]bool{
	oidc.RS256: true, oidc.RS384: true, oidc.RS512: true,
	oidc.ES256: true, oidc.ES384: true, oidc.ES512: true,
	oidc.PS256: true, oidc.PS384: true, oidc.PS512: true,
	oidc.EdDSA: true,
}

func (d *discovered) VerifySignature(ctx context.Context, raw string) ([]byte, error) {
	keys, err := d.keySet(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: discovery: %v", ErrUnavailable, err)
	}
	return keys.VerifySignature(ctx, raw)
}

func (d *discovered) keySet(ctx context.Context) (*oidc.RemoteKeySet, error) {
	select {
	case d.discovering <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-d.discovering }()
	if d.keys != nil {
		return d.keys, nil
	}
	if d.failed != nil && time.Since(d.failedAt) < d.retry {
		return nil, fmt.Errorf("%w (discovery is tried again %s after a failure)", d.failed, d.retry)
	}
	keys, err := d.discover(ctx)
	switch {
	case err == nil:
		d.keys, d.failed = keys, nil
	case ctx.Err() == nil: // a request that gave up says nothing about the issuer
		d.failed, d.failedAt = err, time.Now()
	}
	return keys, err
}

// discover reads the issuer's discovery document and returns its key set.
func (d *discovered) discover(ctx context.Context) (*oidc.RemoteKeySet, error) {
	next := d.client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	next = &boundedBody{next: next, limit: issuerBodyLimit}
	client := *d.client
	client.Transport = next
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, &client), d.issuer) // refuses a document whose issuer differs
	if err != nil {
		return nil, err
	}
	var doc struct {
		JWKS string `json:"jwks_uri"`
	}
	if err := p.Claims(&doc); err != nil {
		return nil, err
	}
	if doc.JWKS == "" {
		return nil, errors.New("the discovery document names no jwks_uri")
	}
	// The keys decide whose tokens verify, so they need the same transport as the issuer.
	if u, err := url.Parse(doc.JWKS); err != nil || u.Host == "" || !d.oidc.Transport(u) {
		return nil, fmt.Errorf("the discovery document's jwks_uri %q is not https, not this host and not in auth.oidc.plainHTTPHosts", doc.JWKS)
	}
	fetch := &http.Client{Timeout: d.client.Timeout, CheckRedirect: d.client.CheckRedirect,
		Transport: &limitedFetch{next: next, every: d.refetch}}
	return oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), fetch), doc.JWKS), nil
}

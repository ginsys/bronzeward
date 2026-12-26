// Package config reads the deployment settings held outside the database.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos/signer"
)

type Config struct {
	Listen string `yaml:"listen"`
	// Health is the probes' own listener (persistence-api.md §9.5): optional, none when absent.
	Health    *Health   `yaml:"health"`
	Database  Database  `yaml:"database"`
	Auth      Auth      `yaml:"auth"`
	Execution Execution `yaml:"execution"`
	// Provider is optional: nil when absent, validated when present. Nothing in the server reads
	// it yet; it configures internal/provider.
	Provider *Provider `yaml:"provider"`
	// Talos holds the one deployment-wide limit on the certificates Bronzeward signs. The block is
	// optional and never nil after Load: absent, it is the default. There is no talosconfig file: each
	// use signs its own certificate from the cluster's CA key (persistence-api §3.3, §3.4).
	Talos *Talos `yaml:"talos"`
	// Handouts limits the certificates Bronzeward hands to a person (persistence-api.md §3.4). The
	// block is optional and never nil after Load.
	Handouts *Handouts `yaml:"handouts"`
	// Ingestion is required with Provider and refused without it: ingestion is what uses it.
	Ingestion *Ingestion `yaml:"ingestion"`
}

// Health is the probes' listener. A block that is present names its address, whose host may be
// empty.
type Health struct {
	Listen string `yaml:"listen"`
}

// Ingestion is the staging claims' timers (compilation.md §3.2, §3.5), which publish jobs use too
// (persistence-api.md §5.1, choice §17.34), and the instance name its owner identity starts with.
// The values are open; only their order is required.
type Ingestion struct {
	Instance       string        `yaml:"instance"`
	Heartbeat      time.Duration `yaml:"heartbeat"`
	Lease          time.Duration `yaml:"lease"`
	AbsoluteExpiry time.Duration `yaml:"absoluteExpiry"`
	Sweep          time.Duration `yaml:"sweep"`
}

// DefaultMaxCertLifetime is Talos.MaxCertLifetime when the talos block is absent.
const DefaultMaxCertLifetime = 15 * time.Minute

// DefaultHandoutLifetime is Handouts.MaxLifetime when the handouts block is absent, and the lifetime
// of a handout whose request names none.
const DefaultHandoutLifetime = 24 * time.Hour

// MaxHandoutLifetime is the most Handouts.MaxLifetime may be: 365 days.
const MaxHandoutLifetime = 8760 * time.Hour

// Handouts is the limit a handed-out certificate's lifetime is held under. It bounds handouts only,
// as Talos.MaxCertLifetime bounds only the certificates Bronzeward uses itself. A block that is
// present names the limit.
type Handouts struct {
	MaxLifetime time.Duration `yaml:"maxLifetime"`
}

func (h *Handouts) validate() error {
	if h.MaxLifetime <= 0 || h.MaxLifetime > MaxHandoutLifetime || h.MaxLifetime%time.Second != 0 {
		return fmt.Errorf("config: handouts.maxLifetime must be whole seconds, above zero and at most %s", MaxHandoutLifetime)
	}
	return nil
}

// DefaultNamespace is Provider.Namespace when provider.namespace is absent from the file. Writing
// `namespace: ""` selects the root namespace instead.
const DefaultNamespace = "bronzeward"

// Talos is the limit a use's certificate lifetime is held under (persistence-api.md §3.4). A block
// that is present names the limit: an omitted or zero value is refused, never defaulted.
type Talos struct {
	// MaxCertLifetime bounds how far past its signing instant a signed certificate reaches, NotAfter
	// minus the signing instant; the 300 s its NotBefore is backed up by is outside it. A
	// certificate states whole seconds, so a use may ask for at most this less two seconds; one that
	// needs more is refused, never given a shorter certificate.
	MaxCertLifetime time.Duration `yaml:"maxCertLifetime"`
}

func (t *Talos) validate() error {
	if t.MaxCertLifetime <= 0 {
		return errors.New("config: talos.maxCertLifetime must be positive")
	}
	return nil
}

// NodeUseBudget is the certificate lifetime one use of a node needs: the dial and its three
// requests, each bounded by the server's node timeout (the api package's nodeUseLife times
// nodeTimeout, which a test there holds equal to this).
const NodeUseBudget = 40 * time.Second

// minCertLifetime is the least talos.maxCertLifetime under which a dispatch with the largest
// transport deadline and the default check validity can be signed for: the node reads, the check
// and the attempt use one certificate (execution-recovery.md §3.1 item 2).
func (e Execution) minCertLifetime() time.Duration {
	return NodeUseBudget + e.PlanDefaults.CheckValidity + e.MaxTransportDeadline + signer.RoundingSlack
}

var instanceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func (i *Ingestion) validate() error {
	if !instanceName.MatchString(i.Instance) {
		return errors.New("config: ingestion.instance is required: 1 to 63 lower-case letters, digits and inner hyphens")
	}
	for _, d := range []struct {
		field string
		v     time.Duration
	}{{"heartbeat", i.Heartbeat}, {"lease", i.Lease}, {"absoluteExpiry", i.AbsoluteExpiry}, {"sweep", i.Sweep}} {
		if d.v <= 0 {
			return fmt.Errorf("config: ingestion.%s must be positive", d.field)
		}
		// The database keeps microseconds, so a finer timer would lose the order checked below.
		if d.v%time.Microsecond != 0 {
			return fmt.Errorf("config: ingestion.%s must be a whole number of microseconds", d.field)
		}
	}
	if i.Heartbeat >= i.Lease {
		return errors.New("config: ingestion.heartbeat must be shorter than ingestion.lease")
	}
	if i.Lease >= i.AbsoluteExpiry {
		return errors.New("config: ingestion.lease must be shorter than ingestion.absoluteExpiry")
	}
	return nil
}

// Provider is the OpenBao the server stores generations and encrypts under (compilation.md §4.1,
// §16.27, §16.28).
type Provider struct {
	Address string `yaml:"address"`
	// NamespaceNode is the raw provider.namespace node and Namespace the OpenBao namespace every
	// request is sent in, resolved from it by Load: DefaultNamespace when the key is absent, the
	// string when one is written ("" is the root namespace, sent with no header). Load alone reads
	// the node, because a plain string field cannot tell an absent key from an empty value. A
	// Provider built by hand has no default applied: its empty Namespace is the root.
	NamespaceNode yaml.Node `yaml:"namespace"`
	Namespace     string    `yaml:"-"`
	// PlainHTTPHosts are hosts reached over plain http, by exact name, as for auth.oidc: loopback
	// needs no entry. A plain-http request goes directly to its host, never through a proxy the
	// environment names.
	PlainHTTPHosts []string     `yaml:"plainHTTPHosts"`
	Keys           ProviderKeys `yaml:"keys"`
	// IngestionTokenFile holds ingestion's token: a regular file of mode 0600 or tighter, one
	// trailing newline trimmed. The server renews it and reads it again when it is replaced
	// (compilation.md §1.1.1), as it does every token file below but the report's.
	IngestionTokenFile string `yaml:"ingestionTokenFile"`
	// CompilerTokenFile holds the compiler identity's token (compilation.md §1), under the same
	// rules: it reads pinned generations and encrypts under the artifact key.
	CompilerTokenFile string `yaml:"compilerTokenFile"`
	// MetadataTokenFile holds the metadata identity's token (dependency-monitor.md §4),
	// under the same rules: it reads KV and Transit metadata by name, nothing else.
	MetadataTokenFile string `yaml:"metadataTokenFile"`
	// ExecutorTokenFile holds the executor identity's token (compilation.md §1,
	// persistence-api.md §3.3), under the same rules: observations read each cluster's Talos
	// access with it.
	ExecutorTokenFile string `yaml:"executorTokenFile"`
	// ReportTokenFile holds the orphan-report identity's token (persistence-api.md §6.4), under the
	// same rules. The server does not use it; `bronzeward orphans` requires it and renews it once.
	ReportTokenFile string `yaml:"reportTokenFile"`
	// SignerTokenFile holds the signer identity's token (persistence-api.md §3.4), under the
	// same rules: it reads and writes each cluster's CA key and nothing else. Optional, like the
	// report's: without it the server starts and answers a first key with 503 dependency-unavailable.
	SignerTokenFile string `yaml:"signerTokenFile"`
	// PresenceTokenFile holds the access-presence identity's token (persistence-api.md
	// §3.3), under the same rules: one `read` on the metadata of each cluster's CA key, never its
	// data. Optional, like the signer's: without it the server starts and answers a presence read
	// with 503 dependency-unavailable.
	PresenceTokenFile string `yaml:"presenceTokenFile"`
	// KubernetesAuth is pod sign-in (compilation.md §1.1), used instead of every token file above.
	KubernetesAuth *KubernetesAuth `yaml:"kubernetesAuth"`
}

// KubernetesAuth signs each identity in to OpenBao with the pod's ServiceAccount token.
type KubernetesAuth struct {
	// Mount is the auth method's mount path below auth/, in provider.namespace; "kubernetes" when
	// absent.
	Mount string `yaml:"mount"`
	// TokenFile is the projected ServiceAccount token, read again before every sign-in.
	TokenFile string          `yaml:"tokenFile"`
	Roles     KubernetesRoles `yaml:"roles"`
}

// KubernetesRoles names one OpenBao role per identity. Signer, Presence and OrphanReport are
// optional: an identity without a role is absent, as one without a token file is.
type KubernetesRoles struct {
	Ingestion    string `yaml:"ingestion"`
	Compiler     string `yaml:"compiler"`
	Metadata     string `yaml:"metadata"`
	Executor     string `yaml:"executor"`
	Signer       string `yaml:"signer"`
	Presence     string `yaml:"presence"`
	OrphanReport string `yaml:"orphanReport"`
}

// ProviderKeys names the Transit keys: the three ingestion uses and the one artifacts are
// encrypted under (compilation.md §11), each its own.
type ProviderKeys struct {
	Baseline string `yaml:"baseline"`
	Staging  string `yaml:"staging"`
	Digest   string `yaml:"digest"`
	Artifact string `yaml:"artifact"`
}

type Database struct {
	DSN string `yaml:"dsn"`
}

// Auth is persistence-api.md §10.1's block: the OIDC issuer humans' tokens come from, the
// groups that grant each role, and the subjects refused whatever the database says (§10.4).
type Auth struct {
	OIDC OIDC `yaml:"oidc"`
	// RolesNode is the raw auth.roles node and Roles what parseRoles builds from it, the one path that
	// reads it: struct decoding is skipped, so no decoder dispatch can bypass the checks.
	RolesNode      yaml.Node       `yaml:"roles"`
	Roles          Roles           `yaml:"-"`
	DeniedSubjects []DeniedSubject `yaml:"deniedSubjects"`
}

type OIDC struct {
	Issuer      string `yaml:"issuer"`
	Audience    string `yaml:"audience"`
	GroupsClaim string `yaml:"groupsClaim"` // default "groups"
	// DisplayClaim names the claim a human's display name is read from (persistence-api.md §10,
	// choice §17.40). Unset, it is name, else preferred_username.
	DisplayClaim     string        `yaml:"displayClaim"`
	MaxTokenLifetime time.Duration `yaml:"maxTokenLifetime"` // a Go duration string; default 15m
	// PlainHTTPHosts are hosts reached over plain http, by exact name, on a network the
	// deployment protects: a cluster-internal issuer, with TLS terminated in front of it
	// (persistence-api.md §10.1). Loopback needs no entry.
	PlainHTTPHosts []string `yaml:"plainHTTPHosts"`
}

// Execution is execution-recovery.md §5.2's settings and §6.1's drift interval.
type Execution struct {
	SettleFloor          time.Duration `yaml:"settleFloor"`          // default and minimum 30s
	MaxTransportDeadline time.Duration `yaml:"maxTransportDeadline"` // required, no default
	DriftInterval        time.Duration `yaml:"driftInterval"`        // default 5m, at least 1s (choice §10.36)
	PlanDefaults         PlanDefaults  `yaml:"planDefaults"`
}

// PlanDefaults are the values a plan binds when its creation request leaves them out
// (persistence-api.md choice §17.37). Plans state durations in whole seconds, so these must be too.
type PlanDefaults struct {
	Expiry               time.Duration `yaml:"expiry"`               // default 24h
	MaxObservationAge    time.Duration `yaml:"maxObservationAge"`    // default 5m
	CheckValidity        time.Duration `yaml:"checkValidity"`        // default 5m
	TransportDeadline    time.Duration `yaml:"transportDeadline"`    // default 1m, or maxTransportDeadline if lower
	VerificationDeadline time.Duration `yaml:"verificationDeadline"` // default 10m
	MaxAttempts          int           `yaml:"maxAttempts"`          // default 3
}

const (
	minSettleFloor = 30 * time.Second
	// MaxPlanDuration and MaxPlanAttempts bound a plan's durations and attempt limit, in the
	// defaults and in a request alike.
	MaxPlanDuration = 7 * 24 * time.Hour
	MaxPlanAttempts = 10
)

func (e *Execution) validate() error {
	switch {
	case e.SettleFloor == 0:
		e.SettleFloor = minSettleFloor
	case e.SettleFloor < minSettleFloor:
		return fmt.Errorf("config: execution.settleFloor must be at least %s", minSettleFloor)
	}
	// A plan states its transport deadline in whole seconds, so a maximum it cannot reach exactly is
	// refused here, not through the default derived from it.
	if e.MaxTransportDeadline < time.Second || e.MaxTransportDeadline%time.Second != 0 {
		return errors.New("config: execution.maxTransportDeadline is required, in whole seconds of at least 1s")
	}
	switch {
	case e.DriftInterval == 0:
		e.DriftInterval = 5 * time.Minute
	case e.DriftInterval < time.Second:
		return errors.New("config: execution.driftInterval must be at least 1s")
	}
	return e.PlanDefaults.validate(e.MaxTransportDeadline)
}

func (p *PlanDefaults) validate(maxTransport time.Duration) error {
	for _, d := range []struct {
		name string
		v    *time.Duration
		def  time.Duration
	}{
		{"expiry", &p.Expiry, 24 * time.Hour},
		{"maxObservationAge", &p.MaxObservationAge, 5 * time.Minute},
		{"checkValidity", &p.CheckValidity, 5 * time.Minute},
		{"transportDeadline", &p.TransportDeadline, min(time.Minute, maxTransport)},
		{"verificationDeadline", &p.VerificationDeadline, 10 * time.Minute},
	} {
		if *d.v == 0 {
			*d.v = d.def
		}
		if *d.v < time.Second || *d.v > MaxPlanDuration || *d.v%time.Second != 0 {
			return fmt.Errorf("config: execution.planDefaults.%s must be whole seconds from 1s to %s", d.name, MaxPlanDuration)
		}
	}
	if p.MaxAttempts == 0 {
		p.MaxAttempts = 3
	}
	if p.MaxAttempts < 1 || p.MaxAttempts > MaxPlanAttempts {
		return fmt.Errorf("config: execution.planDefaults.maxAttempts must be from 1 to %d", MaxPlanAttempts)
	}
	if p.TransportDeadline > maxTransport || p.TransportDeadline > p.VerificationDeadline {
		return errors.New("config: execution.planDefaults.transportDeadline must not exceed maxTransportDeadline or the verification deadline")
	}
	return nil
}

// DeniedSubject names a human by issuer and subject, or a service identity by its idn identifier
// and its name, which a restore can free for a new identity (persistence-api.md §10.4).
type DeniedSubject struct {
	Iss      string `yaml:"iss"`
	Sub      string `yaml:"sub"`
	Identity string `yaml:"identity"`
	Name     string `yaml:"name"`
}

// Load parses exactly one YAML document, refusing unknown fields and missing required ones.
func Load(r io.Reader) (Config, error) {
	src, err := io.ReadAll(r)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if err := checkLineBreaks(src); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(src))
	dec.KnownFields(true)
	var c Config
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("config: %w", withoutValues(err))
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("config: more than one YAML document")
	}
	if c.Auth.Roles, err = parseRoles(src, &c.Auth.RolesNode); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if c.Listen == "" {
		return Config{}, errors.New("config: listen is required")
	}
	if c.Health != nil {
		if _, port, err := net.SplitHostPort(c.Health.Listen); err != nil || port == "" {
			return Config{}, errors.New("config: health.listen must be host:port")
		}
	}
	if c.Database.DSN == "" {
		return Config{}, errors.New("config: database.dsn is required")
	}
	if err := c.Auth.validate(); err != nil {
		return Config{}, err
	}
	if err := c.Execution.validate(); err != nil {
		return Config{}, err
	}
	if c.Talos == nil {
		c.Talos = &Talos{MaxCertLifetime: DefaultMaxCertLifetime}
	}
	if err := c.Talos.validate(); err != nil {
		return Config{}, err
	}
	if need := c.Execution.minCertLifetime(); c.Talos.MaxCertLifetime < need {
		return Config{}, fmt.Errorf("config: talos.maxCertLifetime must be at least %s: the node reads, "+
			"execution.planDefaults.checkValidity and execution.maxTransportDeadline share one certificate", need)
	}
	if c.Handouts == nil {
		c.Handouts = &Handouts{MaxLifetime: DefaultHandoutLifetime}
	}
	if err := c.Handouts.validate(); err != nil {
		return Config{}, err
	}
	if c.Provider != nil {
		if err := c.Provider.resolveNamespace(); err != nil {
			return Config{}, err
		}
		if err := c.Provider.validate(); err != nil {
			return Config{}, err
		}
	}
	switch {
	case c.Provider != nil && c.Ingestion == nil:
		return Config{}, errors.New("config: ingestion is required with provider")
	case c.Provider == nil && c.Ingestion != nil:
		return Config{}, errors.New("config: ingestion needs provider")
	case c.Ingestion != nil:
		if err := c.Ingestion.validate(); err != nil {
			return Config{}, err
		}
	}
	return c, nil
}

// resolveNamespace sets Namespace from NamespaceNode: the default when the key is absent, the value
// when it is a string, which may be empty. A key with no value, null, a number, a boolean or a
// collection is refused, so a bare `namespace:` is never read as "unset" by someone who meant the
// root.
func (p *Provider) resolveNamespace() error {
	n := &p.NamespaceNode
	switch {
	case n.Kind == 0:
		p.Namespace = DefaultNamespace
	case n.Kind == yaml.ScalarNode && n.Tag == "!!str":
		p.Namespace = n.Value
	default:
		return errors.New(`config: provider.namespace must be a string; write "" for the root namespace`)
	}
	return nil
}

func (p *Provider) validate() error {
	if p.Address == "" {
		return errors.New("config: provider.address is required")
	}
	if err := provider.CheckNamespace(p.Namespace); err != nil {
		return fmt.Errorf("config: provider.namespace: %w", err)
	}
	u, err := provider.ParseAddress(p.Address)
	if err != nil {
		// Not quoted, nor is the parser's text: the address may carry a password.
		return fmt.Errorf("config: provider.address: %w", err)
	}
	if err := checkHosts("provider.plainHTTPHosts", p.PlainHTTPHosts); err != nil {
		return err
	}
	if !transport(u, p.PlainHTTPHosts) {
		return errors.New("config: provider.address uses http on a host that is neither loopback nor in provider.plainHTTPHosts; use https or list the host")
	}
	keys := []struct{ field, name string }{
		{"baseline", p.Keys.Baseline}, {"staging", p.Keys.Staging}, {"digest", p.Keys.Digest}, {"artifact", p.Keys.Artifact},
	}
	for i, k := range keys {
		if k.name == "" {
			return fmt.Errorf("config: provider.keys.%s is required", k.field)
		}
		if err := provider.CheckKeyName(k.name); err != nil {
			return fmt.Errorf("config: provider.keys.%s: %w", k.field, err)
		}
		for _, o := range keys[:i] {
			if o.name == k.name {
				return fmt.Errorf("config: provider.keys.%s and provider.keys.%s name the same key; the four must be distinct", o.field, k.field)
			}
		}
	}
	// Each identity authenticates with its own token and no other (compilation.md §1,
	// dependency-monitor.md §4, persistence-api.md §3.3, §3.4, §6.4). The report's is optional: only
	// `bronzeward orphans` uses it. The signer's is optional too: the server starts without it and
	// refuses a first key (§3.4). Each path is absolute and in clean form, so one file has one
	// spelling here: folding `.`, `..` or a relative path by text would equate files a directory
	// symlink keeps apart. A symlinked directory or a hard link can still give one file two
	// spellings; that is not detectable without opening the files.
	files := []struct{ field, path string }{
		{"ingestionTokenFile", p.IngestionTokenFile}, {"compilerTokenFile", p.CompilerTokenFile},
		{"metadataTokenFile", p.MetadataTokenFile}, {"executorTokenFile", p.ExecutorTokenFile},
		{"reportTokenFile", p.ReportTokenFile}, {"signerTokenFile", p.SignerTokenFile},
		{"presenceTokenFile", p.PresenceTokenFile},
	}
	if p.KubernetesAuth != nil {
		for _, f := range files {
			if f.path != "" {
				return fmt.Errorf("config: provider.kubernetesAuth and provider.%s are both set; use one way to authenticate", f.field)
			}
		}
		return p.KubernetesAuth.validate()
	}
	for i, f := range files {
		if f.path == "" {
			if f.field == "reportTokenFile" || f.field == "signerTokenFile" || f.field == "presenceTokenFile" {
				continue
			}
			return fmt.Errorf("config: provider.%s is required", f.field)
		}
		if !filepath.IsAbs(f.path) || filepath.Clean(f.path) != f.path {
			return fmt.Errorf("config: provider.%s must be an absolute path in clean form", f.field)
		}
		for _, o := range files[:i] {
			if o.path == f.path {
				return fmt.Errorf("config: provider.%s and provider.%s name the same file; each identity has its own token", o.field, f.field)
			}
		}
	}
	return nil
}

// validate applies the default mount and refuses a block no identity could sign in with.
func (k *KubernetesAuth) validate() error {
	if k.Mount == "" {
		k.Mount = "kubernetes"
	}
	if err := provider.CheckMount(k.Mount); err != nil {
		return fmt.Errorf("config: provider.kubernetesAuth.mount: %w", err)
	}
	if k.TokenFile == "" {
		return errors.New("config: provider.kubernetesAuth.tokenFile is required")
	}
	if !filepath.IsAbs(k.TokenFile) {
		return errors.New("config: provider.kubernetesAuth.tokenFile must be an absolute path")
	}
	r := k.Roles
	roles := []struct {
		field, name string
		optional    bool
	}{
		{"ingestion", r.Ingestion, false}, {"compiler", r.Compiler, false}, {"metadata", r.Metadata, false},
		{"executor", r.Executor, false}, {"signer", r.Signer, true}, {"presence", r.Presence, true},
		{"orphanReport", r.OrphanReport, true},
	}
	for i, f := range roles {
		if f.name == "" {
			if f.optional {
				continue
			}
			return fmt.Errorf("config: provider.kubernetesAuth.roles.%s is required", f.field)
		}
		if strings.ContainsFunc(f.name, func(r rune) bool { return r <= ' ' || r > '~' }) {
			return fmt.Errorf("config: provider.kubernetesAuth.roles.%s must be printable ASCII without spaces", f.field)
		}
		// OpenBao reads a role's name without its case.
		for _, o := range roles[:i] {
			if strings.EqualFold(o.name, f.name) {
				return fmt.Errorf("config: provider.kubernetesAuth.roles.%s and provider.kubernetesAuth.roles.%s name the same role; each identity has its own", o.field, f.field)
			}
		}
	}
	return nil
}

func (a *Auth) validate() error {
	// The entries were checked as they were read; a hand-built value is judged here, on the value.
	if err := a.Roles.check(); err != nil {
		return err
	}
	o := &a.OIDC
	if o.Issuer == "" {
		return errors.New("config: auth.oidc.issuer is required")
	}
	u, err := url.Parse(o.Issuer)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("config: auth.oidc.issuer %q is not an http(s) URL without query or fragment", o.Issuer)
	}
	if err := checkHosts("auth.oidc.plainHTTPHosts", o.PlainHTTPHosts); err != nil {
		return err
	}
	// Discovery and key fetches trust whatever the issuer URL answers. Plain http is for this
	// host and the hosts the admin lists: elsewhere an on-path attacker could serve both.
	if !o.Transport(u) {
		return fmt.Errorf("config: auth.oidc.issuer %q uses http on a host that is neither loopback nor in auth.oidc.plainHTTPHosts; use https or list the host", o.Issuer)
	}
	if o.Audience == "" {
		return errors.New("config: auth.oidc.audience is required")
	}
	if o.GroupsClaim == "" {
		o.GroupsClaim = "groups"
	}
	switch {
	case o.MaxTokenLifetime == 0:
		o.MaxTokenLifetime = 15 * time.Minute
	case o.MaxTokenLifetime < 0:
		return errors.New("config: auth.oidc.maxTokenLifetime must be positive")
	}
	for i, d := range a.DeniedSubjects {
		human, service := d.Iss != "" || d.Sub != "", d.Identity != "" || d.Name != ""
		switch {
		case human && service:
			return fmt.Errorf("config: auth.deniedSubjects[%d] names both a human and a service identity", i)
		case human && (d.Iss == "" || d.Sub == ""):
			return fmt.Errorf("config: auth.deniedSubjects[%d]: a human needs both iss and sub", i)
		case !human && !service:
			return fmt.Errorf("config: auth.deniedSubjects[%d] is empty", i)
		case service && (d.Identity == "" || d.Name == ""):
			return fmt.Errorf("config: auth.deniedSubjects[%d]: a service identity needs both identity and name", i)
		case service:
			if err := id.MustHave(d.Identity, id.Principal); err != nil {
				return fmt.Errorf("config: auth.deniedSubjects[%d]: %w", i, err)
			}
		}
	}
	return nil
}

// hostName is a DNS name: dot-separated labels of letters, digits and inner hyphens, each 1 to 63
// characters (RFC 1123 §2.1), at most 253 in all, so a mistyped entry fails at load rather than
// at discovery.
var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// Transport reports whether o permits a request to u: https, or plain http to this host or to a
// host in PlainHTTPHosts, by exact name. The issuer URL, the key set URL it advertises and every
// redirect must pass (persistence-api.md §10.1).
func (o OIDC) Transport(u *url.URL) bool { return transport(u, o.PlainHTTPHosts) }

// transport is the plain-http rule auth.oidc and provider share: https, or http to this host or to
// a listed host by exact name.
func transport(u *url.URL, plainHTTPHosts []string) bool {
	switch u.Scheme {
	case "https":
		return true
	case "http":
		h := u.Hostname()
		return loopback(h) || slices.ContainsFunc(plainHTTPHosts, func(p string) bool { return strings.EqualFold(p, h) })
	}
	return false
}

// checkHosts refuses a plainHTTPHosts entry that is not a bare DNS name.
func checkHosts(field string, hosts []string) error {
	for i, h := range hosts {
		if len(h) > 253 || !hostName.MatchString(h) {
			return fmt.Errorf("config: %s[%d] %q is not a bare host name", field, i, h)
		}
	}
	return nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

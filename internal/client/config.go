package client

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"
)

// Config is the contexts file (client-contracts.md §5 item 1): one current context and the
// contexts it may name. It holds no token, key or secret.
type Config struct {
	Current  string    `yaml:"current,omitempty" json:"current,omitempty"`
	Contexts []Context `yaml:"contexts" json:"contexts"`
}

// Context is one installation and how to reach and sign in to it (§5's table). The fields
// after Automation are written by the client from what the server last showed.
type Context struct {
	Name                 string      `yaml:"name" json:"name"`
	Server               string      `yaml:"server" json:"server"`
	CertificateAuthority string      `yaml:"certificateAuthority,omitempty" json:"certificateAuthority,omitempty"`
	Credential           string      `yaml:"credential" json:"credential"`
	Automation           *Automation `yaml:"automation,omitempty" json:"automation,omitempty"`
	OIDC                 *OIDC       `yaml:"oidc,omitempty" json:"oidc,omitempty"`

	LastEpoch string `yaml:"lastEpoch,omitempty" json:"lastEpoch,omitempty"`
	StartMode string `yaml:"startMode,omitempty" json:"startMode,omitempty"`
	// MaxTokenLifetimeSeconds is the maximum GET /server last served, for the lifetime pre-check
	// of client-contracts.md §9.6; 0 before the first read.
	MaxTokenLifetimeSeconds int `yaml:"maxTokenLifetimeSeconds,omitempty" json:"maxTokenLifetimeSeconds,omitempty"`
}

type Automation struct {
	TokenFile string `yaml:"tokenFile,omitempty" json:"tokenFile,omitempty"`
}

// OIDC is the identity provider and the public client registered for this CLI (§9.1). Audience
// is used only for the client's own pre-check (§9.6); TokenFile is the D2 (b) opt-in.
type OIDC struct {
	Issuer               string   `yaml:"issuer" json:"issuer"`
	ClientID             string   `yaml:"clientID" json:"clientID"`
	Scopes               []string `yaml:"scopes,omitempty" json:"scopes,omitempty"`
	Audience             string   `yaml:"audience,omitempty" json:"audience,omitempty"`
	CertificateAuthority string   `yaml:"certificateAuthority,omitempty" json:"certificateAuthority,omitempty"`
	TokenFile            string   `yaml:"tokenFile,omitempty" json:"tokenFile,omitempty"`
}

// ConfigPath is the contexts file under the user's configuration directory
// ($XDG_CONFIG_HOME/bronzeward/config.yaml on Linux).
func ConfigPath() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "bronzeward", "config.yaml"), nil
}

// LoadConfig reads the contexts file; a missing file is an empty configuration.
func LoadConfig() (*Config, error) {
	p, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return &Config{}, nil
	} else if err != nil {
		return nil, err
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		// The decoder quotes the file's own text, line feeds included, so the whole message is escaped.
		return nil, fmt.Errorf("%s: %w", printable(p), printableError(err))
	}
	return &c, nil
}

// UpdateConfig applies change to the contexts file under an exclusive lock held across the read,
// the change and the write, so concurrent commands never lose each other's updates. The file is
// written whole through an owner-only temporary file and a rename, so no reader sees half of it.
func UpdateConfig(change func(*Config) error) error {
	p, err := ConfigPath()
	if err != nil {
		return err
	}
	return update(p, change)
}

// update applies change to the YAML file p, a missing one read as T's zero value, as UpdateConfig
// describes.
func update[T any](p string, change func(*T) error) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(p+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	c := new(T)
	if b, err := os.ReadFile(p); err == nil {
		if err := yaml.Unmarshal(b, c); err != nil {
			return fmt.Errorf("%s: %w", printable(p), printableError(err))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := change(c); err != nil {
		return err
	}
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// Find returns the context named name, or nil.
func (c *Config) Find(name string) *Context {
	if i := slices.IndexFunc(c.Contexts, func(x Context) bool { return x.Name == name }); i >= 0 {
		return &c.Contexts[i]
	}
	return nil
}

// Named is the context name §5 item 1's precedence gives, and where it comes from: the --context flag,
// then BRONZEWARD_CONTEXT, then the current context. No context of that name need exist.
func (c *Config) Named(flag string) (name, from string) {
	if flag != "" {
		return flag, "--context"
	}
	if name = os.Getenv("BRONZEWARD_CONTEXT"); name != "" {
		return name, "BRONZEWARD_CONTEXT"
	}
	return c.Current, "the current context"
}

// Select is the context Named names.
func (c *Config) Select(flag string) (*Context, error) {
	name, from := c.Named(flag)
	if name == "" {
		return nil, errors.New("no context selected: add one with bronzewardctl context add")
	}
	if x := c.Find(name); x != nil {
		return x, nil
	}
	return nil, fmt.Errorf("context \"%s\", named by %s, does not exist", quoted(name), printable(from))
}

// Check refuses a context that cannot be used as written.
func (x *Context) Check() error {
	if err := x.checkName(); err != nil {
		return err
	}
	if err := endpoint(x.Server, "server"); err != nil {
		return err
	}
	switch {
	case x.Credential == "automation":
		return nil
	case x.Credential != "oidc":
		return fmt.Errorf("credential \"%s\": give automation or oidc", quoted(x.Credential))
	case x.OIDC == nil || x.OIDC.ClientID == "":
		return errors.New("an oidc context needs its issuer and client ID")
	}
	if err := endpoint(x.OIDC.Issuer, "oidc.issuer"); err != nil {
		return err
	}
	return x.OIDC.checkRequired()
}

// checkRequired refuses an oidc context with no scopes or no audience (§5, the table's oidc.scopes
// and oidc.audience rows), naming each field it lacks and what to add. A contexts file with such a
// context still loads, so context list, use and remove work on it; a command that opens a client or
// signs in meets this refusal first, before any request.
func (o *OIDC) checkRequired() error {
	var lacks []string
	if len(o.Scopes) == 0 {
		lacks = append(lacks, "oidc.scopes is empty: add scopes: [openid, offline_access] under oidc (context add: --scopes openid,offline_access)")
	}
	if o.Audience == "" {
		lacks = append(lacks, "oidc.audience is empty: add audience: <the value the server's auth.oidc.audience holds> under oidc (context add: --audience)")
	}
	if lacks == nil {
		return nil
	}
	return errors.New(strings.Join(lacks, "; "))
}

// checkName refuses a name that cannot name a file, such as its renewal lock.
func (x *Context) checkName() error {
	if x.Name == "" || strings.ContainsAny(x.Name, " \t\n/") {
		return fmt.Errorf("context name \"%s\": give a name without spaces or slashes", quoted(x.Name))
	}
	return nil
}

// endpoint parses an https URL, or an http one to a loopback address (§6 item 1).
func endpoint(raw, field string) error {
	if u, err := url.Parse(raw); err == nil && (u.RawQuery != "" || u.ForceQuery) {
		return fmt.Errorf("%s \"%s\": give a URL with a host and no query, fragment or user", printable(field), quoted(raw))
	}
	return checkEndpoint(raw, fmt.Sprintf("%s \"%s\"", printable(field), quoted(raw)))
}

// providerEndpoint is endpoint for a URL the identity provider names (its token and revocation
// endpoints, a redirect), which may carry a query, kept as it is. The refusal shows the URL's scheme
// and host at most: the rest is what the provider sent (remote.go).
func providerEndpoint(raw, field string) error {
	shown := field
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		shown = fmt.Sprintf("%s %s://%s", field, printable(u.Scheme), printable(u.Host))
	}
	return checkEndpoint(raw, shown)
}

// checkEndpoint refuses raw, shown in its refusal as shown. An empty fragment counts too: url.Parse
// drops it. A URL that printable would change is refused: url.Parse admits C1 controls and bytes
// that are not UTF-8, and a URL is shown in errors as it is (§6 item 4).
func checkEndpoint(raw, shown string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || strings.Contains(raw, "#") || u.User != nil {
		return fmt.Errorf("%s: give a URL with a host and no fragment or user", shown)
	}
	if printable(raw) != raw {
		return fmt.Errorf("%s: give a URL with no control characters", shown)
	}
	if u.Scheme == "https" || u.Scheme == "http" && loopback(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("%s: must be https; plain http is accepted only to a loopback address", shown)
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

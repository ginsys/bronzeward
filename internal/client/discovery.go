package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// ClientConfig is the static client-configuration file bronzeward-client.json at the web root
// (client-contracts.md §5 item 4, decision D3 (b)).
type ClientConfig struct {
	Issuer      string `json:"issuer"`
	Audience    string `json:"audience"`
	CLIClientID string `json:"cliClientId"`
	WebClientID string `json:"webClientId"`
	// RawScopes is the optional member as sent: space-separated scopes requested after openid
	// offline_access. Scopes is it split, nil when it is absent.
	RawScopes json.RawMessage `json:"scopes"`
	Scopes    []string        `json:"-"`
}

// baseScopes are always requested, so the client configuration file does not repeat them.
var baseScopes = []string{"openid", "offline_access"}

// DefaultScopes are the scopes a context asks for when its person names none: openid offline_access.
func DefaultScopes() []string { return slices.Clone(baseScopes) }

// OIDCScopes is the context's oidc.scopes for the file: openid offline_access followed by the file's
// scopes, which are none when it names no scopes. A stored context always holds its scopes (§5).
func (cc *ClientConfig) OIDCScopes() []string {
	return append(DefaultScopes(), cc.Scopes...)
}

func splitScopes(s string) []string {
	return slices.DeleteFunc(strings.Split(s, " "), func(s string) bool { return s == "" })
}

// checkScopes is why the scopes member is malformed, "" if it is not. As the web client reads it,
// each scope is an RFC 6749 scope-token and neither base scope is repeated.
func checkScopes(s string) string {
	scopes := splitScopes(s)
	if len(scopes) == 0 {
		return "scopes is empty"
	}
	for _, s := range scopes {
		if slices.Contains(baseScopes, s) {
			return "scopes repeats " + s + ", which is always requested"
		}
		if strings.ContainsFunc(s, func(r rune) bool { return r < 0x21 || r == 0x22 || r == 0x5c || r > 0x7e }) {
			return "scopes holds a character a scope cannot"
		}
	}
	return ""
}

// FetchClientConfig reads bronzeward-client.json at the web root of from, with x's TLS trust
// (§6), sending no credential and following no redirect.
func FetchClientConfig(x *Context, from string, verbose io.Writer) (*ClientConfig, error) {
	return FetchClientConfigContext(context.Background(), x, from, verbose)
}

// FetchClientConfigContext is FetchClientConfig that a Ctrl-C can end: ctx ends the request and the
// read of the body, and the read returns *Interrupted (#643).
func FetchClientConfigContext(ctx context.Context, x *Context, from string, verbose io.Writer) (*ClientConfig, error) {
	if err := endpoint(from, "--from"); err != nil {
		return nil, err
	}
	hc, err := httpClient(x, verbose)
	if err != nil {
		return nil, err
	}
	u, _ := url.Parse(from)
	u.Path, u.RawPath = "/bronzeward-client.json", ""
	// Nothing the host sent is shown but its status code (remote.go); u is the URL bronzewardctl formed.
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	r, err := hc.Do(q)
	if err != nil {
		if ctx.Err() != nil {
			return nil, &Interrupted{Route: "GET /bronzeward-client.json"}
		}
		if t := refusedTrust(x, u.Host, err); t != nil {
			return nil, t
		}
		return nil, fmt.Errorf("GET %s: %w", u, remoteFailure(err))
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s answered %d %s, not the client configuration file; bronzewardctl follows no redirect", u, r.StatusCode, http.StatusText(r.StatusCode))
	}
	var cc ClientConfig
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&cc); err != nil {
		if ctx.Err() != nil { // the Ctrl-C ended the read of the body, as it ends the request
			return nil, &Interrupted{Route: "GET /bronzeward-client.json"}
		}
		return nil, fmt.Errorf("GET %s: its answer could not be read as a client configuration file", u)
	}
	if cc.Issuer == "" || cc.CLIClientID == "" {
		return nil, fmt.Errorf("GET %s: the file names no issuer or no cliClientId", u)
	}
	// The issuer is the host's text until it is checked: Context.Check would quote it whole.
	if err := providerEndpoint(cc.Issuer, fmt.Sprintf("GET %s: the file's issuer", u)); err != nil {
		return nil, err
	}
	if v, _ := url.Parse(cc.Issuer); v.RawQuery != "" || v.ForceQuery {
		return nil, fmt.Errorf("GET %s: the file's issuer %s://%s: give a URL with no query", u, printable(v.Scheme), printable(v.Host))
	}
	if cc.Audience == "" {
		return nil, fmt.Errorf("GET %s: the file names no audience, which a context needs: give --server, --issuer, --client-id and --audience by hand instead of --from", u)
	}
	if cc.RawScopes != nil {
		// A null is no string either; Unmarshal would leave s empty without an error.
		var s string
		why := "scopes is not a string"
		if string(cc.RawScopes) != "null" && json.Unmarshal(cc.RawScopes, &s) == nil {
			why = checkScopes(s)
		}
		if why != "" {
			return nil, fmt.Errorf("GET %s: %s", u, why)
		}
		cc.Scopes = splitScopes(s)
	}
	return &cc, nil
}

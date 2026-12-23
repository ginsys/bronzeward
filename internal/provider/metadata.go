package provider

import (
	"context"
	"errors"
	"net/http"

	"github.com/ginsys/bronzeward/internal/classify"
)

// Metadata is the metadata identity's provider client (dependency-monitor.md §4): one GET by name
// of a KV generation's or CA key path's metadata or a Transit key's, returned as the provider answered for the
// classifier (§3), which alone decides what a status means. It has no LIST, no data read and no
// Transit operation (TestMetadataMethodSet).
type Metadata struct{ c *client }

// NewMetadata builds the client without contacting the provider. namespace is the OpenBao namespace
// the requests are sent in, "" for the root (CheckNamespace); every constructor takes it the same way.
func NewMetadata(addr, namespace string, tok Credential) (*Metadata, error) {
	c, err := newClient(addr, namespace, tok)
	if err != nil {
		return nil, err
	}
	return &Metadata{c: c}, nil
}

// KV asks for secret/metadata/<p>. The error is only a path NewGenerationPath or NewCAPath did
// not make; no request is then sent.
func (m *Metadata) KV(ctx context.Context, p KVPath) (classify.Answer, error) {
	if p == nil || p.zero() {
		return classify.Answer{}, errors.New("provider: a path made by NewGenerationPath or NewCAPath is required")
	}
	return m.c.get(ctx, "/v1/secret/metadata/"+p.String()), nil
}

// Transit asks for transit/keys/<key>. The error is only a key name transitPath refuses; no
// request is then sent.
func (m *Metadata) Transit(ctx context.Context, key string) (classify.Answer, error) {
	path, err := transitPath("keys", key)
	if err != nil {
		return classify.Answer{}, err
	}
	return m.c.get(ctx, path), nil
}

// get sends one GET and returns the answer unmapped: its status, Date header and body. No answer
// (a transport failure, a timeout, a cancelled context, or a body that could not be read in
// full) is Unreachable. A body over maxResponse is dropped, which the classifier finds
// unreadable. A redirect is not followed (newClient).
//
// A call the identity has no token for takes its sign-in's class (compilation.md §1.1): denied is a
// 403, a sealed provider's 503 stays one, and anything else is Unreachable.
func (c *client) get(ctx context.Context, path string) classify.Answer {
	a, err := c.send(ctx, http.MethodGet, path, nil)
	var failed *signInError
	switch {
	case errors.As(err, &failed) && errors.Is(err, ErrDenied):
		// The refused answer, when the call got one, keeps its Date.
		a.status = http.StatusForbidden
	case errors.As(err, &failed) && failed.status == http.StatusServiceUnavailable:
		return classify.Answer{Status: failed.status}
	case err != nil:
		return classify.Answer{Unreachable: true}
	}
	if len(a.body) > maxResponse {
		a.body = nil
	}
	return classify.Answer{Status: a.status, Date: a.date, Body: classify.NewBody(a.body)}
}

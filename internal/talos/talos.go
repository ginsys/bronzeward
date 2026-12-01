// Package talos reads a node's machine configuration and Talos version through the Talos Go
// machinery, in process: a talosctl subprocess would put the configuration on a pipe. The
// machinery client can also apply, reset, reboot and upgrade; this package exposes none of that.
// Its surface is Reader's four methods, and guard_test.go holds the package's source to an
// allowlist of machinery calls so that a mutating call cannot be added unnoticed.
//
// The caller supplies the cluster's talosconfig, as read from the provider, and the machine's
// endpoint (persistence-api §3.3). The client dials that endpoint only and sends no node metadata,
// so the request is about the node that answers it, whatever the talosconfig names.
package talos

import (
	"context"
	"errors"
	"fmt"

	"github.com/cosi-project/runtime/pkg/safe"
	"github.com/cosi-project/runtime/pkg/state"
	"github.com/ginsys/bronzeward/internal/clusterid"
	"github.com/siderolabs/talos/pkg/machinery/client"
	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"github.com/siderolabs/talos/pkg/machinery/resources/cluster"
	cfgres "github.com/siderolabs/talos/pkg/machinery/resources/config"
	"github.com/siderolabs/talos/pkg/machinery/resources/hardware"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Reader reads one node. It holds no call that changes the node.
type Reader interface {
	// MachineConfig reads the node's active machine configuration (the v1alpha1 resource).
	MachineConfig(ctx context.Context) (Config, error)
	// Version is the node's Talos tag.
	Version(ctx context.Context) (string, error)
	// Identity is what the node reports about itself, for the identity check (persistence-api
	// §3.3).
	Identity(ctx context.Context) (Identity, error)
	Close() error
}

// Identity is a node's report of itself, each value as Talos prints it, unnormalised: the SMBIOS
// UUID ("" when the node reports none: no SystemInformation resource, or an empty UUID in one), the
// Talos node ID and the Talos cluster ID.
type Identity struct {
	SMBIOSUUID, NodeID, ClusterID string
}

// DialOption changes how Dial checks the node's certificate; it never changes the address dialled.
type DialOption func(*dialOptions)

type dialOptions struct{ serverName string }

// ServerName is the name the node's certificate is checked against, in place of the address dialled:
// the name an endpoint was resolved from, as talosctl checks it. The connection still goes to the
// address and the CA still decides what is trusted. name is a bare host, no port; "" adds nothing.
func ServerName(name string) DialOption { return func(o *dialOptions) { o.serverName = name } }

// Dial makes a Reader for the node at endpoint (ParseEndpoint's grammar) from a talosconfig's
// bytes. Only the current context's certificate authority, client certificate and key are used:
// its endpoints, nodes and auth block are not, and nothing is read from or written to disk. It
// makes no request; a request's deadline is its context's. Its errors never quote the talosconfig,
// which holds the client key.
func Dial(ctx context.Context, talosconfig []byte, endpoint string, opts ...DialOption) (Reader, error) {
	ep, err := ParseEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	creds, err := currentCredentials(talosconfig)
	if err != nil {
		return nil, err
	}
	var o dialOptions
	for _, f := range opts {
		f(&o)
	}
	co := []client.OptionFunc{client.WithConfigContext(creds), client.WithEndpoints(ep)}
	if o.serverName != "" {
		co = append(co, client.WithGRPCDialOptions(grpc.WithAuthority(o.serverName)))
	}
	c, err := client.New(ctx, co...)
	if err != nil {
		return nil, errors.New("talos: the talosconfig's certificate authority, certificate or key is unusable")
	}
	return &reader{api: c}, nil
}

// currentCredentials is the certificate authority, certificate and key of the talosconfig's current
// context, and nothing else from it. The machinery's parser panics on some malformed documents (it
// dereferences a null context while upgrading one: machinery v1.13.6, client/config/config.go:81);
// a credential read from the provider is input, so a panic is that document's refusal, its value
// dropped unread.
func currentCredentials(talosconfig []byte) (creds *clientconfig.Context, err error) {
	notTalosconfig := errors.New("talos: the talosconfig is not a talosconfig document")
	defer func() {
		if recover() != nil {
			creds, err = nil, notTalosconfig
		}
	}()
	cfg, err := clientconfig.FromBytes(talosconfig)
	if err != nil {
		return nil, notTalosconfig
	}
	cur := cfg.Contexts[cfg.Context]
	if cur == nil || cur.CA == "" || cur.Crt == "" || cur.Key == "" {
		return nil, errors.New("talos: the talosconfig's current context has no certificate authority, certificate and key")
	}
	return &clientconfig.Context{CA: cur.CA, Crt: cur.Crt, Key: cur.Key}, nil
}

type reader struct {
	api *client.Client
}

// direct is ctx without node routing metadata. apid forwards a request carrying node or nodes to
// the nodes named there; the request must be answered by the node at the dialled endpoint
// (persistence-api §3.3), whatever the caller's context holds. Other metadata is kept.
func direct(ctx context.Context) context.Context {
	md, ok := metadata.FromOutgoingContext(ctx)
	if !ok {
		return ctx
	}
	md = md.Copy()
	md.Delete("node")
	md.Delete("nodes")
	return metadata.NewOutgoingContext(ctx, md)
}

// requestError is a failed node request in this package's own words. The machinery's error text
// is not kept: it decodes the configuration before returning it, and a decoder error quotes the
// rejected YAML, i.e. the configuration's secrets. The gRPC code (status.Code) and a context error
// (errors.Is) are kept. COSI's client answers a missing resource with its own not-found error, which
// hides the gRPC status, so that one is kept as NotFound.
type requestError struct {
	what string
	code codes.Code
	ctx  error
	// undecodable is a read whose answer reached the client and could not be decoded there.
	undecodable bool
}

// ErrUndecodable is what errors.Is finds in a MachineConfig error when the node answered and the
// client's machinery could not decode the answer: a configuration with a document kind it does not
// register, for one. It is a mark, not a message: the machinery's text is not kept (requestError).
var ErrUndecodable = errors.New("talos: the machine configuration could not be decoded")

func (e *requestError) Is(target error) bool { return target == ErrUndecodable && e.undecodable }

// decodeFailed is err, a failed read of one resource, being the client's own decode failure. COSI's
// client answers a transport failure with a gRPC status and a missing resource with its not-found
// error. For a body it cannot decode it returns the decoder's plain error, which is neither.
func decodeFailed(ctx context.Context, err error) bool {
	if ctx.Err() != nil || state.IsNotFoundError(err) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	_, isStatus := status.FromError(err)
	return !isStatus
}

func newRequestError(ctx context.Context, what string, err error) error {
	code := status.Code(err)
	if state.IsNotFoundError(err) {
		code = codes.NotFound
	}
	return &requestError{what: what, code: code, ctx: ctx.Err()}
}

func (e *requestError) Error() string {
	s := "talos: " + e.what + ": " + e.code.String()
	if e.ctx != nil {
		s += ": " + e.ctx.Error()
	}
	return s
}

func (e *requestError) GRPCStatus() *status.Status { return status.New(e.code, e.code.String()) }
func (e *requestError) Unwrap() error              { return e.ctx }

func (r *reader) MachineConfig(ctx context.Context) (Config, error) {
	mc, err := safe.StateGetByID[*cfgres.MachineConfig](direct(ctx), r.api.COSI, cfgres.ActiveID)
	if err != nil {
		re := newRequestError(ctx, "reading the machine configuration", err).(*requestError)
		re.undecodable = decodeFailed(ctx, err)
		return Config{}, re
	}
	b, err := mc.Provider().Bytes()
	if err != nil {
		return Config{}, errors.New("talos: the machine configuration could not be encoded")
	}
	return newConfig(b, mc.Metadata().Version().String()), nil
}

func (r *reader) Version(ctx context.Context) (string, error) {
	resp, err := r.api.Version(direct(ctx))
	if err != nil {
		return "", newRequestError(ctx, "version", err)
	}
	msgs := resp.GetMessages()
	if len(msgs) != 1 {
		return "", fmt.Errorf("talos: version: %d answers for one node", len(msgs))
	}
	if msgs[0].GetMetadata().GetError() != "" {
		return "", errors.New("talos: version: the node answered an error")
	}
	tag := msgs[0].GetVersion().GetTag()
	if tag == "" {
		return "", errors.New("talos: version: no tag")
	}
	return tag, nil
}

// Identity is readIdentity on the reader's client.
func (r *reader) Identity(ctx context.Context) (Identity, error) {
	return readIdentity(ctx, r.api)
}

// readIdentity reads the node's SystemInformation, Identity and Info resources, in that order, on
// c. It is the one identity read: the Reader's, and the one an Applier makes on the connection it
// then sends on (execution-recovery.md §3.5). guard_test.go holds its body to these three reads,
// so lending it the sending client lends no other. Only the SystemInformation resource may be
// missing: a node without SMBIOS (a container node) has none, while every node has a node identity
// and cluster information, so their absence is a failure.
func readIdentity(ctx context.Context, c *client.Client) (Identity, error) {
	var id Identity
	si, err := safe.StateGetByID[*hardware.SystemInformation](direct(ctx), c.COSI, hardware.SystemInformationID)
	switch {
	case err == nil:
		id.SMBIOSUUID = si.TypedSpec().UUID
	case !state.IsNotFoundError(err):
		return Identity{}, newRequestError(ctx, "reading the system information", err)
	}
	ni, err := safe.StateGetByID[*cluster.Identity](direct(ctx), c.COSI, cluster.LocalIdentity)
	if err != nil {
		return Identity{}, newRequestError(ctx, "reading the node identity", err)
	}
	ci, err := safe.StateGetByID[*cluster.Info](direct(ctx), c.COSI, cluster.InfoID)
	if err != nil {
		return Identity{}, newRequestError(ctx, "reading the cluster information", err)
	}
	id.NodeID, id.ClusterID = ni.TypedSpec().NodeID, ci.TypedSpec().ClusterID
	// The cluster ID is read in the spelling its Talos version prints; the server compares one, the
	// standard spelling (persistence-api.md §7.3). A value that is no cluster ID stays as read, so the
	// caller's form check refuses it and nothing here repairs it.
	if canonical, ok := clusterid.Canonical(id.ClusterID); ok {
		id.ClusterID = canonical
	}
	return id, nil
}

func (r *reader) Close() error { return r.api.Close() }

// Config is a machine configuration as read, with its secrets; ingest.FromTalos turns it into the
// unresolved input ingestion sanitizes. It does not render: every fmt verb
// prints a placeholder and the marshallers fail. The text sits behind a pointer to a string: fmt
// prints a struct holding a Config in an unexported field by reflection, past those methods, and
// under a verb a pointer does not take (%s, %q) it dereferences a pointer to a slice, array,
// struct or map, but never one to a string. Bytes is the one way out, and guard_test.go limits
// its callers to this package and internal/ingest.
type Config struct {
	s  *string
	rv string
}

func newConfig(b []byte, resourceVersion string) Config {
	s := string(b)
	return Config{s: &s, rv: resourceVersion}
}

// Bytes is a copy of the configuration.
func (c Config) Bytes() []byte {
	if c.s == nil {
		return nil
	}
	return []byte(*c.s)
}

// ResourceVersion is the COSI resource version the configuration was read at.
func (c Config) ResourceVersion() string { return c.rv }

// Digest is the configuration's ConfigurationDigest, for a caller that records the digest and
// never needs the bytes (an observation, execution-recovery.md §4.1).
func (c Config) Digest() [32]byte {
	if c.s == nil {
		return ConfigurationDigest(nil)
	}
	return ConfigurationDigest([]byte(*c.s))
}

const placeholder = "[talos machine configuration]"

var errRender = errors.New("talos: a machine configuration is not marshalled")

func (Config) String() string               { return placeholder }
func (Config) GoString() string             { return placeholder }
func (Config) Format(f fmt.State, _ rune)   { fmt.Fprint(f, placeholder) }
func (Config) MarshalJSON() ([]byte, error) { return nil, errRender }
func (Config) MarshalText() ([]byte, error) { return nil, errRender }
func (Config) MarshalYAML() (any, error)    { return nil, errRender }

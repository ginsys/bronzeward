package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/role"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/staging"
	"github.com/ginsys/bronzeward/internal/talos"
)

// nodeTimeout bounds each request to a node, so that an endpoint that does not answer fails the
// ingestion talos-access-unavailable instead of holding its claim to the lease.
const nodeTimeout = 10 * time.Second

// readNode is a source machine job's input (persistence-api.md §3.3): a certificate signed for this
// read from the CA key version the cluster's latest first-key act names, its identity and the
// endpoint recorded as an event of the operation, committed before the node is dialled; the node
// dialled at the machine's endpoint, its identity compared with the machine's and its cluster's
// records; then its machine configuration. The certificate lives to cover the dial and the three
// node requests (nodeUseLife) and no connection outlives it. A failure is the operation's refusal, naming the cluster or the
// machine and never a value or a client's text; an error stops the run. The credential and the
// reader live only for this call.
func (a *API) readNode(ctx context.Context, j job) (ingest.Unresolved, *refusal, error) {
	n := j.node
	cert, cause, err := a.certFor(ctx, j.claim.Cluster, role.Admin, nodeUseLife*a.o.nodeTimeout)
	if err != nil {
		if ctx.Err() != nil {
			return ingest.Unresolved{}, nil, errStop
		}
		if cause == "" { // a database failure, not a credential one: the run stops with it
			return ingest.Unresolved{}, nil, err
		}
		return ingest.Unresolved{}, a.accessFailure(j, cause, "cluster", j.claim.Cluster, err), nil
	}
	v := cert.CA()
	if err := a.inTx(ctx, func(tx *sql.Tx) error {
		if err := staging.Hold(ctx, tx, a.d.owner, j.claim); err != nil {
			return err
		}
		return a.event(ctx, tx, j, map[string]any{"type": "talos-access", "path": v.Path, "version": v.Version,
			"createdTime": v.CreatedTime.UTC().Format(time.RFC3339Nano), "serial": cert.Serial(),
			"notAfter": cert.NotAfter().UTC().Format(time.RFC3339), "endpoint": n.endpoint})
	}); err != nil {
		return ingest.Unresolved{}, nil, fmt.Errorf("recording the Talos access: %w", err)
	}
	tc, err := cert.Config(n.endpoint)
	if err != nil {
		return ingest.Unresolved{}, a.accessFailure(j, "talosconfig", "cluster", j.claim.Cluster, err), nil
	}
	r, err := a.o.dial(ctx, tc, n.endpoint)
	clear(tc)
	if err != nil {
		return ingest.Unresolved{}, a.accessFailure(j, "talosconfig", "cluster", j.claim.Cluster, err), nil
	}
	r = talos.Bound(r, cert.NotAfter())
	defer r.Close()

	id, err := nodeRead(ctx, a.o.nodeTimeout, r.Identity)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return ingest.Unresolved{}, nil, errStop
		case unanswered(err): // the connection was not accepted, or the node did not answer
			return ingest.Unresolved{}, a.accessFailure(j, "node-unreachable", "machine", j.claim.Machine, err), nil
		}
		return ingest.Unresolved{}, a.mismatch(j, "identity-read", err), nil
	}
	if cause := n.mismatch(id); cause != "" {
		return ingest.Unresolved{}, a.mismatch(j, cause, nil), nil
	}
	cfg, err := nodeRead(ctx, a.o.nodeTimeout, r.MachineConfig)
	if err != nil {
		if ctx.Err() != nil {
			return ingest.Unresolved{}, nil, errStop
		}
		return ingest.Unresolved{}, a.accessFailure(j, configReadCause(err), "machine", j.claim.Machine, err), nil
	}
	return ingest.FromTalos(cfg), nil, nil
}

// configReadCause is the cause of a failed machine configuration read. A node that stopped
// answering gives the identity read's own cause, node-unreachable, as the observation loop does
// (observe.go). A node that answered with a configuration the client's machinery cannot decode
// (a document kind newer than the machinery, or a configuration that a newer machinery no longer
// accepts) gives machine-config-undecodable; retrying does not help. Any other failure is machine-config: a credential Talos
// accepts for the identity but refuses for the configuration (a role without os:admin), for one.
func configReadCause(err error) string {
	switch {
	case unanswered(err):
		return "node-unreachable"
	case errors.Is(err, talos.ErrUndecodable):
		return "machine-config-undecodable"
	}
	return "machine-config"
}

// nodeRead runs one request to the node, bounded by timeout.
func nodeRead[T any](ctx context.Context, timeout time.Duration, read func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return read(ctx)
}

// unanswered is a node request that reached no answer: a connection the node did not accept (a
// refused handshake included) or a request it did not answer in time.
func unanswered(err error) bool {
	c := status.Code(err)
	return c == codes.Unavailable || c == codes.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded)
}

// mismatch is the cause, if any, for which the node that answered is not the recorded machine
// (§3.3, execution and recovery choice §10.26): for a machine recorded by SMBIOS UUID, a different
// or absent UUID; for one recorded by Talos node ID, any reported UUID or a different node ID; for
// either, a different Talos cluster ID. A recorded UUID is the database's lowercase form.
func (n *node) mismatch(got talos.Identity) string {
	switch {
	case n.smbiosUUID != "" && strings.ToLower(got.SMBIOSUUID) != n.smbiosUUID:
		return "smbios-uuid"
	case n.smbiosUUID == "" && got.SMBIOSUUID != "":
		return "smbios-uuid"
	case n.smbiosUUID == "" && got.NodeID != n.nodeID:
		return "node-id"
	case got.ClusterID != n.clusterID:
		return "cluster-id"
	}
	return ""
}

func (a *API) accessFailure(j job, cause, subject, id string, err error) *refusal {
	a.quote(j, cause, err)
	detail := "the machine could not be read through its cluster's Talos access; the claim is abandoned"
	switch cause {
	case "absent":
		detail = noFirstKeyDetail + "; the claim is abandoned"
	case "machine-config-undecodable":
		detail = "the machine answered, but this server's Talos library cannot load its configuration; repair it with talosctl, or run a Bronzeward release whose Talos library loads it; the claim is abandoned"
	}
	r := refuse(http.StatusServiceUnavailable, "talos-access-unavailable", detail).with(subject, id)
	r.cause = cause
	return r
}

func (a *API) mismatch(j job, cause string, err error) *refusal {
	a.quote(j, cause, err)
	r := refuse(http.StatusConflict, "machine-identity-mismatch",
		"the node read is not the recorded machine; the claim is abandoned and nothing read is kept").with("machine", j.claim.Machine)
	r.cause = cause
	// The problem names the cause only when it is one of the three identity field names, a closed set that
	// carries no node value. Any other cause (identity-read) and any provider text stay out of the document.
	switch cause {
	case "smbios-uuid", "node-id", "cluster-id":
		r.with("cause", cause)
	}
	return r
}

// quote logs err's text under the pass-through control only: a provider's or a client's error
// can quote what it read (§3.3), so a failure is otherwise reported by its cause alone.
func (a *API) quote(j job, cause string, err error) {
	if a.o.quoteErrors && err != nil {
		a.o.logf("ingestion %s: %s: %v", j.claim.ID, cause, err)
	}
}

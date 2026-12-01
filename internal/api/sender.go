package api

import (
	"context"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos"
	"github.com/ginsys/bronzeward/internal/talos/signer"
)

// This file is the dispatch sender (execution-recovery.md §3.5): the one file of this package that
// dials a client able to send a mutating request, takes a decrypted artifact's bytes or makes the
// request. internal/talos's guard holds every other file to that.

// applyDialer dials a client able to send a mutating request to the node at endpoint.
type applyDialer func(ctx context.Context, talosconfig []byte, endpoint string) (talos.Applier, error)

// send makes the attempt's one request: it dials the node at the attempt's route with certificate
// cert, whose connection is closed at its NotAfter, reads that node's identity on the same
// connection and, only if it is the recorded machine's (node.mismatch, ER §3.5 and §10.26), sends
// art to it in no-reboot mode under ctx's deadline, the attempt's transport deadline. The evidence
// comparison read another connection, and the address can have moved to another machine since.
// Every outcome is the Response the attempt records; one that could not be dialled or started, a
// refused or unread identity included, is a transport failure, which accounts for nothing (§5.1).
// The configuration and the bytes live only in this call.
func (a *API) send(ctx context.Context, cert signer.Cert, at attempted, art provider.Artifact) talos.Response {
	dial := a.o.dialApply
	if dial == nil {
		dial = talos.DialApplier
	}
	talosconfig, err := cert.Config(at.Route)
	if err != nil {
		return talos.TransportFailure()
	}
	ap, err := dial(ctx, talosconfig, at.Route)
	clear(talosconfig)
	if err != nil {
		return talos.TransportFailure()
	}
	ap = talos.BoundApplier(ap, cert.NotAfter())
	defer func() { _ = ap.Close() }()
	b := provider.ArtifactBytes(art)
	defer clear(b)
	var cause string // the identity field that differs, one of node.mismatch's closed set
	resp, err := ap.ApplyNoReboot(ctx, b, func(got talos.Identity) bool {
		cause = at.Node.mismatch(got)
		return cause == ""
	})
	if err != nil { // the request was not made
		switch {
		case cause != "":
			a.o.logf("attempt %s: nothing sent: the node at the route is not the recorded machine (%s)", at.Attempt, cause)
		default: // this package's or internal/talos's own words, which quote nothing a node said
			a.o.logf("attempt %s: nothing sent: %v", at.Attempt, err)
		}
		return talos.TransportFailure()
	}
	return resp
}

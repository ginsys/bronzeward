package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
	"github.com/ginsys/bronzeward/internal/id"
)

// A cluster given by name or by identifier (ginsys/bronzeward#1665): every command that takes a cluster takes either.
// The server takes identifiers only, so a name is looked up here before anything is built from it.

// isClusterID reports whether ref has the shape of a cluster identifier. A name may begin with cl_ without being one.
func isClusterID(ref string) bool { return id.MustHave(ref, id.Cluster) == nil }

// clusterByRef is the cluster ref names: an identifier, or a name that exactly one cluster holds. It reads the cluster
// either way, for a command that shows or judges what it holds. at is that read: a write built from the cluster binds
// to it, so that an epoch change after it sends nothing (client-contracts.md §8.5).
func clusterByRef(c *client.Client, ref string) (x apitypes.ClusterBody, at epochBind, err error) {
	// What is no identifier is a name, one that begins with cl_ too, and is never put into the path of one cluster.
	if isClusterID(ref) {
		path := "/clusters/" + url.PathEscape(ref)
		r, err := c.Get(path)
		if err != nil {
			return x, at, err
		}
		// The answer's own epoch and move count: the client's may be past both, by the refresh that follows a new epoch.
		at = *boundTo(c, r)
		if err := json.Unmarshal(r.Body, &x); err != nil {
			return x, at, fmt.Errorf("GET /api/v1%s cannot be read: %w", path, err)
		}
		return x, at, nil
	}
	items, epoch, moves, err := c.ListBound("/clusters?limit=500")
	if err != nil {
		return x, at, err
	}
	if epoch == "" {
		epoch = c.Context.LastEpoch
	}
	at = epochBind{epoch: epoch, moves: moves}
	all, err := decode[apitypes.ClusterBody](c, items...)
	if err != nil {
		return x, at, err
	}
	var ids []string
	for _, cl := range all {
		if cl.Name == ref {
			x, ids = cl, append(ids, cl.Id)
		}
	}
	switch len(ids) {
	case 0:
		return x, at, usageError{ef("no cluster is named %s; nothing was sent", ref)}
	case 1:
		return x, at, nil
	}
	return x, at, usageError{ef("%s names %d clusters: %s; give the identifier; nothing was sent", ref, len(ids), strings.Join(ids, ", "))}
}

// clusterID is the identifier of the cluster ref names, for a command that needs no more of it: an identifier is
// answered as it is, with no request.
func clusterID(c *client.Client, ref string) (string, error) {
	if isClusterID(ref) {
		return ref, nil
	}
	cl, _, err := clusterByRef(c, ref)
	return cl.Id, err
}

// clusterFilter is a list's path for listResolved where the client itself applies the --cluster filter: it puts the
// identifier in place of a name before the filter runs.
func clusterFilter(cluster *string, path string) func(*client.Client) (string, url.Values, error) {
	return func(c *client.Client) (_ string, _ url.Values, err error) {
		if *cluster != "" {
			*cluster, err = clusterID(c, *cluster)
		}
		return path, url.Values{}, err
	}
}

// writeForCluster is writeNamed for a cluster: it sends the write build makes of the identifier of the cluster ref
// names. A write built from a name is bound to the epoch of the lookup, and its repeat instruction names the
// identifier. rp is the write's repeat, which a name refuses (repeatByClusterID).
func (e *env) writeForCluster(ref string, rp *client.Repeat, build func(cluster string) *client.Write,
	say func(*client.Client, *client.Response) ([]string, error)) (err error) {
	if err := repeatByClusterID(ref, rp); err != nil {
		return err
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	if isClusterID(ref) {
		return e.writeWith(c, nil, build(ref), say)
	}
	// Reading the server refuses one below client.MinRevision before any other request.
	if err := serverRead(c); err != nil {
		return err
	}
	cl, at, err := clusterByRef(c, ref)
	if err != nil {
		return err
	}
	w := build(cl.Id)
	w.ReadsAt(at.epoch, at.moves)
	e.typed.set("cluster", cl.Id)
	return e.writeWith(c, nil, w, say)
}

// repeatByClusterID refuses a repeat that gives its cluster by name, before anything is sent or read: the name may now
// find another cluster, and a repeat is the request that was sent (client-contracts.md §8.4 item 4).
func repeatByClusterID(ref string, rp *client.Repeat) error {
	if rp == nil || isClusterID(ref) {
		return nil
	}
	return usageError{fmt.Errorf("a repeat takes the cluster's ID, not the name %s, which may now find another cluster: give the ID the outcome-unknown block printed; nothing was sent", client.Printable(ref))}
}

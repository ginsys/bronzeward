package main

import (
	"errors"
	"fmt"
	"net/url"
	"text/tabwriter"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// versionsRevision is the API revision that serves the versions of a cluster and a machine's two
// numbers. A server below it says nothing of either.
const versionsRevision = 68

// versionList prints the versions of a cluster, newest first (persistence-api.md §3.8). They are not
// this client's version, which `version` alone prints.
func (e *env) versionList(args []string) error {
	var l listing
	var cluster string
	if _, err := e.paged("version list", args, 0, &l, filters(map[string]*string{"cluster": &cluster})); err != nil {
		return err
	}
	if cluster == "" {
		return usageError{errors.New("version list needs --cluster; nothing was read")}
	}
	at := func(c *client.Client) (string, url.Values, error) {
		// Before the lookup: the route's 404 would read as a cluster that does not exist.
		if c.Revision < versionsRevision {
			return "", nil, usageError{fmt.Errorf("the server serves API revision %d; listing the versions of a cluster needs revision %d or later; nothing was read", c.Revision, versionsRevision)}
		}
		id, err := clusterID(c, cluster)
		return "/clusters/" + url.PathEscape(id) + "/versions", url.Values{}, err
	}
	return listResolved(e, l, at, nil, func(v *apitypes.VersionBody) []string { return []string{v.PublishedBy.Principal} }, nil,
		"NUMBER\tRELEASE\tPUBLISHED\tBY\tMADE BY", "", func(w *tabwriter.Writer, v *apitypes.VersionBody) {
			tf(w, "%d\t%s\t%s\t%s (%s)\t%s\n", v.Number, v.Release, when(v.PublishedAt), e.who(v.PublishedBy.Principal), v.PublishedBy.Role, v.MadeBy)
		})
}

// versionLines are a machine's two numbers: the version it should run and the one it runs.
func versionLines(m apitypes.MachineBody) (should, runs string) {
	number := func(n *int) string {
		if n == nil {
			return "none"
		}
		return sf("version %d", *n)
	}
	should, runs = number(m.ShouldRunVersion), number(m.RunsVersion)
	switch {
	case m.RunsAsImported:
		runs = "as imported"
	case m.RunsVersion == nil:
		runs = "not known"
	}
	return should, runs
}

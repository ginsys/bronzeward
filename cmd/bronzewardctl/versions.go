package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
	"github.com/ginsys/bronzeward/internal/id"
)

// versionsRevision is the API revision that serves the versions of a cluster and a machine's two
// numbers. A server below it says nothing of either.
const versionsRevision = 70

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

// versionRevision is the API revision that serves one version of a cluster.
const versionRevision = 72

// versionShow prints one version of a cluster, named by its number or its release: the fragments at
// each place, then each machine with what it attaches itself. It prints no machine's own text, in
// any form: that is a stored document, which can hold a value nobody marked as secret, and only
// import-base document shows one, on a terminal (client-contracts.md §11.3).
func (e *env) versionShow(args []string) error {
	var cluster string
	pos, err := e.parse("version show", args, 1, func(fs *flag.FlagSet) { fs.StringVar(&cluster, "cluster", "", "") })
	if err != nil {
		return err
	}
	ref := pos[0]
	number, numberErr := strconv.Atoi(ref)
	switch {
	case cluster == "":
		return usageError{errors.New("version show needs --cluster; nothing was read")}
	case id.MustHave(ref, id.Release) != nil && (numberErr != nil || number < 1):
		return usageError{ef("version show takes a version's number or its release, not %s; nothing was read", ref)}
	}
	at := func(c *client.Client) (string, error) {
		// Before the lookup: the route's 404 would read as a version that does not exist.
		if c.Revision < versionRevision {
			return "", usageError{fmt.Errorf("the server serves API revision %d; showing a version needs revision %d or later; nothing was read", c.Revision, versionRevision)}
		}
		of, err := clusterID(c, cluster)
		if err != nil {
			return "", err
		}
		path := "/clusters/" + url.PathEscape(of) + "/versions"
		release := ref
		if numberErr == nil {
			list := c.Context.Command("version list --cluster " + client.ShellWord(cluster))
			if release, err = releaseOfVersion(c, path, number, list); err != nil {
				return "", err
			}
		}
		return path + "/" + url.PathEscape(release), nil
	}
	var cx *client.Context // of the session, for the command that a line names
	return showThenAt(e, at, func(c *client.Client, r *client.Response, v *apitypes.VersionDetailBody) (err error) {
		cx = c.Context
		e.preload(c, v.PublishedBy.Principal)
		for i := range v.Machines {
			v.Machines[i].Document = nil
		}
		r.Body, err = json.Marshal(v)
		return err
	}, func(w *tabwriter.Writer, v *apitypes.VersionDetailBody) { e.versionTable(w, v, cx) })
}

// releaseOfVersion reads the version list, newest first, until it holds the version of number.
func releaseOfVersion(c *client.Client, path string, number int, list string) (string, error) {
	q := url.Values{"limit": {"200"}}
	for {
		r, err := c.Get(path + "?" + q.Encode())
		if err != nil {
			return "", err
		}
		page, err := decode[apitypes.VersionPage](c, r.Body)
		if err != nil {
			return "", err
		}
		for _, v := range page[0].Items {
			if v.Number == number {
				return v.Release, nil
			}
		}
		next := page[0].Next
		if next == nil || *next == "" || len(page[0].Items) == 0 || page[0].Items[len(page[0].Items)-1].Number < number {
			return "", usageError{fmt.Errorf("the cluster has no version %d; %s shows those it has", number, list)}
		}
		q.Set("cursor", *next)
	}
}

func (e *env) versionTable(w *tabwriter.Writer, v *apitypes.VersionDetailBody, cx *client.Context) {
	tf(w, "Version %d\t%s\n", v.Number, v.Release)
	tf(w, "Published\t%s by %s (%s), %s\n\n", when(v.PublishedAt), e.who(v.PublishedBy.Principal), v.PublishedBy.Role, v.MadeBy)
	names := map[string]string{}
	covered := map[string]int{"all": len(v.Machines)}
	for _, m := range v.Machines {
		names[m.Machine] = or(m.Name, m.Machine)
		covered[or(m.Role, "")]++
	}
	words := func(fragment string, number int, profile *string) string {
		if profile != nil {
			return sf("%s v%d (profile %s)", fragment, number, *profile)
		}
		return sf("%s v%d", fragment, number)
	}
	for _, p := range v.Places {
		var items []string
		for _, i := range p.Items {
			item := words(i.Fragment, i.RevisionNumber, i.Profile)
			if len(i.Machines) < covered[string(p.Place)] {
				var only []string
				for _, m := range i.Machines {
					only = append(only, names[m])
				}
				item = sf("%s (only %s)", item, strings.Join(only, ", "))
			}
			items = append(items, item)
		}
		label := map[string]string{"all": "All machines", "controlplane": "Control plane", "worker": "Workers"}[string(p.Place)]
		tf(w, "%s\t%s\n", label, cmp.Or(strings.Join(items, ", "), "nothing"))
	}
	for _, m := range v.Machines {
		var attached []string
		for _, i := range m.Attached {
			attached = append(attached, words(i.Fragment, i.RevisionNumber, i.Profile))
		}
		tf(w, "\nMachine %s\t%s\n", names[m.Machine], or(m.Role, "role not recorded"))
		tf(w, "  Of its own\t%s\n", cmp.Or(strings.Join(attached, ", "), "nothing"))
		switch string(m.OwnText) {
		case "read":
			tf(w, "  Own text\tyou may read it: %s\n", cx.Command("import-base document "+client.ShellWord(or(m.ImportBase, ""))))
		case "hidden":
			tf(w, "  Own text\ta warden hid the stored copy\n")
		default:
			tf(w, "  Own text\tyou may not read this machine's own text\n")
		}
	}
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

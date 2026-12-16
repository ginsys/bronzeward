package main

import (
	"fmt"
	"net/url"
	"strings"
	"text/tabwriter"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// deletionsRevision is the API revision that serves the reads of past deletions (persistence-api.md §3.6, ginsys/bronzeward#1419). Only the
// commands that need them check it; client.MinRevision stays where it is, so every other command still works against an older server.
const deletionsRevision = 36

// needsRevision refuses a server below the revision a command needs, before anything is sent.
func needsRevision(srv *apitypes.ServerBody, want int, what string) error {
	if srv != nil && srv.ApiRevision < want {
		return fmt.Errorf("the server serves API revision %d; %s needs revision %d or later; nothing was sent", srv.ApiRevision, what, want)
	}
	return nil
}

// deletedMachineName is a machine a deletion kept, by the name it kept: never by identifier.
func deletedMachineName(m apitypes.DeletedMachine) string {
	if m.Name == nil || *m.Name == "" {
		return "a machine with no name"
	}
	return sf("%s", *m.Name)
}

func recordsTotal(rs []apitypes.DeletedCount) int {
	total := 0
	for _, r := range rs {
		total += r.Count
	}
	return total
}

// clusterDeletions is cluster deletions (GET /cluster-deletions, any role): every deletion of a cluster, in the order the server recorded
// them. The table names the cluster by the name its deletion kept and prints no identifier of the cluster or its machines; -o json and -o yaml
// print the server's answer unchanged.
func (e *env) clusterDeletions(args []string) error {
	var l listing
	if _, err := e.paged("cluster deletions", args, 0, &l, nil); err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, srv *apitypes.ServerBody) error {
		if err := needsRevision(srv, deletionsRevision, "cluster deletions"); err != nil {
			return err
		}
		raw, items, next, err := l.read(c, "/cluster-deletions", url.Values{}, nil)
		if err != nil {
			return err
		}
		ds, err := decode[apitypes.ClusterDeletionBody](c, items...)
		if err != nil {
			return err
		}
		var by []string
		for _, d := range ds {
			by = append(by, d.By)
		}
		e.preload(c, by...)
		return e.emit(raw, func(w *tabwriter.Writer) {
			if len(ds) == 0 {
				fmt.Fprintln(w, "No cluster has been deleted.")
			} else {
				fmt.Fprintln(w, "DELETION\tNAME\tDELETED\tBY\tMACHINES\tRECORDS\tPLACES LEFT")
			}
			for _, d := range ds {
				names := make([]string, len(d.Machines))
				for i, m := range d.Machines {
					names[i] = deletedMachineName(m)
				}
				tf(w, "%s\t%s\t%s\t%s (%s)\t%s\t%d\t%d\n", d.Id, d.Name, when(d.At), e.who(d.By), d.Role, or(optional(strings.Join(names, ", ")), "-"), recordsTotal(d.Records), len(d.Left))
			}
			more(w, next)
		})
	})
}

// optional is s, or nil for an empty one.
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// deletionLines is what a person reads of one past deletion: what went with the cluster, who deleted it and when, and the places left.
// No identifier of the cluster or its machines is printed; the two places left name the cluster as the secret store keeps them.
func deletionLines(by string, x *apitypes.ClusterDeletionBody) []string {
	lines := []string{sf("Cluster %s was deleted, with %d records.", x.Name, recordsTotal(x.Records)),
		sf("Deletion %s, by %s (%s), %s.", x.Id, by, x.Role, when(x.At)),
		sf("Kubernetes endpoint %s.", x.Endpoint),
		sf("Machines (%d):", len(x.Machines))}
	for _, m := range x.Machines {
		lines = append(lines, "  "+deletedMachineName(m))
	}
	lines = append(lines, "Records, by kind:")
	lines = append(lines, recordLines(x.Records)...)
	return append(lines, leftLines(x.Left)...)
}

// clusterDeletion is cluster deletion <id> (GET /cluster-deletions/{id}, any role): one deletion, the record the 201 of cluster delete answered.
func (e *env) clusterDeletion(args []string) error {
	pos, err := e.parse("cluster deletion", args, 1, nil)
	if err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, srv *apitypes.ServerBody) error {
		if err := needsRevision(srv, deletionsRevision, "cluster deletion"); err != nil {
			return err
		}
		r, err := c.Get("/cluster-deletions/" + url.PathEscape(pos[0]))
		if err != nil {
			return err
		}
		v, err := decode[apitypes.ClusterDeletionBody](c, r.Body)
		if err != nil {
			return err
		}
		e.preload(c, v[0].By)
		return e.emit(r.Body, func(w *tabwriter.Writer) {
			for _, line := range deletionLines(e.who(v[0].By), &v[0]) {
				fmt.Fprintln(w, line)
			}
		})
	})
}

// goneSubjects keeps the words for the act subjects that no longer resolve, once, for the table output (ginsys/bronzeward#1419). A cluster or
// machine a deletion names is "<name> (deleted)"; any other subject whose title was not read is "a deleted record" where a deletion exists, because
// a record leaves only with its cluster. The deletions are read once, and only for a subject that needs them; a server that does not serve them,
// or none recorded, changes nothing, as with a title that was not read.
func (e *env) goneSubjects(c *client.Client, subjects []string) {
	if e.output != "table" {
		return
	}
	for _, s := range subjects {
		kind := kindOfID(s)
		if _, done := e.gone[s]; done || !(strings.HasPrefix(s, "cl_") || kind != "" && e.titleOf(kind, s) == "") {
			continue
		}
		items := e.pastDeletions(c)
		for i := range items {
			d := &items[i]
			words := ""
			switch {
			case d.Cluster == s:
				words = sf("%s (deleted)", d.Name)
			default:
				for _, m := range d.Machines {
					if m.Id == s && m.Name != nil && *m.Name != "" {
						words = sf("%s (deleted)", *m.Name)
					}
				}
			}
			if words != "" {
				e.goneSet(s, words)
				break
			}
		}
		if _, named := e.gone[s]; !named && len(items) > 0 && kind != "" {
			e.goneSet(s, "a deleted record")
		}
	}
}

func (e *env) goneSet(s, words string) {
	if e.gone == nil {
		e.gone = map[string]string{}
	}
	e.gone[s] = words
}

// pastDeletions is the first page of the deletions at the largest limit, read once in this run: a list of deleted clusters is small. A failed read is none.
func (e *env) pastDeletions(c *client.Client) []apitypes.ClusterDeletionBody {
	const path = "/cluster-deletions?limit=500"
	var got struct {
		Items []apitypes.ClusterDeletionBody `json:"items"`
	}
	if t := titleBody[struct {
		Items []apitypes.ClusterDeletionBody `json:"items"`
	}](e, c, path); t != nil {
		got = *t
	}
	return got.Items
}

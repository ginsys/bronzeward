package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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

// subjectPaths are the routes that read one record of each kind an act can name, by identifier prefix.
var subjectPaths = map[string]string{
	"cl": "clusters", "mch": "machines", "rel": "releases", "pln": "plans", "op": "operations", "drf": "drafts", "ing": "ingestions", "apr": "approvals",
}

// goneSubjects keeps the words for the act subjects that no longer resolve, once, for the table output (ginsys/bronzeward#1419). A cluster or
// machine a deletion names is "<name> (deleted)". Any other record whose read the server answered 404, and that has no title, is "a deleted record"
// where a deletion exists, because a record leaves only with its cluster; a read that failed for any other reason keeps the identifier's own
// words, as a title that was not read does. The deletions are read once, and only for a subject that needs them; a server that does not serve
// them, or none recorded, changes nothing.
func (e *env) goneSubjects(c *client.Client, subjects []string) {
	if e.output != "table" {
		return
	}
	for _, s := range subjects {
		prefix, _, _ := strings.Cut(s, "_")
		route, known := subjectPaths[prefix]
		if _, done := e.gone[s]; done || !known {
			continue
		}
		if kind := kindOfID(s); kind != "" && e.titleOf(kind, s) != "" {
			continue
		}
		items := e.pastDeletions(c)
		if len(items) == 0 {
			continue
		}
		if words := deletionWords(items, s); words != "" {
			e.goneSet(s, words)
		} else if prefix != "cl" && recordIsMissing(c, "/"+route+"/"+url.PathEscape(s)) {
			e.goneSet(s, "a deleted record")
		}
	}
}

// deletionWords is "<name> (deleted)" for the cluster or machine a deletion names, "" for any other identifier or a machine it kept no name for.
func deletionWords(items []apitypes.ClusterDeletionBody, id string) string {
	for i := range items {
		d := &items[i]
		if d.Cluster == id {
			return sf("%s (deleted)", d.Name)
		}
		for _, m := range d.Machines {
			if m.Id == id && m.Name != nil && *m.Name != "" {
				return sf("%s (deleted)", *m.Name)
			}
		}
	}
	return ""
}

// recordIsMissing is whether the server answers 404 for the record at path: any other answer, or none, is not a missing record.
func recordIsMissing(c *client.Client, path string) bool {
	var p *client.Problem
	_, err := c.GetOnce(path)
	return errors.As(err, &p) && p.Status == http.StatusNotFound
}

func (e *env) goneSet(s, words string) {
	if e.gone == nil {
		e.gone = map[string]string{}
	}
	e.gone[s] = words
}

// pastDeletions is every deletion, read once in this run: pages of the largest limit, followed to the last. A page that fails ends the read with
// what was read, so a failed read names fewer records and never a wrong one.
func (e *env) pastDeletions(c *client.Client) []apitypes.ClusterDeletionBody {
	const held = "cluster-deletions:all"
	if v, ok := e.bodies[held]; ok {
		t, _ := v.(*[]apitypes.ClusterDeletionBody)
		if t == nil {
			return nil
		}
		return *t
	}
	var all []apitypes.ClusterDeletionBody
	cursor := ""
	for page := 0; page < 20; page++ {
		path := "/cluster-deletions?limit=500"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		r, err := c.GetOnce(path)
		if err != nil {
			break
		}
		var got struct {
			Items []apitypes.ClusterDeletionBody `json:"items"`
			Next  string                         `json:"next"`
		}
		if json.Unmarshal(r.Body, &got) != nil {
			break
		}
		all = append(all, got.Items...)
		if cursor = got.Next; cursor == "" {
			break
		}
	}
	e.holdBody(held, &all)
	return all
}

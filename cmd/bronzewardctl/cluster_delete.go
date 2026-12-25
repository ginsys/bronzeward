package main

import (
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/url"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// What a deletion leaves, the work that refuses it and what it only names, as words (persistence-api.md
// §3.6). The server answers codes; the web console's words.ts holds the same words.
var deletionStays = map[string]string{
	"shared-library":               "the shared library, whole",
	"acts":                         "every act, unchanged: the identifiers an act names no longer resolve",
	"people-and-grants":            "people, stored grants and their ends",
	"other-idempotency-records":    "the idempotency records of other requests",
	"recovery-and-monitor-records": "recovery epochs and exits, and the dependency monitor's record",
}

var deletionRefusals = map[string]string{
	"publication": "a publication is queued or running",
	"ingestion":   "an ingestion is running or paused; abandon it first",
	"operation":   "an operation is committed, sending or verifying",
}

var deletionWarnings = map[string]string{
	"frozen-machine":       "a machine is frozen",
	"unresolved-operation": "an operation's outcome is unknown",
	"waiting-plan":         "a plan waits to be approved or run",
	"open-drift":           "a machine has open drift",
	"recovery-mode":        "the server is in recovery mode",
}

// deletionWord is the words of a code, or the code as received where this client does not know it.
func deletionWord(words map[string]string, code string) string {
	if w, ok := words[code]; ok {
		return w
	}
	return code
}

// deletionResources lists the work that refuses a deletion, or that it only names, one line each.
func deletionResources(words map[string]string, rs []apitypes.DeletionResource) []string {
	var out []string
	for _, r := range rs {
		line := "  " + deletionWord(words, string(r.Kind))
		if r.Id != nil && *r.Id != "" {
			line += ": " + *r.Id
		}
		if r.Machine != nil && *r.Machine != "" {
			line += " (machine " + *r.Machine + ")"
		}
		out = append(out, sf("%s", line))
	}
	return out
}

func recordLines(rs []apitypes.DeletedCount) []string {
	var out []string
	for _, r := range rs {
		out = append(out, sf("  %s\t%d", strings.ReplaceAll(r.Kind, "-", " "), r.Count))
	}
	return out
}

func machineLines(ms []apitypes.DeletedMachine) []string {
	var out []string
	for _, m := range ms {
		out = append(out, "  "+sf("%s", machineLabel(m.Id, m.Name)))
	}
	return out
}

// leftLines say which places in the secret store (the provider of §3.6) the deletion leaves and what that
// means. Bronzeward removes no provider object, so the operator does, with their own access to it.
func leftLines(left []string) []string {
	out := []string{"Left in the secret store for you to remove, data and metadata, with your own access to it:"}
	for _, p := range left {
		out = append(out, "  "+sf("%s", p))
	}
	return append(out, "Until you remove the stored signing key, it can still sign an administrator's certificate for that cluster; removing it",
		"removes Bronzeward's copy and does not make the cluster stop trusting that authority.")
}

// deletionPreviewLines is what the person reads before the question: what goes, what stays, what is
// left in the provider, what refuses the deletion now and what it only names.
func deletionPreviewLines(pv *apitypes.DeletionPreviewBody) []string {
	lines := []string{sf("Cluster %s (%s), endpoint %s, Talos cluster ID %s.", pv.Name, pv.Cluster, pv.Endpoint, pv.TalosClusterId),
		sf("Machines: %d. The machines keep running their configuration; Bronzeward changes nothing on them.", len(pv.Machines))}
	lines = append(lines, machineLines(pv.Machines)...)
	lines = append(lines, "Deleted with the cluster, by kind of record:")
	lines = append(lines, recordLines(pv.Records)...)
	lines = append(lines, "Stays:")
	for _, s := range pv.Stays {
		lines = append(lines, "  "+deletionWord(deletionStays, string(s)))
	}
	lines = append(lines, leftLines(pv.Left)...)
	if len(pv.Refusals) > 0 {
		lines = append(lines, "The server refuses the deletion while this work runs; it checks again when you answer y:")
		lines = append(lines, deletionResources(deletionRefusals, pv.Refusals)...)
	}
	if len(pv.Warnings) > 0 {
		lines = append(lines, "Named here, and not a reason to stop:")
		lines = append(lines, deletionResources(deletionWarnings, pv.Warnings)...)
	}
	return lines
}

// deletedLines is what the person reads after the deletion: the record and what is left to remove.
func deletedLines(by string, x *apitypes.ClusterDeletionBody) []string {
	total := 0
	for _, r := range x.Records {
		total += r.Count
	}
	lines := []string{sf("Cluster %s (%s) deleted, with %d records.", x.Name, x.Cluster, total),
		sf("Deletion record %s, by %s (%s), %s.", x.Id, by, x.Role, when(x.At))}
	lines = append(lines, leftLines(x.Left)...)
	return append(lines, "The same Talos cluster can be connected again, as new records.")
}

// clusterDelete is cluster delete <cluster> (persistence-api.md §3.6: GET /clusters/{id}/deletion and
// POST /clusters/{id}/deletions, admin, human only). It shows what the preview answers and sends the
// deletion only on a y: nobody types a name or a reason, and there is no --yes. <cluster> is an
// identifier or the name of one cluster. A repeat (--idempotency-key, --expect-epoch,
// --expect-principal as an outcome-unknown block printed them) takes the identifier: the cluster may
// be gone, and the server then answers the record it stored.
func (e *env) clusterDelete(args []string) (err error) {
	var rf repeatFlags
	pos, err := e.parse("cluster delete", args, 1, func(fs *flag.FlagSet) { rf.flags(fs) })
	if err != nil {
		return err
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	if err := repeatByClusterID(pos[0], rp); err != nil {
		return err
	}
	if e.noInput {
		return notConfirmed{errors.New("cluster delete asks for your y, which --no-input forbids; nothing was sent")}
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	cluster := pos[0]
	var looked epochBind // the lookup of the cluster, which a first send is bound to
	if rp == nil {
		cl, at, err := clusterByRef(c, pos[0])
		if err != nil {
			return err
		}
		cluster, looked = cl.Id, at
		e.typed.place(cluster)
	}
	path := "/clusters/" + url.PathEscape(cluster)
	w := &client.Write{Method: http.MethodPost, Path: path + "/deletions", Repeat: rp, HumanOnly: true, Check: "cluster list",
		Read: func(c *client.Client) (string, error) {
			return find(c, "/clusters", "cluster "+cluster, func(x apitypes.ClusterBody) string {
				return map[bool]string{true: "the cluster " + x.Id + " (" + x.Name + ")"}[x.Id == cluster]
			})
		}}
	ask := func(c *client.Client) error {
		if err := serverRead(c); err != nil {
			return err
		}
		var pv apitypes.DeletionPreviewBody
		err := getJSON(c, path+"/deletion", &pv)
		var p *client.Problem
		if rp != nil && errors.As(err, &p) && p.Code() == "not-found" {
			// The preview cannot be read: the cluster may be deleted already, where the repeat is answered with the record the server
			// stored. A 404 is no proof of that (an older server answers one for a route it lacks), so the repeat asks as a first send does.
			if err := e.showAsked([]string{sf("Cluster %s cannot be read: it may be deleted already. A repeat of a deletion that happened answers the record the server stored.", cluster)}); err != nil {
				return err
			}
			w.ReadsFrom(c)
			return e.confirmWrite(c, w, sf("Repeat the deletion of cluster %s?", cluster))
		}
		if err != nil {
			return err
		}
		if err := e.showAsked(deletionPreviewLines(&pv)); err != nil {
			return err
		}
		if rp == nil {
			// Not the preview's read: a cluster found before an epoch change is not deleted after it.
			w.ReadsAt(looked.epoch, looked.moves)
		} else {
			w.ReadsFrom(c)
		}
		return e.confirmWrite(c, w, sf("Delete cluster %s and its records?", pv.Name))
	}
	return e.writeWith(c, ask, w, func(c *client.Client, r *client.Response) ([]string, error) {
		var x apitypes.ClusterDeletionBody
		if err := json.Unmarshal(r.Body, &x); err != nil || e.output != "table" {
			return nil, err
		}
		return deletedLines(e.newRuleNames(c, c.GetOnce).person(x.By), &x), nil
	})
}

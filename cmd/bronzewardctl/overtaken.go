package main

import (
	"encoding/json"
	"net/url"
	"slices"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// What `draft show` adds to the line of an open draft's entry that another publication overtook
// (ginsys/bronzeward#1355), in the web console's words.
// maxAdoptionPages bounds the pages read for one entry's adoption.
const maxAdoptionPages = 50

const (
	changedByAnother = "; changed by another publication"
	sinceNotRead     = "; whether another publication changed it was not read"
	notFollowedSince = "; this cluster does not follow it now, and publishing is refused if that changed since the draft took it"
)

// overtakenEntries is the note of each entry of an open draft, by its place among the entries. The comparison is the one
// publication makes (internal/api/publish.go checkInputs). moves is c.EpochMoves() as the draft's read left it: after a
// change of epoch a counter read now says nothing about the draft read before it (§8.5).
func overtakenEntries(c *client.Client, d *apitypes.DraftBody, moves int) map[int]string {
	notes := map[int]string{}
	for i, item := range d.Entries {
		x, err := item.AsSourceEntry()
		// An imported configuration is never compared, so it never says anything of publication either.
		if err != nil || x.Kind == "import-base" {
			continue
		}
		// After a change of epoch nothing read says anything of this draft: the rest is not read at all.
		if c.EpochMoves() != moves {
			notes[i] = sinceNotRead
			continue
		}
		if x.Kind == adoptionEntryKind {
			if a, err := item.AsAdoptionEntry(); err == nil {
				notes[i] = overtaken(c, moves, d.Cluster, "/"+string(a.Of)+"s/", a.Head, false, nil, true, a.Base)
			}
			continue
		}
		// A shared edit also moves the cluster's adoption, from the counter it was written from.
		notes[i] = overtaken(c, moves, d.Cluster, "/"+string(x.Kind)+"s/", x.Head, true, x.Base, x.Scope != nil && x.Revision != nil, x.AdoptionBase)
	}
	// The read comes first: it too can show another epoch.
	if still := stillAsRead(c, d); !still || c.EpochMoves() != moves {
		for i := range notes {
			notes[i] = sinceNotRead
		}
	}
	return notes
}

// stillAsRead reads the draft again, after the counters: its own publication, or a write to it, moves what was read for
// the notes and leaves d out of date, so only a draft still open at the revision read vouches for them
// (ginsys/bronzeward#1432). A read that fails vouches for nothing.
func stillAsRead(c *client.Client, d *apitypes.DraftBody) bool {
	r, err := c.Get("/drafts/" + url.PathEscape(d.Id))
	if err != nil {
		return false
	}
	now, err := decode[apitypes.DraftBody](c, r.Body)
	return err == nil && now[0].State == "open" && now[0].Revision == d.Revision
}

// overtaken compares one entry's bases with its head, where checkHead says it has one over it, and with the cluster's
// adoption of the name, where checkAdoption says it moves that. A name with no head has nothing to have moved.
func overtaken(c *client.Client, moves int, cluster, prefix string, head *string, checkHead bool, base *int, checkAdoption bool, adoptionBase *int) string {
	if head == nil {
		return ""
	}
	path, note := prefix+url.PathEscape(*head), ""
	if checkHead {
		if now, err := headCounter(c, path); err != nil {
			note = sinceNotRead
		} else if base == nil || *base != now {
			return changedByAnother
		}
	}
	if !checkAdoption {
		return note
	}
	// Page by page, no further than the cluster's row, each request counted. A refused cursor is not read again from the
	// first page, as a list read would: nothing read after it, or after a change of epoch, says anything of the draft.
	for cursor, pages := "", 0; ; pages++ {
		if pages == maxAdoptionPages {
			return sinceNotRead
		}
		q := path + "/adoptions"
		if cursor != "" {
			q += "?cursor=" + url.QueryEscape(cursor)
		}
		r, err := c.Get(q)
		if err != nil || c.EpochMoves() != moves {
			return sinceNotRead
		}
		var page struct {
			Items []json.RawMessage `json:"items"`
			Next  string            `json:"next"`
		}
		if json.Unmarshal(r.Body, &page) != nil {
			return sinceNotRead
		}
		rows, err := decode[apitypes.ClusterAdoptionBody](c, page.Items...)
		if err != nil {
			return sinceNotRead
		}
		if i := slices.IndexFunc(rows, func(r apitypes.ClusterAdoptionBody) bool { return r.Cluster == cluster && r.Via == nil }); i >= 0 {
			if now := rows[i].AdoptionRevision; now == nil || adoptionBase == nil || *now != *adoptionBase {
				return changedByAnother
			}
			return note
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	// The list leaves out a name the cluster stopped following while the server keeps its counter.
	if note != "" {
		return note
	}
	return notFollowedSince
}

func headCounter(c *client.Client, path string) (int, error) {
	r, err := c.Get(path)
	if err != nil {
		return 0, err
	}
	heads, err := decode[struct {
		HeadRevision *int `json:"headRevision"`
	}](c, r.Body)
	if err != nil {
		return 0, err
	}
	if heads[0].HeadRevision == nil {
		return 0, ef("%s: the answer names no head revision", c.Context.Where())
	}
	return *heads[0].HeadRevision, nil
}

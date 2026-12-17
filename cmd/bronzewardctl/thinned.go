package main

import (
	"net/url"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// What `draft show` adds to the line of an open draft's import base entry that is a thinned revision whose parent is no longer the one
// the machine has applied (persistence-api.md §3.2.2, "Publication"): a publication of the draft would be refused, and the web console
// says the same before publishing. No identifier goes in the note.
const (
	thinnedMovedNote   = "; " + client.ThinnedMoved + "; write the thinning again before publishing"
	thinnedNotReadNote = "; whether it was thinned from the applied configuration was not read"
)

// thinnedEntries is the note of each such entry, by its place among the entries. An entry whose revision was written by an import has
// no parent and gets none; the summary of a caller who may not read the parent's document has no parent member, and a revision that
// cannot be read at all gives no answer: such a caller gets none either.
func thinnedEntries(c *client.Client, d *apitypes.DraftBody) map[int]string {
	notes := map[int]string{}
	for i, item := range d.Entries {
		x, err := item.AsSourceEntry()
		if err != nil || x.Kind != "import-base" || x.Machine == nil || x.Revision == nil {
			continue
		}
		var b apitypes.ImportBaseSummary
		// A revision the caller may not read says nothing: an ordinary entry would then carry a note on every draft, which tells a person
		// nothing about a thinning. The note is for an entry known to be thinned whose machine cannot be compared.
		if err := getJSON(c, "/import-base-revisions/"+url.PathEscape(*x.Revision), &b); err != nil {
			continue
		}
		if b.Parent == nil {
			continue
		}
		var m apitypes.MachineBody
		if err := getJSON(c, "/machines/"+url.PathEscape(*x.Machine), &m); err != nil {
			notes[i] = thinnedNotReadNote
			continue
		}
		if m.Applied == nil || m.Applied.ImportBase == nil || *m.Applied.ImportBase != *b.Parent {
			notes[i] = thinnedMovedNote
		}
	}
	return notes
}

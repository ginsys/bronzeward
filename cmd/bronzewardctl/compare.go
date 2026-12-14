package main

import (
	"flag"
	"fmt"
	"net/url"
	"strings"
	"text/tabwriter"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// compareRevision is the API revision that serves the equivalence check (persistence-api.md §3.2.3).
// The CLI's minimum stays below it: only this command needs it.
const compareRevision = 34

// sameIsAboutTexts is the sentence every client prints beside a verdict (persistence-api.md §3.2.3:
// "A client states it beside the verdict").
const sameIsAboutTexts = "Same means the two configuration texts compose alike. It says nothing about what the machine receives or runs."

// releaseCompare asks whether a release composes the same configuration as the one applied to a
// machine (POST /releases/{id}/machines/{m}/equivalence-checks): a POST that only reads, which stores
// nothing and records no act, so it takes no repeat flags. -o json and yaml print the answer
// unchanged.
func (e *env) releaseCompare(args []string) error {
	var cluster string
	pos, err := e.parse("release compare", args, 2, func(fs *flag.FlagSet) { fs.StringVar(&cluster, "cluster", "", "") })
	if err != nil {
		return err
	}
	at := machinePath(pos[1], cluster, "/equivalence-checks")
	return e.session(func(c *client.Client, _ *client.Response, srv *apitypes.ServerBody) error {
		if srv != nil && srv.ApiRevision < compareRevision {
			return fmt.Errorf("the server serves API revision %d; release compare needs revision %d or later; nothing was sent", srv.ApiRevision, compareRevision)
		}
		path, err := at(c)
		if err != nil {
			return err
		}
		// at gives /machines/<id>/equivalence-checks; the route is under the release.
		r, err := c.PostRead("/releases/" + url.PathEscape(pos[0]) + path)
		if err != nil {
			return err
		}
		v, err := decode[apitypes.EquivalenceBody](c, r.Body)
		if err != nil {
			return err
		}
		b := &v[0]
		e.titleRef(c, "release", b.Release)
		return e.emit(r.Body, func(w *tabwriter.Writer) { e.printComparison(w, b) })
	})
}

// printComparison prints a verdict in words, never a code alone, the differences by document and
// place, and the sentence that says what the verdict is about. No identifier of the applied release
// is printed: the person reads "the applied configuration".
func (e *env) printComparison(w *tabwriter.Writer, b *apitypes.EquivalenceBody) {
	fmt.Fprintf(w, "Release %s, machine %s\n", pr(e.ref("release", b.Release)), pr(e.ref("machine", b.Machine)))
	switch b.Verdict {
	case apitypes.EquivalenceBodyVerdictSame:
		fmt.Fprintln(w, "Same as the applied configuration.")
	case apitypes.EquivalenceBodyVerdictNotSame:
		fmt.Fprintln(w, "Not the same as the applied configuration. They differ at:")
	default:
		fmt.Fprintln(w, "Cannot tell whether it is the same as the applied configuration: "+reasonWords(b.Reason))
	}
	if b.Differences != nil && len(*b.Differences) > 0 {
		if b.Verdict == apitypes.EquivalenceBodyVerdictCannotDecide {
			fmt.Fprintln(w, "Places that differ (some hold a secret, whose value the check never reads):")
		}
		fmt.Fprintln(w, "DOCUMENT\tPLACE")
		for _, d := range *b.Differences {
			fmt.Fprintf(w, "%s\t%s\n", pr(documentWords(d)), pr(placeWords(d.Path)))
		}
	}
	fmt.Fprintln(w, sameIsAboutTexts)
}

// documentWords names a document by what it is: the v1alpha1 document has neither kind nor name.
func documentWords(d apitypes.DifferenceBody) string {
	switch {
	case d.Kind == "" && d.Name == "":
		return "the machine configuration document"
	case d.Name == "":
		return d.Kind
	}
	return d.Kind + " " + d.Name
}

// placeWords is the JSON Pointer of a difference as a person reads it; "" is the whole document.
func placeWords(path string) string {
	if path == "" {
		return "the whole document"
	}
	tokens := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i, t := range tokens {
		tokens[i] = strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~") // RFC 6901: ~1 first, then ~0
	}
	return strings.Join(tokens, " > ")
}

// reasonWords says why the check could not decide, in words.
func reasonWords(r *apitypes.EquivalenceBodyReason) string {
	if r == nil {
		return "no reason was given."
	}
	switch *r {
	case apitypes.EquivalenceBodyReasonNoApplied:
		return "nothing has been applied to this machine yet."
	case apitypes.EquivalenceBodyReasonImportBase:
		return "the release was built on another imported configuration than the applied one."
	case apitypes.EquivalenceBodyReasonRenderer:
		return "a release records a Talos machinery version or contract that this server does not compose."
	case apitypes.EquivalenceBodyReasonUnsupportedReference:
		return "a secret stands where the check cannot stand in for it, or where a patch could reach it."
	case apitypes.EquivalenceBodyReasonNotComposed:
		return "a configuration does not compose from its texts alone, the two cannot be compared, or the check ran out of time."
	case apitypes.EquivalenceBodyReasonKeyDiffers:
		return "the two configurations differ where a secret stands, and the check never reads its value."
	}
	return "the server gave a reason this bronzewardctl does not know: " + client.Printable(string(*r)) + "."
}

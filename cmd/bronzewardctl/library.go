package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/tabwriter"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// The reads of the shared library (persistence-api.md §3.1.3): list, show by name and uses. A record
// of the library has no cluster. A fragment's and a profile's head are read into one type:
// a profile's has no layer and no contract.

func libraryList(c *client.Client, k sharedKind) ([]apitypes.FragmentBody, []json.RawMessage, error) {
	items, err := c.List("/" + k.plural)
	if err != nil {
		return nil, nil, err
	}
	all, err := decode[apitypes.FragmentBody](c, items...)
	return all, items, err
}

// libraryNamed is the library's head of a name. Where there is none it says what the person can do:
// a cluster's own record of that name is read by its identifier.
func libraryNamed(c *client.Client, k sharedKind, name string) (*apitypes.FragmentBody, json.RawMessage, error) {
	all, items, err := libraryList(c, k)
	if err != nil {
		return nil, nil, err
	}
	var own []apitypes.FragmentBody
	for i := range all {
		if all[i].Name != name {
			continue
		}
		if all[i].Cluster == nil {
			return &all[i], items[i], nil
		}
		own = append(own, all[i])
	}
	if len(own) == 0 {
		return nil, nil, ef("there is no shared %s %s; %s lists the library, and %s save makes one (%s)", k.name, client.ShellWord(name), c.Context.Command(k.name+" list"), k.name, c.Context.Command("help "+k.name+" save"))
	}
	names, _ := clusterNames(c)
	reads := make([]string, len(own))
	for i, h := range own {
		reads[i] = sf("%s (cluster %s)", c.Context.Command(k.name+" show "+client.ShellWord(h.Id)), named(names, *h.Cluster))
	}
	return nil, nil, errors.New(sf("there is no shared %s %s; a cluster has its own, read it with: %s", k.name, client.ShellWord(name), strings.Join(reads, " or ")))
}

// libraryListCmd lists the library's names. The server has no filter for them, so it reads every page.
func (e *env) libraryListCmd(k sharedKind, args []string) error {
	if _, err := e.parse(k.name+" list", args, 0, nil); err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, s *apitypes.ServerBody) error {
		all, items, err := libraryList(c, k)
		if err != nil {
			return err
		}
		var shared []apitypes.FragmentBody
		raws := []json.RawMessage{}
		for i := range all {
			if all[i].Cluster == nil {
				shared, raws = append(shared, all[i]), append(raws, items[i])
			}
		}
		raw, err := json.Marshal(map[string]any{"items": raws})
		if err != nil {
			return err
		}
		return e.emit(raw, func(w *tabwriter.Writer) {
			switch {
			case len(shared) == 0:
				emptyLibrary(w, c.Context, k, s.ApiRevision)
			case k == fragmentKind:
				fmt.Fprintln(w, "NAME\tREVISION\tTALOS")
			default:
				fmt.Fprintln(w, "NAME\tREVISION")
			}
			for _, h := range shared {
				switch {
				case h.Revision == nil:
					tf(w, "%s\t-\ttaken out of the library\n", h.Name)
				case k == fragmentKind:
					tf(w, "%s\t%s\t%s\n", h.Name, orInt(h.RevisionNumber, "-"), or(h.Contract, "-"))
				default:
					tf(w, "%s\t%s\n", h.Name, orInt(h.RevisionNumber, "-"))
				}
			}
			tf(w, "A cluster's own %s are not listed.\n", k.plural)
		})
	})
}

func emptyLibrary(w io.Writer, x *client.Context, k sharedKind, revision int) {
	if k == fragmentKind {
		fmt.Fprintln(w, "Nothing here yet. A fragment is a piece of Talos configuration about one subject.")
	} else {
		fmt.Fprintln(w, "Nothing here yet. A profile is a set of library fragments under one name; where the library holds none, make a fragment first.")
	}
	switch {
	case revision < k.saveRevision():
		tf(w, "Making one needs a server at API revision %d or later.\n", k.saveRevision())
	case k == fragmentKind:
		tf(w, "Make one, on Linux, with: %s\n", x.Command("fragment save <name> --file <path> --contract <vX.Y>"))
	default:
		tf(w, "Make a profile with: %s\n", x.Command("profile save <name> --fragments <name>[,...]"))
	}
}

// libraryShow prints the current revision of a library name: a fragment's text, or a profile's pins.
func (e *env) libraryShow(k sharedKind, name string, document bool) error {
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		h, item, err := libraryNamed(c, k, name)
		if err != nil {
			return err
		}
		if h.Revision == nil {
			if document {
				return ef("shared %s %s is taken out of the library, so it has no text", k.name, client.ShellWord(name))
			}
			return e.emit(item, func(w *tabwriter.Writer) {
				tf(w, "%s %s\t%s\n", title(k), h.Name, sharedLibrary)
				fmt.Fprintln(w, "Taken out of the library: it has no revision now.")
				tf(w, "History: %s\n", c.Context.Command(k.name+" history "+h.Id))
			})
		}
		r, err := c.Get("/" + k.name + "-revisions/" + url.PathEscape(*h.Revision))
		if err != nil {
			return err
		}
		if k == profileKind {
			return e.libraryShowProfile(c, h, r.Body)
		}
		revs, err := decode[apitypes.FragmentRevisionBody](c, r.Body)
		if err != nil {
			return err
		}
		rev := revs[0]
		if document {
			return e.writeDocument(&rev)
		}
		return e.emit(r.Body, func(w *tabwriter.Writer) {
			tf(w, "Fragment %s, layer %s, made for Talos %s\t%s\n", h.Name, h.Layer, or(h.Contract, "-"), sharedLibrary)
			tf(w, "Revision %s: give %s as --base to fragment save when you change this text\n", numbered(rev.Id, &rev.Number), rev.Id)
			tf(w, "History: %s\n", c.Context.Command("fragment history "+h.Id))
			fmt.Fprintln(w, "Text:")
			lines(w, "  ", rev.Document)
		})
	})
}

func title(k sharedKind) string { return strings.ToUpper(k.name[:1]) + k.name[1:] }

// writeDocument writes a revision's text as it is, for a file to edit. A text that a terminal would
// act on is not written: -o json gives it escaped.
func (e *env) writeDocument(r *apitypes.FragmentRevisionBody) error {
	for _, l := range strings.Split(r.Document, "\n") {
		if plain := strings.ReplaceAll(l, "\t", ""); client.Printable(plain) != plain {
			return ef("the text of %s holds a control character, so it is not written as it is; read it with -o json", r.Id)
		}
	}
	// The text was checked, so it goes past the table's guard, which writes a tab as \x09.
	if _, err := io.WriteString(e.out.(tableGuard).raw, r.Document); err != nil {
		return outputFailed{err}
	}
	return tf(e.err, "%s revision %d: give %s as --base to fragment save when you change this text.\n", r.Name, r.Number, r.Id)
}

func (e *env) libraryShowProfile(c *client.Client, h *apitypes.FragmentBody, raw []byte) error {
	revs, err := decode[apitypes.ProfileRevisionBody](c, raw)
	if err != nil {
		return err
	}
	rev := revs[0]
	var pins []apitypes.FragmentRevisionBody
	now := map[string]string{}
	if e.output == "table" {
		for _, id := range rev.Fragments {
			var p apitypes.FragmentRevisionBody
			if err := getJSON(c, "/fragment-revisions/"+url.PathEscape(id), &p); err != nil {
				return err
			}
			pins = append(pins, p)
		}
		all, _, err := libraryList(c, fragmentKind)
		if err != nil {
			return err
		}
		for _, f := range all {
			if f.Cluster == nil && f.Revision != nil {
				now[f.Name] = "revision " + orInt(f.RevisionNumber, "-")
			}
		}
	}
	return e.emit(raw, func(w *tabwriter.Writer) {
		tf(w, "Profile %s\t%s\n", h.Name, sharedLibrary)
		tf(w, "Revision %s: give %s as --base to profile save when you change it\n", numbered(rev.Id, &rev.Number), rev.Id)
		tf(w, "History: %s\n", c.Context.Command("profile history "+h.Id))
		fmt.Fprintln(w, "FRAGMENT\tPINNED\tLIBRARY NOW")
		for _, p := range pins {
			current := now[p.Name]
			if current == "" {
				current = "taken out"
			}
			tf(w, "%s\t%s\t%s\n", p.Name, numberWords(p.Id, &p.Number), current)
		}
	})
}

// numberWords says a revision by its number, with the identifier beside it.
func numberWords(id string, n *int) string {
	if n == nil || *n < 1 {
		return id
	}
	return fmt.Sprintf("revision %d (%s)", *n, id)
}

// libraryUses lists where a library name is used: for a fragment the profiles whose current revision
// holds it, and for both kinds the clusters (GET /{kind}/{id}/adoptions). --behind keeps what is not
// on the current revision.
func (e *env) libraryUses(k sharedKind, args []string) error {
	var l listing
	var behind bool
	pos, err := e.paged(k.name+" uses", args, 1, &l, func(fs *flag.FlagSet) { fs.BoolVar(&behind, "behind", false, "") })
	if err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		h, _, err := libraryNamed(c, k, pos[0])
		if err != nil {
			return err
		}
		path := "/" + k.plural + "/" + url.PathEscape(h.Id)
		// holders is nil where the server lists none: a profile, or a server below revision 61.
		var holders []apitypes.HeldByBody
		var rawHolders []json.RawMessage
		if k == fragmentKind {
			r, err := c.Get(path)
			if err != nil {
				return err
			}
			var item struct {
				apitypes.FragmentBody
				HeldBy []json.RawMessage `json:"heldBy"`
			}
			if err := json.Unmarshal(r.Body, &item); err != nil {
				return ef("GET /api/v1%s cannot be read: %w", path, err)
			}
			h = &item.FragmentBody
			all, err := decode[apitypes.HeldByBody](c, item.HeldBy...)
			if err != nil {
				return err
			}
			if item.HeldBy != nil {
				holders, rawHolders = []apitypes.HeldByBody{}, []json.RawMessage{}
			}
			for i, x := range all {
				if !behind || x.FragmentRevision != or(h.Revision, "") {
					holders, rawHolders = append(holders, x), append(rawHolders, item.HeldBy[i])
				}
			}
		}
		q := url.Values{}
		if behind {
			q.Set("behind", "true")
		}
		_, items, next, err := l.read(c, path+"/adoptions", q, nil)
		if err != nil {
			return err
		}
		rows, err := decode[apitypes.ClusterAdoptionBody](c, items...)
		if err != nil {
			return err
		}
		doc := map[string]any{"items": append([]json.RawMessage{}, items...)}
		if next != "" {
			doc["next"] = next
		}
		if rawHolders != nil {
			doc["heldBy"] = rawHolders
		}
		raw, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		var names map[string]string
		var nums map[string]*int
		if e.output == "table" {
			names, _ = clusterNames(c)
			ids := []string{}
			for _, a := range rows {
				ids = append(ids, a.Revision)
			}
			nums = e.revisionNumbers(c, ids...)
			if h.Revision != nil {
				nums[*h.Revision] = h.RevisionNumber
			}
		}
		return e.emit(raw, func(w *tabwriter.Writer) {
			if h.Revision == nil {
				tf(w, "Library %s %s, taken out of the library.\n", k.name, h.Name)
				fmt.Fprintln(w, "What holds or uses it keeps its revision.")
			} else {
				tf(w, "Library %s %s, %s.\n", k.name, h.Name, numberWords(*h.Revision, h.RevisionNumber))
			}
			if k == fragmentKind {
				switch {
				case holders == nil:
					fmt.Fprintln(w, "This server does not list the profiles that hold it (needs API revision 61).")
				case len(holders) == 0 && behind:
					fmt.Fprintln(w, "No profile holds an older revision.")
				case len(holders) == 0:
					fmt.Fprintln(w, "No profile holds it.")
				default:
					fmt.Fprintln(w, "Profiles holding it:\nPROFILE\tOF\tHOLDS")
				}
				for _, x := range holders {
					of := "library"
					if x.Cluster != nil {
						of = "cluster " + named(names, *x.Cluster)
					}
					tf(w, "%s\t%s\t%s\n", x.Name, of, numberWords(x.FragmentRevision, &x.Number))
				}
			}
			switch {
			case len(rows) == 0 && (next != "" || l.cursor != ""):
				fmt.Fprintln(w, "No cluster on this page.")
			case len(rows) == 0 && behind:
				fmt.Fprintln(w, "No cluster you may see is behind.")
			case len(rows) == 0:
				fmt.Fprintln(w, "No cluster you may see uses it.")
			default:
				fmt.Fprintln(w, "Clusters using it:\nCLUSTER\tADOPTED\tHEAD\tRELEASE\tMACHINES\tVIA")
			}
			for _, a := range rows {
				tf(w, "%s\t%s\t%s\t%s\t%d\t%s\n", named(names, a.Cluster), numbered(a.Revision, nums[a.Revision]),
					revisionOf(h.Revision, nums[or(h.Revision, "")], "removed"), or(a.Release, "-"), len(a.Machines), or(a.Via, "-"))
			}
			more(w, next)
			if k == fragmentKind {
				fmt.Fprintln(w, "Cluster profiles and clusters are those you may see.")
			} else {
				fmt.Fprintln(w, "Clusters are those you may see.")
			}
		})
	})
}

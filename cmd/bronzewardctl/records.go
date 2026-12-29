package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// These reads of operator-experience.md §4: the machine timeline and observations, source heads
// and revisions, drafts, releases, plans, operations and acts. A show prints one API
// resource; a list reads one page, or with --all every page, as listing does.

// show prints the resource at path; table gets it decoded.
func show[T any](e *env, path string, table func(*tabwriter.Writer, *T)) error {
	return showThen(e, path, nil, table)
}

// showThen is show, running then (when not nil) on the decoded answer before it prints it; an
// error from then prints nothing.
func showThen[T any](e *env, path string, then func(*client.Client, *client.Response, *T) error, table func(*tabwriter.Writer, *T)) error {
	return showThenAt(e, func(*client.Client) (string, error) { return path, nil }, then, table)
}

// showThenAt is showThen for a path that holds a machine given by name: at runs on the session's client.
func showThenAt[T any](e *env, at func(*client.Client) (string, error), then func(*client.Client, *client.Response, *T) error, table func(*tabwriter.Writer, *T)) error {
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		path, err := at(c)
		if err != nil {
			return err
		}
		r, err := c.Get(path)
		if err != nil {
			return err
		}
		v, err := decode[T](c, r.Body)
		if err != nil {
			return err
		}
		if then != nil {
			if err := then(c, r, &v[0]); err != nil {
				return err
			}
		}
		return e.emit(r.Body, func(w *tabwriter.Writer) { table(w, &v[0]) })
	})
}

// list prints the items at path with q, read as l asks, that keep accepts (nil keeps all): under
// header one row each, the next page's cursor, then foot. An empty page that is not the whole list
// (one with a next cursor, or one reached by a cursor) says so. A filter the API does not serve (G9)
// applies to the items read; -o then prints the items kept, with the page's next cursor.
func list[T any](e *env, l listing, path string, q url.Values, keep func(*T) bool, header, foot string, row func(*tabwriter.Writer, *T)) error {
	return listWho(e, l, path, q, keep, nil, header, foot, row)
}

// listWho is list for rows that print principals: who gives the principal identifiers of an item
// kept, and the table prints them as e.who gives them, every one asked in one set of reads before
// the first row (names.go).
func listWho[T any](e *env, l listing, path string, q url.Values, keep func(*T) bool, who func(*T) []string, header, foot string, row func(*tabwriter.Writer, *T)) error {
	return listWith(e, l, path, q, keep, who, nil, header, foot, row)
}

// listWith is listWho that also runs pre on the items kept, with the client, before the first row: the
// reads a table's titles take (titles.go).
func listWith[T any](e *env, l listing, path string, q url.Values, keep func(*T) bool, who func(*T) []string, pre func(*client.Client, []T), header, foot string, row func(*tabwriter.Writer, *T)) error {
	return listResolved(e, l, func(*client.Client) (string, url.Values, error) { return path, q, nil }, keep, who, pre, header, foot, row)
}

// listResolved is listWith for a list whose path or filter holds a machine given by name: at runs on the session's
// client, which also reads the machine list for the name (machineAt, machineFilter).
func listResolved[T any](e *env, l listing, at func(*client.Client) (string, url.Values, error), keep func(*T) bool, who func(*T) []string, pre func(*client.Client, []T), header, foot string, row func(*tabwriter.Writer, *T)) error {
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		path, q, err := at(c)
		if err != nil {
			return err
		}
		raw, items, next, err := l.read(c, path, q, nil)
		if err != nil {
			return err
		}
		vs, err := decode[T](c, items...)
		if err != nil {
			return err
		}
		if keep != nil {
			kept, keptRaw := vs[:0], []json.RawMessage{}
			for i := range vs {
				if keep(&vs[i]) {
					kept, keptRaw = append(kept, vs[i]), append(keptRaw, items[i])
				}
			}
			doc := map[string]any{"items": keptRaw}
			if next != "" {
				doc["next"] = next
			}
			if raw, err = json.Marshal(doc); err != nil {
				return err
			}
			vs = kept
		}
		if who != nil {
			var ids []string
			for i := range vs {
				ids = append(ids, who(&vs[i])...)
			}
			e.preload(c, ids...)
		}
		if pre != nil {
			pre(c, vs)
		}
		return e.emit(raw, func(w *tabwriter.Writer) {
			switch {
			case len(vs) == 0 && (next != "" || l.cursor != ""):
				fmt.Fprintln(w, "None on this page.")
			case len(vs) == 0:
				fmt.Fprintln(w, "None found.")
			default:
				fmt.Fprintln(w, header)
			}
			for i := range vs {
				row(w, &vs[i])
			}
			more(w, next)
			if foot != "" {
				fmt.Fprintln(w, foot)
			}
		})
	})
}

// verb parses the global flags before a noun's verb and returns the verb, one of verbs, and the
// arguments after it.
func (e *env) verb(noun string, args []string, verbs ...string) (string, []string, error) {
	pos, err := e.parse(noun, args, -1, nil)
	if err != nil {
		return "", nil, err
	}
	if len(pos) == 0 || !slices.Contains(verbs, pos[0]) {
		return "", nil, usageError{fmt.Errorf("%s needs %s", noun, strings.Join(verbs, " or "))}
	}
	return pos[0], pos[1:], nil
}

// filters declares one string flag per name, for parse.
func filters(into map[string]*string) func(*flag.FlagSet) {
	return func(fs *flag.FlagSet) {
		for name, p := range into {
			fs.StringVar(p, name, "", "")
		}
	}
}

// values are the non-empty filters, as a query.
func values(into map[string]*string) url.Values {
	q := url.Values{}
	for name, p := range into {
		if *p != "" {
			q.Set(name, *p)
		}
	}
	return q
}

func when(t time.Time) string { return t.Format("2006-01-02 15:04:05 MST") }

func or(s *string, none string) string {
	if s == nil {
		return none
	}
	return *s
}

func orInt(n *int, none string) string {
	if n == nil {
		return none
	}
	return fmt.Sprint(*n)
}

// secs is a number of seconds, or "-".
func secs(n *int) string {
	if n == nil {
		return "-"
	}
	return fmt.Sprintf("%ds", *n)
}

// lines splits a document or a diff on its own line feeds and escapes each line, the tab and the
// carriage return included (client-contracts.md §6 item 8). Its line feeds are its lines, so they
// are the one line feed that is not escaped.
func lines(w *tabwriter.Writer, indent, text string) {
	for _, l := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		fmt.Fprintln(w, indent+client.Printable(l))
	}
}

func compact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// machineObservations reads a machine's observations.
func (e *env) machineObservations(args []string) error {
	var l listing
	var cluster string
	pos, err := e.paged("machine observations", args, 1, &l, func(fs *flag.FlagSet) { fs.StringVar(&cluster, "cluster", "", "") })
	if err != nil {
		return err
	}
	at := machinePath(pos[0], cluster, "/observations")
	return listResolved(e, l, func(c *client.Client) (string, url.Values, error) {
		path, err := at(c)
		return path, url.Values{}, err
	}, nil, nil, nil, "OBSERVATION\tAT\tPURPOSE\tBASIS\tENDPOINT\tUNREAD", "Health is not checked in this installation.",
		func(w *tabwriter.Writer, o *apitypes.ObservationBody) {
			var unread []string
			for k, u := range o.Unread {
				unread = append(unread, k+": "+u.Cause)
			}
			slices.Sort(unread)
			tf(w, "%s\t%s\t%s\t%d\t%s\t%s\n", o.Id, when(o.At), o.Purpose, o.Basis, o.Endpoint,
				map[bool]string{true: "nothing"}[len(unread) == 0]+strings.Join(unread, "; "))
		})
}

// head prints a source head: what its revision is now, or that it was removed (persistence-api.md
// §3.1).
func head(w *tabwriter.Writer, x *client.Context, kind, id, what, owner string, rev *string, num *int, n int, created time.Time) {
	tf(w, "%s %s\t%s\t%s\n", kind, id, what, owner)
	if rev == nil {
		tf(w, "Revision\tnone: removed at head revision %d\n", n)
	} else {
		tf(w, "Revision\t%s, head revision %d\t%s\n", numbered(*rev, num), n, x.Command(strings.ToLower(kind)+" show "+*rev))
	}
	tf(w, "Created\t%s\n", when(created))
}

// numbered is a revision identifier with its number beside it (persistence-api.md §3.1): the
// identifier is what a command takes, the number what a person says. An answer that carries no
// number (a read that failed, a body that omits it) shows the identifier alone: a number is 1 or
// more, so a zero is an absent one.
func numbered(rev string, n *int) string {
	if n == nil || *n < 1 {
		return rev
	}
	return fmt.Sprintf("%s (revision %d)", rev, *n)
}

// revisionNumbersOf reads each distinct revision once and answers its number by identifier, for a
// table whose answers name revisions without one (an adoption row, an impact row). A revision whose
// read fails, or whose identifier is of no source kind, has none: numbered shows its identifier alone.
func revisionNumbersOf(c *client.Client, ids ...string) map[string]*int {
	kinds := map[string]string{"frv": "fragment", "prv": "profile", "asr": "assignment"}
	out := map[string]*int{}
	for _, id := range ids {
		if _, seen := out[id]; seen {
			continue
		}
		out[id] = nil
		kind, ok := kinds[strings.SplitN(id, "_", 2)[0]]
		if !ok {
			continue
		}
		var r struct {
			Number *int `json:"number"`
		}
		if getJSON(c, "/"+kind+"-revisions/"+url.PathEscape(id), &r) == nil {
			out[id] = r.Number
		}
	}
	return out
}

// revisionNumbers is revisionNumbersOf for the table only: -o json and -o yaml print the answer as served,
// which holds no number for these revisions, so they read none (the idiom of apply, e.output != "table").
// The map it answers then is nil, and a lookup in it finds no number.
func (e *env) revisionNumbers(c *client.Client, ids ...string) map[string]*int {
	if e.output != "table" {
		return nil
	}
	return revisionNumbersOf(c, ids...)
}

// revisionOf is numbered for a revision that may be none.
func revisionOf(rev *string, n *int, none string) string {
	if rev == nil {
		return none
	}
	return numbered(*rev, n)
}

// sharedLibrary is what a record of no cluster, a shared fragment or profile, belongs to.
const sharedLibrary = "shared library"

// adoptionEntryKind is the kind of a draft's adoption entry or removal, as a source entry decodes
// it.
const adoptionEntryKind = apitypes.SourceEntryKind(apitypes.AdoptionEntryKindAdoption)

// ownerWords is a head's owner: its cluster, or the shared library.
func ownerWords(cluster *string) string {
	if cluster == nil {
		return sharedLibrary
	}
	return "cluster " + *cluster
}

// sourceShow reads a head, or a revision when id has the revision prefix, or a head's revisions:
// a revision's row is its history line, which show follows with its detail.
func sourceShow[H, R any](e *env, noun, revPrefix string, args []string, h func(*tabwriter.Writer, *H), author func(*R) string, row, detail func(*tabwriter.Writer, *R)) error {
	v, rest, err := e.verb(noun, args, "show", "history")
	if err != nil {
		return err
	}
	var l listing
	var document bool
	var extra func(*flag.FlagSet)
	if noun == "fragment" && v == "show" {
		extra = func(fs *flag.FlagSet) { fs.BoolVar(&document, "document", false, "") }
	}
	pos, err := e.paged(noun+" "+v, rest, 1, &l, extra)
	if err != nil {
		return err
	}
	id := url.PathEscape(pos[0])
	switch {
	case v == "history":
		return listWho(e, l, "/"+noun+"s/"+id+"/revisions", url.Values{}, nil, func(r *R) []string { return []string{author(r)} },
			"REVISION\tAUTHOR\tCREATED\tCONTENT", "", row)
	case l != listing{}:
		return usageError{fmt.Errorf("%s show reads one resource: --limit, --cursor and --all are history's", noun)}
	// A name holds no underscore (persistence-api.md §3.1), so it is never an identifier.
	case noun != "assignment" && !strings.Contains(pos[0], "_"):
		if document && e.output != "table" {
			return usageError{errors.New("--document prints the text alone: leave -o out")}
		}
		k := fragmentKind
		if noun == "profile" {
			k = profileKind
		}
		return e.libraryShow(k, pos[0], document)
	case document:
		return usageError{errors.New("--document reads a shared fragment by its name")}
	case strings.HasPrefix(pos[0], revPrefix+"_"):
		return showThen(e, "/"+noun+"-revisions/"+id, func(c *client.Client, _ *client.Response, x *R) error {
			e.preload(c, author(x))
			return nil
		}, func(w *tabwriter.Writer, x *R) {
			row(w, x)
			detail(w, x)
		})
	}
	return show(e, "/"+noun+"s/"+id, h)
}

// renamedVerb refuses the old name of uses with the new one.
func (e *env) renamedVerb(noun string, args []string) error {
	if _, _, err := e.verb(noun, args, "adoptions"); err != nil {
		return nil
	}
	return usageError{fmt.Errorf("%s adoptions is now %s uses", noun, noun)}
}

func (e *env) fragmentCmd(args []string) error {
	if err := e.renamedVerb("fragment", args); err != nil {
		return err
	}
	if v, rest, err := e.verb("fragment", args, verbsOf("fragment")...); err != nil {
		return err
	} else if v == "set" {
		return e.fragmentSet(rest)
	} else if v == "save" {
		return e.fragmentSave(rest)
	} else if v == "rm" {
		return e.sourceRm(apitypes.SourceEntryKindFragment, rest)
	} else if v == "adopt" {
		return e.sharedAdopt(fragmentKind, rest)
	} else if v == "detach" {
		return e.sharedDetach(fragmentKind, rest)
	} else if v == "list" {
		return e.libraryListCmd(fragmentKind, rest)
	} else if v == "uses" {
		return e.libraryUses(fragmentKind, rest)
	}
	return sourceShow(e, "fragment", "frv", args, func(w *tabwriter.Writer, f *apitypes.FragmentBody) {
		head(w, e.sel, "Fragment", f.Id, f.Name+", layer "+f.Layer+", scope "+f.Scope, ownerWords(f.Cluster), f.Revision, f.RevisionNumber, f.HeadRevision, f.CreatedAt)
	}, func(r *apitypes.FragmentRevisionBody) string { return r.Author }, func(w *tabwriter.Writer, r *apitypes.FragmentRevisionBody) {
		tf(w, "%s\t%s\t%s\tfragment %s, layer %s\n", numbered(r.Id, &r.Number), e.who(r.Author), when(r.CreatedAt), r.Name, r.Layer)
	}, func(w *tabwriter.Writer, r *apitypes.FragmentRevisionBody) {
		tf(w, "Cluster\t%s\n", or(r.Cluster, "none: "+sharedLibrary))
		var refs []string
		for name, ref := range r.Declarations.References {
			refs = append(refs, fmt.Sprintf("%s (%s%s)", name, ref.Kind, versionWords(", ", ref.Version)))
		}
		slices.Sort(refs)
		tf(w, "References\t%s\n", map[bool]string{true: "none"}[len(refs) == 0]+strings.Join(refs, ", "))
		fmt.Fprintln(w, "Document (sanitized: secret values are references):")
		lines(w, "  ", r.Document)
	})
}

func (e *env) profileCmd(args []string) error {
	if err := e.renamedVerb("profile", args); err != nil {
		return err
	}
	if v, rest, err := e.verb("profile", args, verbsOf("profile")...); err != nil {
		return err
	} else if v == "set" {
		return e.profileSet(rest)
	} else if v == "save" {
		return e.profileSave(rest)
	} else if v == "rm" {
		return e.sourceRm(apitypes.SourceEntryKindProfile, rest)
	} else if v == "adopt" {
		return e.sharedAdopt(profileKind, rest)
	} else if v == "detach" {
		return e.sharedDetach(profileKind, rest)
	} else if v == "list" {
		return e.libraryListCmd(profileKind, rest)
	} else if v == "uses" {
		return e.libraryUses(profileKind, rest)
	}
	return sourceShow(e, "profile", "prv", args, func(w *tabwriter.Writer, p *apitypes.ProfileBody) {
		head(w, e.sel, "Profile", p.Id, p.Name+", scope "+p.Scope, ownerWords(p.Cluster), p.Revision, p.RevisionNumber, p.HeadRevision, p.CreatedAt)
	}, func(r *apitypes.ProfileRevisionBody) string { return r.Author }, func(w *tabwriter.Writer, r *apitypes.ProfileRevisionBody) {
		tf(w, "%s\t%s\t%s\tprofile %s pins %s\n", numbered(r.Id, &r.Number), e.who(r.Author), when(r.CreatedAt), r.Name, strings.Join(r.Fragments, ", "))
	}, func(w *tabwriter.Writer, r *apitypes.ProfileRevisionBody) {
		tf(w, "Cluster\t%s\n", or(r.Cluster, "none: "+sharedLibrary))
	})
}

func (e *env) assignmentCmd(args []string) error {
	if v, rest, err := e.verb("assignment", args, verbsOf("assignment")...); err != nil {
		return err
	} else if v == "set" {
		return e.assignmentSet(rest)
	} else if v == "rm" {
		return e.sourceRm(apitypes.SourceEntryKindAssignment, rest)
	}
	return sourceShow(e, "assignment", "asr", args, func(w *tabwriter.Writer, a *apitypes.AssignmentBody) {
		head(w, e.sel, "Assignment", a.Id, "machine "+a.Machine, ownerWords(&a.Cluster), a.Revision, a.RevisionNumber, a.HeadRevision, a.CreatedAt)
	}, func(r *apitypes.AssignmentRevisionBody) string { return r.Author }, func(w *tabwriter.Writer, r *apitypes.AssignmentRevisionBody) {
		parts := []string{"profiles: " + map[bool]string{true: "none"}[len(r.Profiles) == 0] + strings.Join(r.Profiles, ", ")}
		for _, layer := range []string{"global", "site", "cluster", "role", "workload", "override"} {
			if names := r.Fragments[layer]; len(names) > 0 {
				parts = append(parts, layer+": "+strings.Join(names, ", "))
			}
		}
		tf(w, "%s\t%s\t%s\tmachine %s, %s\n", numbered(r.Id, &r.Number), e.who(r.Author), when(r.CreatedAt), r.Machine, strings.Join(parts, "; "))
	}, func(w *tabwriter.Writer, r *apitypes.AssignmentRevisionBody) {
		tf(w, "Cluster\t%s\n", r.Cluster)
	})
}

func (e *env) draftCmd(args []string) error {
	if v, rest, err := e.verb("draft", args, verbsOf("draft")...); err != nil {
		return err
	} else if v == "create" {
		return e.draftCreate(rest)
	} else if v == "discard" {
		return e.draftDiscard(rest)
	} else if v == "impact" {
		return e.draftImpact(rest)
	}
	var l listing
	var cluster string
	v, pos, err := e.noun("draft", args, &l, filters(map[string]*string{"cluster": &cluster}))
	if err != nil {
		return err
	}
	if v == "list" {
		return listResolved(e, l, clusterFilter(&cluster, "/drafts"), func(d *apitypes.DraftBody) bool { return cluster == "" || d.Cluster == cluster }, nil, nil,
			"DRAFT\tCLUSTER\tSTATE\tREVISION\tENTRIES\tTITLE", "", func(w *tabwriter.Writer, d *apitypes.DraftBody) {
				tf(w, "%s\t%s\t%s\t%d\t%d\t%s\n", d.Id, d.Cluster, d.State, d.Revision, len(d.Entries), d.Title)
			})
	}
	// T11: the read's ETag is the next write's If-Match while the draft is open; a closed draft's
	// is dropped, and so is one read at an epoch older than the newest this command saw (§8.5
	// item 1): the GET /server a new epoch calls for can show a newer one still.
	var overtaken, thinned map[int]string
	return showThen(e, "/drafts/"+url.PathEscape(pos[0]), func(c *client.Client, r *client.Response, d *apitypes.DraftBody) error {
		current := d.State == "open" && r.Header.Get("Bronzeward-Epoch") == c.Context.LastEpoch
		keep(e, c, d.Id, map[bool]string{true: r.Header.Get("ETag")}[current])
		// A closed draft has nothing left to publish, and its own publication moved the heads.
		if d.State == "open" && e.output == "table" {
			overtaken = overtakenEntries(c, d, r.Moves)
			thinned = thinnedEntries(c, d)
		}
		return nil
	}, func(w *tabwriter.Writer, d *apitypes.DraftBody) {
		tf(w, "Draft %s \"%s\" %s, revision %d, cluster %s\n", d.Id, client.Quoted(d.Title), d.State, d.Revision, d.Cluster)
		for i, item := range d.Entries {
			x, err := item.AsSourceEntry()
			if err != nil {
				tf(w, "  unreadable entry\t%v\n", err)
				continue
			}
			if x.Kind == adoptionEntryKind {
				a, err := item.AsAdoptionEntry()
				if err != nil {
					tf(w, "  unreadable entry\t%v\n", err)
					continue
				}
				// An adoption entry or removal moves what this cluster follows, never the library.
				change := "adopts it"
				if a.Revision == nil {
					change = "stops following it"
				}
				tf(w, "  %s\t%s\t%s\t%s: this cluster %s (based on adoption %s)%s\n", a.Of, a.Name, or(a.Revision, "-"), sharedLibrary,
					change, orInt(a.Base, "none"), overtaken[i])
				continue
			}
			name, change := or(x.Name, or(x.Machine, "")), ""
			switch {
			case x.Kind == "import-base":
				change = "import base" + thinned[i]
			case x.Revision == nil:
				change = "removed"
			case x.Head == nil:
				change = "new"
			default:
				change = "changed (based on head revision " + orInt(x.Base, "none") + ")"
			}
			if x.Scope != nil {
				change = sharedLibrary + ": " + change
			}
			tf(w, "  %s\t%s\t%s\t%s%s\n", x.Kind, name, revisionOf(x.Revision, x.Number, "-"), change, overtaken[i])
		}
		fmt.Fprintln(w, "Not rendered: publish to see each machine's configuration.")
	})
}

func (e *env) releaseCmd(args []string) error {
	if v, rest, err := e.verb("release", args, verbsOf("release")...); err != nil {
		return err
	} else if v == "review" || v == "provenance" {
		return e.releaseReview(v, rest)
	} else if v == "compare" {
		return e.releaseCompare(rest)
	}
	var l listing
	var cluster, draft string
	v, pos, err := e.noun("release", args, &l, filters(map[string]*string{"cluster": &cluster, "draft": &draft}))
	if err != nil {
		return err
	}
	if v == "list" {
		return listResolved(e, l, clusterFilter(&cluster, "/releases"), func(r *apitypes.ReleaseBody) bool {
			return (cluster == "" || r.Cluster == cluster) && (draft == "" || r.Draft == draft)
		}, func(r *apitypes.ReleaseBody) []string { return []string{r.PublishedBy.Principal} },
			func(c *client.Client, rs []apitypes.ReleaseBody) {
				e.titleReleases(c, rs...)
				for _, r := range rs {
					e.titleRefs(c, "draft", r.Draft)
				}
			},
			"RELEASE\tTITLE\tCLUSTER\tDRAFT\tPUBLISHED\tBY\tMACHINES", "", func(w *tabwriter.Writer, r *apitypes.ReleaseBody) {
				tf(w, "%s\t%s\t%s\t%s r%d\t%s\t%s (%s)\t%d\n", r.Id, e.titleCell("release", r.Id), r.Cluster, e.ref("draft", r.Draft), r.DraftRevision, when(r.PublishedAt),
					e.who(r.PublishedBy.Principal), r.PublishedBy.Role, len(r.Machines))
			})
	}
	return showThen(e, "/releases/"+url.PathEscape(pos[0]), func(c *client.Client, _ *client.Response, r *apitypes.ReleaseBody) error {
		e.preload(c, r.PublishedBy.Principal)
		e.titleReleases(c, *r)
		e.titleRefs(c, "draft", r.Draft)
		e.titleRefs(c, "operation", r.Operation)
		return nil
	}, func(w *tabwriter.Writer, r *apitypes.ReleaseBody) {
		tf(w, "Release %s\tcluster %s\tpublished by %s (%s) %s\n", r.Id, r.Cluster, e.who(r.PublishedBy.Principal), r.PublishedBy.Role, when(r.PublishedAt))
		if t := e.titleOf("release", r.Id); t != "" {
			tf(w, "Title\t%s\n", t)
		}
		tf(w, "Draft\t%s revision %d, operation %s\n", e.ref("draft", r.Draft), r.DraftRevision, e.ref("operation", r.Operation))
		tf(w, "Renderer\tcontract %s, machinery %s, Kubernetes %s\n", r.Renderer.Contract, r.Renderer.MachineryVersion, r.Renderer.KubernetesVersion)
		fmt.Fprintln(w, "Built from (source revisions, not configuration):")
		for _, s := range r.Sources {
			at, none := sharedLibrary, "removed"
			switch {
			case s.HeadRevision != nil:
				at = sf("head revision %d", *s.HeadRevision)
			case s.Revision == nil:
				// A shared source with no revision is the cluster's adoption removed; the shared
				// name itself may well remain.
				at, none = sharedLibrary+": this cluster no longer follows it", "-"
			}
			tf(w, "  %s\t%s\t%s\t%s\n", s.Kind, s.Head, revisionOf(s.Revision, s.Number, none), at)
		}
		tf(w, "Rendered configuration per machine (%d):\n", len(r.Machines))
		for _, m := range r.Machines {
			tf(w, "  %s\tvalidated: %s\tobservation %s\n", m.Machine, m.Mode, m.PublicationObservation)
		}
	})
}

func (e *env) operationCmd(args []string) error {
	if a, err := e.parse("operation", args, -1, nil); err == nil && len(a) > 0 && a[0] == "watch" {
		return e.operationWatch(a[1:])
	}
	var l listing
	var plan, machine, state, kind, cluster string
	f := map[string]*string{"plan": &plan, "machine": &machine, "state": &state, "kind": &kind}
	v, pos, err := e.noun("operation", args, &l, withCluster(&cluster, filters(f)))
	if err != nil {
		return err
	}
	if v == "list" {
		if err := clusterNeedsMachine(machine, cluster); err != nil {
			return err
		}
		return listResolved(e, l, machineFilter(machine, cluster, "/operations", values(f)), nil,
			func(o *apitypes.OperationBody) []string {
				if o.CreatedBy == nil {
					return nil
				}
				return []string{o.CreatedBy.Principal}
			},
			func(c *client.Client, ops []apitypes.OperationBody) { e.titleOperations(c, ops...) },
			"OPERATION\tTITLE\tKIND\tSTATE\tSUBJECT\tCREATED\tSTARTED BY", "", func(w *tabwriter.Writer, o *apitypes.OperationBody) {
				tf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", o.Id, e.titleCell("operation", o.Id), o.Kind, o.State, subject(o.Subject), when(o.CreatedAt), e.startedBy(o, false))
			})
	}
	// A cancelled operation records no cause; its last event holds it. The event is read once and
	// kept only when it is of the epoch of the operation shown; its time is not shown.
	var cause *lastEvent
	findCause := func(c *client.Client, r *client.Response, o *apitypes.OperationBody) error {
		if o.CreatedBy != nil {
			e.preload(c, o.CreatedBy.Principal)
		}
		e.titleOperations(c, *o)
		if o.Subject != nil && o.Subject.Plan != nil {
			if p := heldBody[apitypes.PlanBody](e, titlePath("plans", *o.Subject.Plan)); p != nil {
				e.preload(c, p.CreatedBy.Principal)
			}
		}
		if e.output == "table" && o.State == "cancelled" {
			var err error
			if cause, err = readLastOrStop(c, pos[0], o.State, r.Header.Get("Bronzeward-Epoch")); err != nil {
				return err // a Ctrl-C taken by the event read ends the command
			}
			if cause != nil {
				cause.At = nil
			}
		}
		return nil
	}
	return showThen(e, "/operations/"+url.PathEscape(pos[0]), findCause, func(w *tabwriter.Writer, o *apitypes.OperationBody) {
		tf(w, "Operation %s\t%s\t%s\n", o.Id, o.Kind, o.State)
		if t := e.titleOf("operation", o.Id); t != "" {
			tf(w, "Title\t%s\n", t)
		}
		tf(w, "Now\t%s\n", operationNow(o.Kind, o.State))
		tf(w, "Subject\t%s\n", subject(o.Subject))
		tf(w, "Created\t%s by %s\tepoch %s, last event %d\n", when(o.CreatedAt), e.startedBy(o, true), o.Epoch, o.LastEvent)
		tf(w, "Result\t%s\n", map[bool]string{true: "none"}[o.Result == nil]+map[bool]string{false: compact(o.Result)}[o.Result == nil])
		tf(w, "Error\t%s\n", map[bool]string{true: "none"}[o.Error == nil]+map[bool]string{false: compact(o.Error)}[o.Error == nil])
		if o.Attempts != nil {
			for _, a := range *o.Attempts {
				tf(w, "Attempt %d\t%s at %s\tcontroller %s, generation %d, route %s, classification %s\n", a.Number, a.Id, when(a.At),
					a.Controller, a.Generation, a.Route, orInt(a.Classification, "none"))
			}
		}
		if o.State == "unresolved" || client.Terminal(o.State) {
			lines, _ := outcome(e.sel, o, cause)
			fmt.Fprintln(w, strings.Join(lines, "\n"))
		}
		if next := operationNextStep(o.Kind, o.State); next != "" && !endsWithItsOwnNext(o.State) {
			tf(w, "Next\t%s\n", next)
		}
	})
}

// unresolvedGuidance says what releases an unresolved operation (execution-recovery.md §4). With
// no attempt, the server retries it, the controller cancels it when its approval can no longer be
// used, or an admin resolves it as cancelled. Otherwise every recorded attempt
// must be accounted for, and the server refuses a second accounting of one; once all are, the
// server retries or settles it from a new observation.
func unresolvedGuidance(attempts *[]apitypes.AttemptBody) string {
	const hold = " No conflicting work on this machine proceeds until then."
	if attempts == nil || len(*attempts) == 0 {
		return "Unresolved: no attempt was recorded. The server retries it once an observation shows that is safe, " +
			"the controller cancels it when its approval can no longer be used, or an admin resolves it as cancelled." + hold
	}
	var open []string
	for _, a := range *attempts {
		if a.Accounting == nil {
			open = append(open, fmt.Sprint(a.Number))
		}
	}
	if len(open) == 0 {
		return "Unresolved: every attempt is accounted for. The server retries or settles it from a new observation." + hold
	}
	noun := "attempt"
	if len(open) > 1 {
		noun = "attempts"
	}
	return "Unresolved: completion and retry safety are unknown. An admin must account for " +
		noun + " " + strings.Join(open, ", ") + "." + hold
}

// subject names what an operation acts on.
func subject(s *apitypes.OperationSubject) string {
	if s == nil {
		return "none"
	}
	var parts []string
	for _, p := range []struct {
		name string
		v    *string
	}{{"plan", s.Plan}, {"machine", s.Machine}, {"draft", s.Draft}, {"ingestion", s.Ingestion}} {
		if p.v != nil {
			parts = append(parts, p.name+" "+*p.v)
		}
	}
	if s.DraftRevision != nil {
		parts = append(parts, "draft revision "+fmt.Sprint(*s.DraftRevision))
	}
	return strings.Join(parts, ", ")
}

func (e *env) actCmd(args []string) error {
	v, rest, err := e.verb("act", args, verbsOf("act")...)
	if err != nil {
		return err
	}
	var l listing
	if _, err := e.paged("act "+v, rest, 0, &l, nil); err != nil {
		return err
	}
	return listWith(e, l, "/acts", url.Values{}, nil, func(a *apitypes.ActItem) []string { return []string{a.Principal} },
		func(c *client.Client, as []apitypes.ActItem) {
			for _, a := range as {
				e.titleSubjects(c, a.Subjects)
				e.goneSubjects(c, a.Subjects)
			}
		}, "ACT\tAT\tACTION\tPRINCIPAL\tROLE\tVIA\tSUBJECTS", "", func(w *tabwriter.Writer, a *apitypes.ActItem) {
			tf(w, "%s\t%s\t%s\t%s (%s)\t%s\t%s\t%s\n", a.Id, when(a.At), a.Action, e.who(a.Principal), a.PrincipalKind, or(a.Role, "-"),
				a.Via, e.refSubjects(a.Subjects))
		})
}

// versionWords is a declared reference's version after sep, or nothing for the CA key's typed
// reference, which has none.
func versionWords(sep string, v *int) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%sversion %d", sep, *v)
}

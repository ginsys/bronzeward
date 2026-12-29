package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// The draft writes of operator-experience.md §5.4 and §10 (author; not human only). Every write to
// an existing draft sends If-Match: --if-match, else the ETag kept from the last read or write of
// the draft (decision T11 of #256), which client.Send reads and refuses without.

// draftCreate opens a draft (POST /drafts) and keeps its ETag for the next write.
func (e *env) draftCreate(args []string) error {
	var in apitypes.DraftInput
	var rf repeatFlags
	if _, err := e.parse("draft create", args, 0, func(fs *flag.FlagSet) {
		fs.StringVar(&in.Cluster, "cluster", "", "")
		fs.StringVar(&in.Title, "title", "", "")
		rf.flags(fs)
	}); err != nil {
		return err
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	if in.Cluster == "" {
		return usageError{errors.New("draft create needs --cluster")}
	}
	return e.writeForCluster(in.Cluster, rp, func(cluster string) *client.Write {
		in.Cluster = cluster
		body, _ := json.Marshal(in)
		return &client.Write{Method: http.MethodPost, Path: "/drafts", Body: body, Repeat: rp,
			Check: "draft list --cluster " + client.ShellWord(cluster),
			Read: func(c *client.Client) (string, error) {
				return find(c, "/drafts", "open draft with this title in this cluster", func(d apitypes.DraftBody) string {
					return map[bool]string{true: "the open draft " + d.Id + " with this title in this cluster"}[d.Cluster == cluster && d.Title == in.Title && d.State == "open"]
				})
			}}
	}, func(c *client.Client, r *client.Response) ([]string, error) {
		var d apitypes.DraftBody
		if err := json.Unmarshal(r.Body, &d); err != nil {
			return nil, err
		}
		keep(e, c, d.Id, r.Header.Get("ETag"))
		return []string{sf("Draft %s %s, revision %d.", d.Id, d.State, d.Revision)}, nil
	})
}

// draftDiscard closes a draft (POST /drafts/{id}/discard) and drops its kept ETag: the answer
// carries none, and a closed draft takes no write.
func (e *env) draftDiscard(args []string) error {
	var rf repeatFlags
	pos, err := e.parse("draft discard", args, 1, rf.flags)
	if err != nil {
		return err
	}
	rp, err := rf.repeat(true)
	if err != nil {
		return err
	}
	d := pos[0]
	if d == "" {
		return usageError{errors.New("draft discard needs a draft identifier")}
	}
	return e.write(&client.Write{Method: http.MethodPost, Path: "/drafts/" + url.PathEscape(d) + "/discard", Body: []byte("{}"),
		Draft: d, IfMatch: rf.ifMatch.v, Repeat: rp, Check: "draft show " + client.ShellWord(d), Read: entryRead(d, "", "")},
		func(c *client.Client, r *client.Response) ([]string, error) {
			keep(e, c, d, "")
			var x apitypes.DraftBody
			err := json.Unmarshal(r.Body, &x)
			return []string{sf("Draft %s %s (revision %d).", x.Id, x.State, x.Revision)}, err
		})
}

// baseOf is --base as a write sends it: the revision the operator read, or no member. The client
// never resolves it: a revision it looked up itself would name text nobody read (§3.1).
func baseOf(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// profileSet puts a profile in a draft (PUT /drafts/{id}/profiles/{name}). It pins revisions, and
// --fragments names them by fragment name or frv_ ID (T17).
func (e *env) profileSet(args []string) error {
	var draft, fragments, base string
	var rf repeatFlags
	if err := goneFlag("profile set", "save a shared profile with profile save <name> --fragments <name>[,...]", args, "library", "following"); err != nil {
		return err
	}
	pos, err := e.parse("profile set", args, 1, func(fs *flag.FlagSet) {
		fs.StringVar(&draft, "draft", "", "")
		fs.StringVar(&base, "base", "", "")
		fs.StringVar(&fragments, "fragments", "", "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	if draft == "" || fragments == "" {
		return usageError{errors.New("profile set needs --draft and --fragments")}
	}
	rp, err := rf.repeat(true)
	if err != nil {
		return err
	}
	names := strings.Split(fragments, ",")
	if rp != nil {
		// A name resolved now can pin another revision than the first attempt did, and a changed body
		// executes where that attempt left no record (§8.4 item 4): a repeat gives the revisions sent.
		for _, n := range names {
			if !strings.HasPrefix(n, "frv_") {
				return usageError{fmt.Errorf("a repeat of profile set gives --fragments as the revisions the outcome-unknown block printed, not %s; nothing was sent", client.ShellWord(n))}
			}
		}
	}
	var pinned []string
	w := &client.Write{Method: http.MethodPut, Path: "/drafts/" + url.PathEscape(draft) + "/profiles/" + url.PathEscape(pos[0]),
		Draft: draft, IfMatch: rf.ifMatch.v, Repeat: rp, Check: "draft show " + client.ShellWord(draft),
		Read: entryRead(draft, apitypes.SourceEntryKindProfile, pos[0])}
	return e.writeAfter(func(c *client.Client) (err error) {
		if rp != nil {
			pinned = names
		} else if pinned, err = pins(c, w, draft, names); err != nil {
			return err
		}
		in := apitypes.ProfileInput{Fragments: pinned, BaseRevision: baseOf(base)}
		e.typed.set("fragments", strings.Join(pinned, ","))
		w.Body, err = json.Marshal(in)
		return err
	}, w, func(_ *client.Client, r *client.Response) ([]string, error) {
		var pairs []string
		for i, n := range names {
			if n != pinned[i] {
				n += " " + pinned[i]
			}
			pairs = append(pairs, n)
		}
		saved := sf("Profile %s saved: pins %s (draft revision %s).", pos[0], strings.Join(pairs, ", "),
			client.DraftRevision(r.Header.Get("ETag")))
		return []string{saved, "A profile pins revisions: after changing a fragment, set the profile again to use it."}, nil
	})
}

// pins resolves --fragments (T17): an frv_ ID is used as given; a name is the revision the draft's
// cluster composes for that fragment (draftView.revision, contract 12 of ginsys/bronzeward#1193). The
// server stays authoritative and refuses a pin it does not accept. It binds w to the epoch of the draft answer and to the count of
// moves as that answer left it (not the count after Get's own GET /server), which the write checks
// before it sends: a change that a later answer set back is still seen.
func pins(c *client.Client, w *client.Write, draft string, names []string) ([]string, error) {
	v, err := readView(c, w, draft)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(names))
	for i, n := range names {
		if strings.HasPrefix(n, "frv_") {
			out[i] = n
			continue
		}
		var removed bool
		out[i], removed, err = v.revision(fragmentKind, n)
		switch {
		case err != nil:
			return nil, err
		case out[i] != "" && (!strings.HasPrefix(out[i], "frv_") || strings.Contains(out[i], ",")):
			// Joined by commas into the repeat line, it would be printed as something else than was sent.
			return nil, notOneRevision(fragmentKind, n, out[i])
		case out[i] != "":
		case removed:
			return nil, ef("draft %s removes the fragment %s, so a profile cannot pin it; nothing was sent", v.d.Id, client.ShellWord(n))
		default:
			return nil, ef("cluster %s has no fragment %s with a revision, adopts none and draft %s proposes none; nothing was sent", v.d.Cluster, client.ShellWord(n), v.d.Id)
		}
	}
	return out, nil
}

// layerFragments is assignment set's repeated --fragment <layer>=<name>[,<name>].
type layerFragments map[string][]string

func (l layerFragments) String() string { return "" }
func (l layerFragments) Set(v string) error {
	layer, names, ok := strings.Cut(v, "=")
	if !ok || names == "" || !slices.Contains([]string{"global", "site", "cluster", "role", "workload", "override"}, layer) {
		return errors.New("give <layer>=<name>[,<name>], the layer one of global, site, cluster, role, workload and override")
	}
	l[layer] = append(l[layer], strings.Split(names, ",")...)
	return nil
}

// assignmentSet puts a machine's assignment in a draft (PUT /drafts/{id}/assignments/{machine}):
// profiles and per-layer fragments, by name, or with --none an assignment that selects nothing, so the
// machine's configuration is its import base, with its own name as its hostname where the base sets none (compilation §6.1 decision 2).
func (e *env) assignmentSet(args []string) error {
	var draft, profiles, cluster, base string
	var none bool
	fragments := layerFragments{}
	var rf repeatFlags
	pos, err := e.parse("assignment set", args, 1, func(fs *flag.FlagSet) {
		fs.StringVar(&base, "base", "", "")
		fs.StringVar(&cluster, "cluster", "", "")
		fs.StringVar(&draft, "draft", "", "")
		fs.StringVar(&profiles, "profiles", "", "")
		fs.Var(fragments, "fragment", "")
		fs.BoolVar(&none, "none", false, "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	selects := profiles != "" || len(fragments) > 0
	if draft == "" || selects == none {
		return usageError{errors.New("assignment set needs --draft and one of --profiles or --fragment, or --none to select nothing (the machine's configuration is then its import base, with its own name as its hostname where the base sets none)")}
	}
	rp, err := rf.repeat(true)
	if err != nil {
		return err
	}
	in := map[string]any{}
	if profiles != "" {
		in["profiles"] = strings.Split(profiles, ",")
	}
	if len(fragments) > 0 {
		in["fragments"] = fragments
	}
	if base != "" {
		in["baseRevision"] = base
	}
	body, _ := json.Marshal(in)
	return e.writeNamed(pos[0], cluster, rp, nil, func(id string) *client.Write {
		return &client.Write{Method: http.MethodPut, Path: "/drafts/" + url.PathEscape(draft) + "/assignments/" + url.PathEscape(id),
			Body: body, Draft: draft, IfMatch: rf.ifMatch.v, Repeat: rp, Check: "draft show " + client.ShellWord(draft),
			Read: entryRead(draft, apitypes.SourceEntryKindAssignment, id)}
	}, func(_ *client.Client, r *client.Response) ([]string, error) {
		return []string{fmt.Sprintf("Assignment saved (draft revision %s).", client.DraftRevision(r.Header.Get("ETag")))}, nil
	})
}

// sourceRm removes a fragment, profile or assignment from a draft (DELETE /drafts/{id}/<kind>s/<name>). A fragment
// or profile without --draft is the shared one, which leaves the library at once.
func (e *env) sourceRm(kind apitypes.SourceEntryKind, args []string) error {
	var draft, cluster, base string
	var drafted bool // --draft was given, empty or not: an empty one must not become a removal from the library
	var rf repeatFlags
	shared := fragmentKind
	if kind == apitypes.SourceEntryKindProfile {
		shared = profileKind
	}
	if kind != apitypes.SourceEntryKindAssignment {
		instead := fmt.Sprintf("take a shared %s out with %s rm <name> --base <%s ID>, without --draft", kind, kind, shared.revision)
		if err := goneFlag(string(kind)+" rm", instead, args, "library"); err != nil {
			return err
		}
	}
	pos, err := e.parse(string(kind)+" rm", args, 1, func(fs *flag.FlagSet) {
		fs.Func("draft", "", func(s string) error { draft, drafted = s, true; return nil })
		fs.StringVar(&base, "base", "", "")
		if kind == apitypes.SourceEntryKindAssignment { // an assignment is a machine's; a profile is named
			fs.StringVar(&cluster, "cluster", "", "")
		}
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	switch {
	case draft != "":
	case kind == apitypes.SourceEntryKindAssignment:
		return usageError{fmt.Errorf("%s rm needs --draft", kind)}
	case drafted:
		return usageError{errors.New("--draft names no draft; nothing was sent")}
	case base == "":
		return usageError{fmt.Errorf("%s rm needs --base <%s ID> to take the shared %s out of the library, or --draft <draft> to remove the cluster's own in a draft; nothing was sent", kind, shared.revision, kind)}
	default:
		return e.libraryRemove(shared, pos[0], base, &rf)
	}
	rp, err := rf.repeat(true)
	if err != nil {
		return err
	}
	removal := func(id string) *client.Write {
		path := "/drafts/" + url.PathEscape(draft) + "/" + string(kind) + "s/" + url.PathEscape(id)
		query := url.Values{} // a removal's query, which the key's fingerprint covers (contract 5)
		if base != "" {
			query.Set("baseRevision", base)
		}
		if len(query) > 0 {
			path += "?" + query.Encode()
		}
		return &client.Write{Method: http.MethodDelete, Path: path,
			Draft: draft, IfMatch: rf.ifMatch.v, Repeat: rp, Check: "draft show " + client.ShellWord(draft),
			Read: entryRead(draft, kind, id)}
	}
	label := pos[0]
	say := func(_ *client.Client, r *client.Response) ([]string, error) {
		what := strings.ToUpper(string(kind[:1])) + string(kind[1:])
		return []string{sf("%s %s removed from draft %s (draft revision %s).", what, label, draft,
			client.DraftRevision(r.Header.Get("ETag")))}, nil
	}
	if kind != apitypes.SourceEntryKindAssignment { // a profile is named in the draft, never resolved
		return e.write(removal(pos[0]), say)
	}
	return e.writeNamed(pos[0], cluster, rp, nil, func(id string) *client.Write {
		label = givenLabel(pos[0], id)
		return removal(id)
	}, say)
}

// entryRead reads the draft after an unknown outcome and says what it shows of the entry kind and
// name, or of the draft itself when kind is "".
func entryRead(draft string, kind apitypes.SourceEntryKind, name string) func(*client.Client) (string, error) {
	return func(c *client.Client) (string, error) {
		d, _, _, err := readDraft(c, draft)
		if err != nil {
			return "", err
		}
		shows := sf("GET /api/v1/drafts/%s shows the draft %s at revision %d", url.PathEscape(draft), d.State, d.Revision)
		if kind == "" {
			return shows, nil
		}
		for _, item := range d.Entries {
			x, err := item.AsSourceEntry()
			if err != nil {
				return "", ef("GET /api/v1/drafts/%s: an entry cannot be read: %w", url.PathEscape(draft), err)
			}
			// These writes are of the cluster's own entry, and a shared one of the name is another slot.
			if x.Kind == kind && x.Scope == nil && (x.Name != nil && *x.Name == name || x.Machine != nil && *x.Machine == name) {
				return sf("%s, with %s %s at %s", shows, scopeWords(false, kind), name, or(x.Revision, "removed")), nil
			}
		}
		return sf("%s, with no %s %s entry", shows, scopeWords(false, kind), name), nil
	}
}

// readDraft reads a draft and returns it with the epoch its answer carried and the count of moves as
// that answer left it. Get may read GET /server after the answer, so the client's own count can be
// higher by the time readDraft returns.
func readDraft(c *client.Client, draft string) (*apitypes.DraftBody, string, int, error) {
	r, err := c.Get("/drafts/" + url.PathEscape(draft))
	if err != nil {
		return nil, "", 0, err
	}
	var d apitypes.DraftBody
	if err := json.Unmarshal(r.Body, &d); err != nil {
		return nil, "", 0, ef("GET /api/v1/drafts/%s cannot be read: %w", url.PathEscape(draft), err)
	}
	return &d, r.Header.Get("Bronzeward-Epoch"), r.Moves, nil
}

// keep keeps etag as the draft's last-seen ETag, "" forgetting it (T11). A failure is shown: the
// next write to the draft then needs a read first.
func keep(e *env, c *client.Client, draft, etag string) {
	if err := client.KeepETag(c.Context, draft, etag); err != nil {
		tf(e.err, "bronzewardctl: %s: keeping the ETag of %s: %v\n", c.Context.Where(), draft, err)
	}
}

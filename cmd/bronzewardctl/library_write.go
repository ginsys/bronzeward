package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// Saving in the library (persistence-api.md §3.1.3): a save and a removal move a library head and nothing
// else, with no draft and no cluster.

// The API revisions that serve a fragment's save, a profile's, and a fragment's with its profiles.
const (
	fragmentSaveRevision = 57
	profileSaveRevision  = 59
	saveProfilesRevision = 61
)

func (k sharedKind) saveRevision() int {
	if k == fragmentKind {
		return fragmentSaveRevision
	}
	return profileSaveRevision
}

// libraryWrite is the write of a library name; after an unknown outcome it reads the name's head.
func libraryWrite(method string, k sharedKind, name, query string, rp *client.Repeat) *client.Write {
	return &client.Write{Method: method, Path: "/library/" + k.plural + "/" + url.PathEscape(name) + query, Repeat: rp,
		NeedsRevision: k.saveRevision(), Check: k.name + " show " + client.ShellWord(name),
		Read: func(c *client.Client) (string, error) {
			return find(c, "/"+k.plural, "shared "+k.name+" "+client.ShellWord(name), func(h apitypes.FragmentBody) string {
				if h.Cluster != nil || h.Name != name {
					return ""
				}
				return sf("shared %s %s at %s", k.name, name, or(h.Revision, "no revision: it is taken out"))
			})
		}}
}

// fragmentSave saves a shared fragment, with the profiles --profile names, all or nothing. A profile is
// named by its name, whose current revision is read here, or as name=prv_, which a repeat gives.
func (e *env) fragmentSave(args []string) error {
	var file, base string
	var contract *string // set when the flag is given, empty or not
	var profiles []string
	var rf repeatFlags
	pos, err := e.parse("fragment save", args, 1, func(fs *flag.FlagSet) {
		fs.StringVar(&file, "file", "", "")
		fs.StringVar(&base, "base", "", "")
		fs.Func("contract", "", func(s string) error { contract = &s; return nil })
		fs.Func("profile", "", func(s string) error { profiles = append(profiles, s); return nil })
		rf.flags(fs)
	})
	switch {
	case err != nil:
		return err
	case file == "":
		return usageError{errors.New("fragment save needs --file")}
	case base != "" && !strings.HasPrefix(base, fragmentKind.revision):
		return usageError{errors.New("--base is a fragment revision ID (frv_...)")}
	}
	if u := stdinUsers(file, "", e.tokenStdin); len(u) > 1 {
		return usageError{fmt.Errorf("%s read standard input, which only one of them can: give the others from a file, the token with --token-file", strings.Join(u, " and "))}
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	for _, p := range profiles {
		_, revision, given := strings.Cut(p, "=")
		if given && !strings.HasPrefix(revision, profileKind.revision) {
			return usageError{errors.New("--profile is a shared profile's name, or <name>=<prv_ ID>")}
		}
		if rp != nil && !given {
			// The profile can have been saved since the first attempt, and a changed body executes where that
			// attempt left no record (§8.4 item 4): a repeat gives the revisions sent.
			return usageError{errors.New("a repeat of fragment save gives --profile as name=prv_ as the outcome-unknown block printed it; nothing was sent")}
		}
	}
	if err := protectedOn(runtime.GOOS); err != nil {
		return err
	}
	name := pos[0]
	w := libraryWrite(http.MethodPut, fragmentKind, name, "", rp)
	if len(profiles) > 0 {
		w.NeedsRevision = saveProfilesRevision
	}
	return e.writeAfter(func(c *client.Client) error {
		doc, err := readDocument(file)
		if err != nil {
			return err
		}
		in := apitypes.LibraryFragmentInput{Document: doc, Contract: contract, BaseRevision: baseOf(base)}
		if len(profiles) > 0 {
			holders, err := e.holders(c, w, profiles)
			if err != nil {
				return err
			}
			in.Profiles = &holders
		}
		w.Body, err = json.Marshal(in)
		if err == nil && len(w.Body) > maxBody {
			err = fmt.Errorf("the request body is %d bytes, %s; nothing was sent", len(w.Body), overBodyLimit)
		}
		return err
	}, w, func(c *client.Client, r *client.Response) ([]string, error) {
		var x apitypes.FragmentBody
		if err := json.Unmarshal(r.Body, &x); err != nil {
			return nil, err
		}
		saved := sf("Saved shared fragment %s, revision %s", name, orInt(x.RevisionNumber, "-"))
		if x.Profiles != nil {
			for _, p := range *x.Profiles {
				saved += sf("; profile %s revision %d", p.Name, p.Number)
			}
		}
		out := []string{saved + ".", afterSave(c, fragmentKind, x.Id, name)}
		var older []string
		if x.HeldBy != nil {
			for _, h := range *x.HeldBy {
				if h.Cluster == nil && h.FragmentRevision != or(x.Revision, "") {
					older = append(older, sf("%s (revision %d)", h.Name, h.Number))
				}
			}
		}
		if len(older) > 0 {
			out = append(out, "Library profiles that still hold an older revision: "+strings.Join(older, ", ")+".")
		}
		return append(out, sf("To change it, give --base %s to fragment save.", or(x.Revision, "-"))), nil
	})
}

// holders are the profiles a fragment is saved with, each with the revision it is saved over: the one
// --profile gives, else the current one of the library's head. The repeat line names those revisions.
func (e *env) holders(c *client.Client, w *client.Write, profiles []string) ([]apitypes.LibraryFragmentHolder, error) {
	var heads []sourceHead
	out := make([]apitypes.LibraryFragmentHolder, len(profiles))
	typed := make([]string, len(profiles))
	for i, p := range profiles {
		name, revision, given := strings.Cut(p, "=")
		if !given {
			if heads == nil {
				var err error
				if heads, _, err = readHeads(c, profileKind); err != nil {
					return nil, err
				}
				w.ReadsFrom(c)
			}
			h := libraryHead(heads, name)
			if h == nil || h.Revision == nil {
				return nil, ef("there is no shared profile %s with a revision; nothing was sent", client.ShellWord(name))
			}
			if revision = *h.Revision; !strings.HasPrefix(revision, profileKind.revision) {
				return nil, notOneRevision(profileKind, name, revision)
			}
		}
		out[i] = apitypes.LibraryFragmentHolder{Name: name, BaseRevision: revision}
		typed[i] = name + "=" + revision
	}
	e.typed.set("profile", typed...)
	return out, nil
}

// profileSave saves a shared profile. A pin is named by a fragment's name, whose revision in the
// library is read here, or by an frv_ ID, which a repeat gives.
func (e *env) profileSave(args []string) error {
	var fragments, base string
	var rf repeatFlags
	pos, err := e.parse("profile save", args, 1, func(fs *flag.FlagSet) {
		fs.StringVar(&fragments, "fragments", "", "")
		fs.StringVar(&base, "base", "", "")
		rf.flags(fs)
	})
	switch {
	case err != nil:
		return err
	case fragments == "":
		return usageError{errors.New("profile save needs --fragments")}
	case base != "" && !strings.HasPrefix(base, profileKind.revision):
		return usageError{errors.New("--base is a profile revision ID (prv_...)")}
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	names := strings.Split(fragments, ",")
	for _, n := range names {
		if rp != nil && !strings.HasPrefix(n, fragmentKind.revision) {
			return usageError{fmt.Errorf("a repeat of profile save gives --fragments as the revisions the outcome-unknown block printed, not %s; nothing was sent", client.ShellWord(n))}
		}
	}
	name := pos[0]
	var pinned []string
	w := libraryWrite(http.MethodPut, profileKind, name, "", rp)
	return e.writeAfter(func(c *client.Client) (err error) {
		if pinned, err = libraryPins(c, w, names); err != nil {
			return err
		}
		e.typed.set("fragments", strings.Join(pinned, ","))
		w.Body, err = json.Marshal(apitypes.LibraryProfileInput{Fragments: pinned, BaseRevision: baseOf(base)})
		return err
	}, w, func(c *client.Client, r *client.Response) ([]string, error) {
		var x apitypes.ProfileBody
		if err := json.Unmarshal(r.Body, &x); err != nil {
			return nil, err
		}
		pins := make([]string, len(pinned))
		for i, id := range pinned {
			var p apitypes.FragmentRevisionBody
			if err := getJSON(c, "/fragment-revisions/"+url.PathEscape(id), &p); err != nil {
				pins[i] = sf("%s", names[i])
				continue
			}
			pins[i] = sf("%s revision %d", p.Name, p.Number)
		}
		return []string{
			sf("Saved shared profile %s, revision %s: %s.", name, orInt(x.RevisionNumber, "-"), strings.Join(pins, ", ")),
			afterSave(c, profileKind, x.Id, name),
			sf("To change it, give --base %s to profile save.", or(x.Revision, "-")),
		}, nil
	})
}

// libraryPins resolves --fragments against the library: an frv_ ID is used as given, a name is its head's revision.
func libraryPins(c *client.Client, w *client.Write, names []string) ([]string, error) {
	var heads []sourceHead
	out := make([]string, len(names))
	for i, n := range names {
		if strings.HasPrefix(n, fragmentKind.revision) {
			out[i] = n
			continue
		}
		if heads == nil {
			var err error
			if heads, _, err = readHeads(c, fragmentKind); err != nil {
				return nil, err
			}
			w.ReadsFrom(c)
		}
		switch h := libraryHead(heads, n); {
		case h == nil:
			return nil, ef("there is no shared fragment %s; nothing was sent", client.ShellWord(n))
		case h.Revision == nil:
			return nil, ef("shared fragment %s is taken out of the library: to keep it in a profile that holds it, give the revision ID that profile show prints; nothing was sent", client.ShellWord(n))
		case !strings.HasPrefix(*h.Revision, fragmentKind.revision) || strings.Contains(*h.Revision, ","):
			// Joined by commas into the repeat line, it would be printed as something else than was sent.
			return nil, notOneRevision(fragmentKind, n, *h.Revision)
		default:
			out[i] = *h.Revision
		}
	}
	return out, nil
}

// afterSave says what a save left as it was, and the next step. It says what clusters do only where the
// read after the save shows it.
func afterSave(c *client.Client, k sharedKind, head, name string) string {
	const unchanged = "No machine has changed."
	rows, err := adoptionRows(c, k, head, nil)
	switch {
	case err != nil:
		return unchanged
	case len(rows) == 0:
		return unchanged + sf(" No cluster you may see uses it yet. To use it, adopt it in a change of a cluster: %s",
			c.Context.Command(k.name+" adopt "+client.ShellWord(name)+" --draft <draft>"))
	}
	return unchanged + sf(" Clusters that use it stay on their version: %s", c.Context.Command(k.name+" uses "+client.ShellWord(name)+" --behind"))
}

// libraryRemove takes a name out of the library, over the revision the person read.
func (e *env) libraryRemove(k sharedKind, name, base string, rf *repeatFlags) error {
	if !strings.HasPrefix(base, k.revision) {
		return usageError{fmt.Errorf("--base is a %s revision ID (%s...)", k.name, k.revision)}
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	w := libraryWrite(http.MethodDelete, k, name, "?"+url.Values{"baseRevision": {base}}.Encode(), rp)
	return e.write(w, func(c *client.Client, _ *client.Response) ([]string, error) {
		kept, again := "Clusters that adopted it and profiles that hold it keep their revision.", c.Context.Command("fragment save "+client.ShellWord(name)+" --file <path>")
		if k == profileKind {
			kept, again = "Clusters that adopted it keep their revision.", c.Context.Command("profile save "+client.ShellWord(name)+" --fragments <name>[,...]")
		}
		return []string{
			sf("Took shared %s %s out of the library.", k.name, name),
			"No machine has changed. " + kept,
			sf("To bring it back, save it again without --base: %s", again),
		}, nil
	})
}

// goneFlag refuses a flag that wrote the library through a draft, before anything is read: the library's
// own commands replaced those forms.
func goneFlag(command, instead string, args []string, flags ...string) error {
	for _, a := range args {
		if a == "--" {
			break
		}
		name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		for _, f := range flags {
			if strings.HasPrefix(a, "-") && name == f {
				return usageError{fmt.Errorf("%s --%s is gone: %s; nothing was sent", command, f, instead)}
			}
		}
	}
	return nil
}

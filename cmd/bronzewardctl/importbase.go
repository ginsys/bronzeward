package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// importBaseCmd is the import-base noun: document and hide.
func (e *env) importBaseCmd(args []string) error {
	v, rest, err := e.verb("import-base", args, verbsOf("import-base")...)
	if err != nil {
		return err
	}
	switch v {
	case "hide":
		return e.importBaseHide(rest)
	case "thin":
		return e.importBaseThin(rest)
	}
	return e.importBaseDocument(rest)
}

// thinRevision is the API revision that serves the thinning route (persistence-api.md §3.2.2). The CLI's minimum stays below
// it: only this command needs it.
const thinRevision = 37

// maxThinPaths is the most paths one thinning takes (persistence-api.md §3.2.2).
const maxThinPaths = 256

// removals is the repeated --remove <path>.
type removals []string

func (r *removals) String() string { return strings.Join(*r, " ") }
func (r *removals) Set(s string) error {
	*r = append(*r, s)
	return nil
}

// importBaseThin writes a thinner import base of a machine into a draft (PUT /drafts/{id}/import-bases/{machine}, warden, human
// only; persistence-api.md §3.2.2): the imported configuration of the machine's Applied release, less the places --remove names,
// each a whole document or a key of a mapping in compilation §2.2's syntax (doc[0]/machine/network). The paths are sent as given,
// never read for a value, never stored or logged by this command, and printed only to the person who typed them.
func (e *env) importBaseThin(args []string) error {
	var draft, cluster string
	var rm removals
	var rf repeatFlags
	pos, err := e.parse("import-base thin", args, 1, func(fs *flag.FlagSet) {
		fs.StringVar(&cluster, "cluster", "", "")
		fs.StringVar(&draft, "draft", "", "")
		fs.Var(&rm, "remove", "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	switch {
	case draft == "":
		return usageError{errors.New("import-base thin needs --draft; nothing was sent")}
	case pos[0] == "":
		return usageError{errors.New("import-base thin needs a machine; nothing was sent")}
	case len(rm) == 0 || slices.Contains(rm, ""):
		return usageError{errors.New("import-base thin needs --remove <path> at least once, each path not empty; nothing was sent")}
	case len(rm) > maxThinPaths:
		return usageError{fmt.Errorf("import-base thin takes at most %d paths and %d were given; nothing was sent", maxThinPaths, len(rm))}
	}
	rp, err := rf.repeat(true)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(apitypes.ThinInput{Remove: rm})
	check := func(c *client.Client) error {
		_, srv, err := c.Server()
		if err != nil {
			return err
		}
		if srv.ApiRevision < thinRevision {
			return fmt.Errorf("the server serves API revision %d; import-base thin needs revision %d or later; nothing was sent", srv.ApiRevision, thinRevision)
		}
		return nil
	}
	// The machine is named as it was typed: no identifier is added to what a person reads.
	label := pos[0]
	return e.writeNamed(pos[0], cluster, rp, check, func(id string) *client.Write {
		return &client.Write{Method: http.MethodPut, Path: "/drafts/" + url.PathEscape(draft) + "/import-bases/" + url.PathEscape(id),
			Body: body, Draft: draft, IfMatch: rf.ifMatch.v, Repeat: rp, HumanOnly: true,
			Check: "draft show " + client.ShellWord(draft), Read: entryRead(draft, "", id)}
	}, func(_ *client.Client, r *client.Response) ([]string, error) {
		lines := []string{sf("Thinned the imported configuration of %s in draft %s (draft revision %s). Removed:", label, draft, client.DraftRevision(r.Header.Get("ETag")))}
		for _, p := range rm {
			lines = append(lines, "  "+thinPlace(p))
		}
		return append(lines, "The thinned configuration takes effect when a release that carries it is applied to the machine. If another configuration is applied first, "+
			"publishing this draft is refused and the thinning is written again."), nil
	})
}

// thinPlace says a path of compilation §2.2 (doc[n], then an RFC 6901 pointer) as a person reads it, with the path beside it once so
// that it can be typed again. A path it cannot read as that is shown as it was typed.
func thinPlace(p string) string {
	rest, ok := strings.CutPrefix(p, "doc[")
	num, tail, closed := strings.Cut(rest, "]")
	n, err := strconv.Atoi(num)
	if !ok || !closed || err != nil || n < 0 || strings.Contains(tail, "|") || tail != "" && !strings.HasPrefix(tail, "/") {
		return pr(p)
	}
	if tail == "" {
		return sf("document %d (%s)", n+1, pr(p))
	}
	return sf("%s in document %d (%s)", pr(placeWords(tail)), n+1, pr(p))
}

// importBaseHide hides an import base's stored copy (POST /import-base-revisions/{id}/hides,
// warden, human only; persistence-api.md §3.2.1). The server is given no value and reads no document.
func (e *env) importBaseHide(args []string) error {
	var reason given
	var rf repeatFlags
	pos, err := e.parse("import-base hide", args, 1, func(fs *flag.FlagSet) {
		fs.Var(&reason, "reason", "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(reason.v)) == 0 || len(reason.v) > 1024 {
		return usageError{errors.New("--reason: give a reason of 1 to 1024 bytes, and never the value itself; nothing was sent")}
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(apitypes.ReasonInput{Reason: reason.v})
	path := "/import-base-revisions/" + url.PathEscape(pos[0])
	return e.write(&client.Write{Method: http.MethodPost, Path: path + "/hides", Body: body, Repeat: rp, HumanOnly: true,
		// No command reads the summary alone: the hide's act names the revision. Every page, since the
		// list is oldest first.
		Check: "act list --all",
		Read: func(c *client.Client) (string, error) {
			var x apitypes.ImportBaseSummary
			err := getJSON(c, path, &x)
			return sf("GET /api/v1%s shows hidden %t", path, x.Hidden != nil), err
		}},
		func(c *client.Client, r *client.Response) ([]string, error) {
			var x apitypes.CopyHideBody
			if err := json.Unmarshal(r.Body, &x); err != nil {
				return nil, err
			}
			e.preload(c, x.Principal)
			return []string{client.HiddenCopy,
				sf("Recorded by %s (%s): import base %s, act %s.", e.who(x.Principal), x.Role, x.Revision, x.Act)}, nil
		})
}

// importBaseDocument shows an import base's stored document (GET
// /import-base-revisions/{id}/document, author, human only; the server answers any author for an
// import read from a node, and for a file import only the author who made it and continued its
// review, and of a hidden copy only those of them who are warden) the way import review shows a review
// (client-contracts.md §11.3): only when standard input and output are a terminal, through the
// in-process pager, after the protected-review notice, with no -o json, yaml, save or export form,
// no override and no marks prompt. A refusal of the server is shown as it comes and prints no body.
// The text is held in memory only.
func (e *env) importBaseDocument(args []string) (err error) {
	pos, err := e.parse("import-base document", args, 1, nil)
	if err != nil {
		return err
	}
	if err := protectedOn(runtime.GOOS); err != nil {
		return err
	}
	out := e.rawFile()
	switch {
	case e.output != "table":
		return usageError{errors.New("import-base document has no -o json or yaml form: it shows the document on a terminal only; nothing was read")}
	case e.noInput || e.tokenStdin:
		return usageError{errors.New("import-base document reads keys from the terminal on standard input, so it takes neither --no-input nor --token-stdin; nothing was read")}
	case out == nil || !isTerminal(out) || !isTerminal(stdin):
		return usageError{errors.New("import-base document shows the document only when standard input and standard output are a terminal, with no override; nothing was read or written")}
	}
	rows, cols, err := screenSize(out, "import-base document")
	if err != nil {
		return err
	}
	ibr := pos[0]
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Save()) }()
	// GET /server checks the server's revision on the context's use (§7 item 3) before the document
	// is read.
	if _, _, err := c.Server(); err != nil {
		return err
	}
	r, err := c.Get("/import-base-revisions/" + url.PathEscape(ibr) + "/document")
	if err != nil {
		return err
	}
	var d apitypes.ImportBaseDocument
	err = json.Unmarshal(r.Body, &d)
	clear(r.Body)
	if err != nil {
		return fmt.Errorf("GET /api/v1/import-base-revisions/%s/document cannot be read: %w", url.PathEscape(ibr), err)
	}
	if _, err := fmt.Fprintln(out, reviewNotice); err != nil {
		return outputFailed{err} // the raw file is beneath the table guard, which would have tagged it
	}
	return e.pager(out, strings.Split(strings.TrimSuffix(d.Document, "\n"), "\n"), rows, cols)
}

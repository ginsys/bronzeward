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

// importBaseCmd is the import-base noun: document and hide.
func (e *env) importBaseCmd(args []string) error {
	v, rest, err := e.verb("import-base", args, verbsOf("import-base")...)
	if err != nil {
		return err
	}
	if v == "hide" {
		return e.importBaseHide(rest)
	}
	return e.importBaseDocument(rest)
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

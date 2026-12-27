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
	"text/tabwriter"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// These are the stored grant commands (ginsys/bronzeward#1346; persistence-api.md §10.6): grant create, list,
// show and revoke. The server judges roles, scopes and refusals; the client shows people and clusters by name,
// asks before each write and prints what was recorded.

func (e *env) grantCmd(args []string) error {
	v, rest, err := e.verb("grant", args, verbsOf("grant")...)
	if err != nil {
		return err
	}
	switch v {
	case "list":
		return e.grantList(rest)
	case "show":
		return e.grantShow(rest)
	case "create":
		return e.grantCreate(rest)
	}
	return e.grantRevoke(rest)
}

// heldOn is where a role is held: the whole installation, or the named clusters. It follows "on".
func heldOn(installation bool, clusters []string) string {
	switch {
	case installation:
		return "the whole installation"
	case len(clusters) == 1:
		return "cluster " + clusters[0]
	}
	return "clusters " + strings.Join(clusters, ", ")
}

// grantClusters are the identifiers of g's clusters, none for an installation-wide grant.
func grantClusters(g *apitypes.GrantBody) []string {
	if g.Clusters == nil {
		return nil
	}
	return *g.Clusters
}

// grantScope is g's scope with its clusters by name.
func grantScope(n *ruleNames, g *apitypes.GrantBody) string {
	var names []string
	for _, cl := range grantClusters(g) {
		names = append(names, n.cluster(cl))
	}
	return heldOn(g.Installation, names)
}

// grantState is a grant's state as shown; one this client does not know is shown as received.
func grantState(s apitypes.GrantBodyState) string {
	switch s {
	case "active":
		return "Active"
	case "revoked":
		return "Revoked"
	case "subject-revoked":
		return "Subject revoked"
	case "earlier-epoch":
		return "Earlier epoch"
	}
	return string(s)
}

// grantPeople are the principals a grant names.
func grantPeople(g *apitypes.GrantBody) []string {
	ids := []string{g.Principal, g.GrantedBy}
	if g.End != nil {
		ids = append(ids, g.End.RevokedBy)
	}
	return ids
}

// grantLines is a grant as labelled lines: grant show, and what grant revoke asks about. Each cell is
// escaped as it is built, so the tabs between the columns are the only control characters.
func grantLines(n *ruleNames, g *apitypes.GrantBody) []string {
	n.people(grantPeople(g)...)
	by := n.person(g.GrantedBy)
	if g.GrantedRole == nil {
		by += ", with the server's grant-admin tool"
	} else {
		by += " (" + *g.GrantedRole + ")"
	}
	end := "none"
	if x := g.End; x != nil {
		end = fmt.Sprintf("by %s (%s), %s: %s", n.person(x.RevokedBy), x.Role, minute(x.At), x.Reason)
	}
	state := grantState(g.State)
	if g.State == apitypes.GrantBodyStateEarlierEpoch {
		state += ": ended by a recovery entry of an earlier version"
	}
	lines := []string{
		sf("Grant %s", g.Id),
		sf("  State\t%s", state),
		sf("  Person\t%s", n.person(g.Principal)),
		sf("  Role\t%s", string(g.Role)),
		sf("  Scope\t%s", grantScope(n, g)),
		sf("  Reason\t%s", g.Reason),
		sf("  Granted by\t%s", by),
		sf("  Granted\t%s", minute(g.At)),
		sf("  Epoch\t%s", g.Epoch),
		sf("  End\t%s", end),
		"Identifiers",
		sf("  Grant\t%s", g.Id),
		sf("  Person\t%s", g.Principal),
	}
	if ids := grantClusters(g); len(ids) > 0 {
		lines = append(lines, sf("  Clusters\t%s", strings.Join(ids, ", ")))
	}
	lines = append(lines, sf("  Granted by\t%s, act %s", g.GrantedBy, g.Act))
	if x := g.End; x != nil {
		lines = append(lines, sf("  Revoked by\t%s, act %s", x.RevokedBy, x.Act))
	}
	return lines
}

// grantList is grant list [--state]: one page unless --all, in the server's order.
func (e *env) grantList(args []string) error {
	var l listing
	var state string
	if _, err := e.paged("grant list", args, 0, &l, filters(map[string]*string{"state": &state})); err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		q := url.Values{}
		if state != "" {
			q.Set("state", state)
		}
		raw, items, next, err := l.read(c, "/grants", q, nil)
		if err != nil {
			return err
		}
		grants, err := decode[apitypes.GrantBody](c, items...)
		if err != nil {
			return err
		}
		var rows []string
		if e.output == "table" {
			moves := c.EpochMoves()
			n := e.newRuleNames(c, c.GetOnce)
			var people []string
			for i := range grants {
				people = append(people, grants[i].Principal)
			}
			n.people(people...)
			for i := range grants {
				g := &grants[i]
				rows = append(rows, sf("%s\t%s\t%s\t%s\t%s\t%s", grantState(g.State), string(g.Role), n.person(g.Principal), grantScope(n, g), g.Reason, g.Id))
			}
			// The states were read before the names: across an epoch change they no longer hold.
			if c.EpochMoves() != moves {
				return errors.New("the epoch changed while the grants were read; nothing is shown. List them again with: " + c.Context.Command("grant list"))
			}
		}
		return e.emit(raw, func(w *tabwriter.Writer) {
			switch {
			case len(grants) == 0 && (next != "" || l.cursor != ""):
				fmt.Fprintln(w, "None on this page.")
			case len(grants) == 0:
				fmt.Fprintln(w, "None found.")
			default:
				fmt.Fprintln(w, "STATE\tROLE\tPERSON\tSCOPE\tREASON\tGRANT")
			}
			printLines(w, rows)
			more(w, next)
		})
	})
}

// grantShow is grant show <grant>: every field as a labelled line.
func (e *env) grantShow(args []string) error {
	pos, err := e.parse("grant show", args, 1, nil)
	if err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		r, err := c.Get("/grants/" + url.PathEscape(pos[0]))
		if err != nil {
			return err
		}
		v, err := decode[apitypes.GrantBody](c, r.Body)
		if err != nil {
			return err
		}
		var lines []string
		if e.output == "table" {
			var change string
			if lines, change = snapshot(c, r, func() []string { return grantLines(e.newRuleNames(c, c.GetOnce), &v[0]) }); change != "" {
				return ef("%s while the grant was read; nothing is shown. Read it again with: %s", change, c.Context.Command("grant show "+client.ShellWord(pos[0])))
			}
		}
		return e.emit(r.Body, func(w *tabwriter.Writer) { printLines(w, lines) })
	})
}

// grantCreate is grant create: the grant as it will be asked for goes to standard error, then one question.
// A person is named by issuer and subject, the one form the route takes; a cluster by name or identifier.
func (e *env) grantCreate(args []string) error {
	var iss, sub, role string
	var installation bool
	var clusters repeated
	var reason given
	var rf repeatFlags
	if _, err := e.parse("grant create", args, 0, func(fs *flag.FlagSet) {
		fs.StringVar(&iss, "iss", "", "")
		fs.StringVar(&sub, "sub", "", "")
		fs.StringVar(&role, "role", "", "")
		fs.BoolVar(&installation, "installation", false, "")
		fs.Var(&clusters, "cluster", "")
		fs.Var(&reason, "reason", "")
		rf.flags(fs)
	}); err != nil {
		return err
	}
	switch {
	case iss == "" || sub == "" || role == "":
		return usageError{errors.New("give --iss, --sub and --role; nothing was sent")}
	case installation == (len(clusters) > 0):
		return usageError{errors.New("give --installation or --cluster, one of the two; nothing was sent")}
	case unconfirmable("", iss, sub) != "":
		// As identity revoke: what the question names must be what is sent.
		return usageError{errors.New("The " + unconfirmable("", iss, sub) + " holds a character that cannot be confirmed here. Only plain letters, digits and signs are accepted, with no space at the start or end.")}
	}
	if err := ruleReason(reason.v); err != nil {
		return err
	}
	if e.noInput {
		return notConfirmed{errors.New("grant create asks for your y, which --no-input forbids; nothing was sent")}
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	// A name resolved now can stand for another cluster than the first send took (§8.4 item 4).
	if rp != nil && slices.ContainsFunc(clusters, func(ref string) bool { return !isClusterID(ref) }) {
		return usageError{errors.New("a repeat of grant create gives each cluster by identifier, as the outcome-unknown block printed them; nothing was sent")}
	}
	w := &client.Write{Method: http.MethodPost, Path: "/grants", Repeat: rp, HumanOnly: true, Check: "grant list --all"}
	ask := func(c *client.Client) error {
		if err := serverRead(c); err != nil {
			return err
		}
		moves := c.EpochMoves()
		var ids, names, again []string
		for _, ref := range clusters {
			cl, _, err := clusterByRef(c, ref)
			if err != nil {
				return err
			}
			name := cl.Name
			if ref == cl.Id { // given by identifier: named with it, so that two of one name are told apart
				name += " (" + cl.Id + ")"
			}
			ids, names, again = append(ids, cl.Id), append(names, name), append(again, cl.Id)
		}
		if c.EpochMoves() != moves {
			return notConfirmed{errors.New("the epoch changed while the clusters were read, so nothing is shown and nothing was sent; run the command again")}
		}
		if len(again) > 0 {
			e.typed.set("cluster", again...)
		}
		in := apitypes.GrantInput{Subject: apitypes.GrantSubject{Issuer: iss, Subject: sub}, Role: apitypes.GrantInputRole(role), Reason: reason.v}
		if installation {
			in.Installation = &installation
		} else {
			in.Clusters = &ids
		}
		var err error
		if w.Body, err = json.Marshal(in); err != nil {
			return err
		}
		if err := e.showAsked([]string{
			sf("Grant %s to the subject %s of the issuer %s on %s.", role, client.ShellWord(sub), client.ShellWord(iss), heldOn(installation, names)),
			sf("Reason: %s", reason.v),
		}); err != nil {
			return err
		}
		w.ReadsFrom(c)
		return e.confirmWrite(c, w, "Grant it?")
	}
	return e.writeAfter(ask, w, func(c *client.Client, r *client.Response) ([]string, error) {
		var g apitypes.GrantBody
		if err := json.Unmarshal(r.Body, &g); err != nil || e.output != "table" {
			return nil, err
		}
		n := e.newRuleNames(c, c.GetOnce)
		n.people(g.Principal, g.GrantedBy)
		by := n.person(g.GrantedBy)
		if g.GrantedRole != nil {
			by += " (" + *g.GrantedRole + ")"
		}
		return []string{sf("Granted: %s holds %s on %s, by grant %s, recorded by %s, act %s.",
			n.person(g.Principal), string(g.Role), grantScope(n, &g), g.Id, by, g.Act)}, nil
	})
}

const revokeGrantSentence = "This records the grant's end, by you. The roles another grant or a group mapping gives are not touched."

// revokeAsked is what grant revoke says will be recorded, after the grant's own lines. A warden or admin
// grant takes its subject's standing approval rules with it (§10.6 "A revoked grant ends the subject's rules").
func revokeAsked(n *ruleNames, g *apitypes.GrantBody, reason string) []string {
	lines := []string{sf("Reason for the revocation: %s", reason), revokeGrantSentence}
	if g.Role != "warden" && g.Role != "admin" {
		return lines
	}
	where := "every cluster"
	if !g.Installation {
		where = grantScope(n, g)
	}
	return append(lines, sf("Revoking this %s grant also ends each standing approval rule this person wrote, "+
		"unexpired and not yet ended, on %s, even where a group mapping or another grant still gives the role.", string(g.Role), where))
}

// grantRevoke is grant revoke <grant> --reason: the grant and what its end records go to standard error, then
// one question. A grant that gives nothing already is not asked about on a first send; a repeat is sent, since
// the attempt it repeats may be what ended it.
func (e *env) grantRevoke(args []string) (err error) {
	var reason given
	var rf repeatFlags
	pos, err := e.parse("grant revoke", args, 1, func(fs *flag.FlagSet) {
		fs.Var(&reason, "reason", "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	if err := ruleReason(reason.v); err != nil {
		return err
	}
	if e.noInput {
		return notConfirmed{errors.New("grant revoke asks for your y, which --no-input forbids; nothing was sent")}
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	path := "/grants/" + url.PathEscape(pos[0])
	body, _ := json.Marshal(apitypes.ReasonInput{Reason: reason.v})
	w := &client.Write{Method: http.MethodPost, Path: path + "/revocations", Body: body, Repeat: rp, HumanOnly: true,
		Check: "grant show " + client.ShellWord(pos[0]),
		Read: func(c *client.Client) (string, error) {
			var now apitypes.GrantBody
			err := getJSON(c, path, &now)
			return sf("GET /api/v1%s shows state %s", path, string(now.State)), err
		}}
	ask := func(c *client.Client) error {
		if err := serverRead(c); err != nil {
			return err
		}
		r, err := c.Get(path)
		if err != nil {
			return err
		}
		v, err := decode[apitypes.GrantBody](c, r.Body)
		if err != nil {
			return err
		}
		g := &v[0]
		if g.Id != pos[0] {
			return ef("GET /api/v1%s answered grant %s; nothing is shown and nothing was sent", path, g.Id)
		}
		lines, change := snapshot(c, r, func() []string {
			n := e.newRuleNames(c, c.GetOnce)
			return append(grantLines(n, g), revokeAsked(n, g, reason.v)...)
		})
		if change != "" {
			return notConfirmed{ef("%s while the grant was read; nothing is shown and nothing was sent", change)}
		}
		if rp == nil && (g.State == "revoked" || g.State == "earlier-epoch") {
			return ef("This grant reads %s: there is nothing to revoke. Nothing was sent.", strings.ToLower(grantState(g.State)))
		}
		if err := e.showAsked(lines); err != nil {
			return err
		}
		w.ReadsFrom(c)
		return e.confirmWrite(c, w, "Revoke it?")
	}
	return e.writeWith(c, ask, w, func(c *client.Client, r *client.Response) ([]string, error) {
		var x apitypes.GrantRevocationBody
		if err := json.Unmarshal(r.Body, &x); err != nil || e.output != "table" {
			return nil, err
		}
		by := e.newRuleNames(c, c.GetOnce).person(x.RevokedBy)
		return []string{sf("Revocation of grant %s recorded by %s (%s), act %s.", x.Grant, by, x.Role, x.Act), sf("Reason: %s", x.Reason)}, nil
	})
}

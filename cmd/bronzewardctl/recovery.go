package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// recoveryCmd is recovery status, enter, exit, scope-account, account, takeover, resolve, mark and
// release (#361, #362; operator-experience.md §5.9, §10). There is no retry, no "mark successful"
// and no batch form (T37): any other verb is unknown.
func (e *env) recoveryCmd(args []string) error {
	v, rest, err := e.verb("recovery", args, verbsOf("recovery")...)
	if err != nil {
		return err
	}
	return map[string]func([]string) error{"status": e.recoveryStatus, "enter": e.recoveryEnter, "exit": e.recoveryExit,
		"scope-account": e.recoveryScopeAccount, "account": e.recoveryAccount, "takeover": e.recoveryTakeover,
		"resolve": e.recoveryResolve, "mark": e.recoveryMark, "release": e.recoveryRelease}[v](rest)
}

// recoveryStatus is T31: GET /recovery with the start mode GET /server showed, and one row per scope
// in recovery with its next step.
func (e *env) recoveryStatus(args []string) error {
	if _, err := e.parse("recovery status", args, 0, nil); err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		r, err := c.Get("/recovery")
		if err != nil {
			return err
		}
		recs, err := decode[apitypes.RecoveryBody](c, r.Body)
		if err != nil {
			return err
		}
		rec, released := recs[0], 0
		var rows []string
		for _, s := range rec.Scopes {
			if s.State == "normal" {
				continue
			}
			if s.State == "released" {
				released++
			}
			if e.output == "json" || e.output == "yaml" {
				continue // those formats print the answer as it came and need no next step
			}
			rows = append(rows, client.Printable(s.Machine)+"\t"+client.Printable(string(s.State))+"\t"+serversStep(c, s))
		}
		// The names are read before the epoch check, so a restore that a names read sees is seen too.
		if rec.Entry != nil {
			e.preload(c, rec.Entry.EnteredBy)
		}
		if rec.Exit != nil {
			e.preload(c, rec.Exit.ExitedBy)
		}
		// A next-step or names read saw a new entry: the snapshot above is stale and could advise a
		// release that the entry has reset. A move and a move back leave the same epoch, so the moves
		// are counted too, as snapshot does.
		if now := c.Context.LastEpoch; now != "" && now != rec.Epoch {
			return fmt.Errorf("the epoch changed from %s to %s while the next steps were read; nothing is shown. Read it again with: %s",
				client.ShellWord(rec.Epoch), client.ShellWord(now), c.Context.Command("recovery status"))
		} else if c.EpochMoves() != r.Moves {
			return fmt.Errorf("the epoch changed from %s and changed back while the next steps were read; nothing is shown. Read it again with: %s",
				client.ShellWord(rec.Epoch), c.Context.Command("recovery status"))
		}
		return e.emit(r.Body, func(w *tabwriter.Writer) {
			fmt.Fprintf(w, "Epoch\t%s\n", client.Printable(rec.Epoch))
			fmt.Fprintf(w, "Recovery mode\t%s\n", map[bool]string{true: "on", false: "off"}[rec.RecoveryMode])
			fmt.Fprintf(w, "Start mode\t%s (GET /server)\n", client.ShownStartMode(c.Context.StartMode))
			if en := rec.Entry; en != nil {
				fmt.Fprintf(w, "Entered\t%s by %s: %s\n", when(en.EnteredAt), client.Printable(e.who(en.EnteredBy)), client.Printable(en.Reason))
				fmt.Fprintf(w, "Restore stopped\t%s\n", when(en.StoppedAt))
				fmt.Fprintf(w, "Restored\t%s\n", restoredList(en.Restored))
			}
			if x := rec.Exit; x != nil {
				by := client.Printable(e.who(x.ExitedBy))
				if x.Automatic != nil && *x.Automatic {
					by = "the server, on the recovery entry of " + by
				}
				fmt.Fprintf(w, "Exited\t%s by %s (act %s)\n", when(x.At), by, client.Printable(x.Act))
			}
			if v := rec.Automatic; v != nil {
				fmt.Fprintf(w, "Server\t%s\n", client.Printable(v.Reason))
			}
			if rec.Entry != nil && rec.Exit != nil && slices.ContainsFunc(rec.Entry.Restored, func(b apitypes.RestoredBackup) bool {
				return b.Family == "database"
			}) {
				defer fmt.Fprintln(w, "\nA machine you added after the moment you restored to is not here: add it again.")
			}
			if len(rows) == 0 {
				fmt.Fprintln(w, "Scopes\tnone in recovery")
				return
			}
			fmt.Fprintln(w, "\nMACHINE\tSCOPE STATE\tNEXT")
			for _, row := range rows {
				fmt.Fprintln(w, row)
			}
			if released == len(rows) && rec.RecoveryMode && (rec.Automatic == nil || rec.Automatic.Status == "by-hand") {
				fmt.Fprintf(w, "\nEvery scope is released: %s leaves recovery mode.\n", c.Context.Command("recovery exit"))
			}
		})
	})
}

// serversStep is where the server's release of scope s stands (execution-recovery.md §7.7), and a
// person's next step where the server leaves the scope to one. A server that says neither, or a
// released scope, shows the person's step.
func serversStep(c *client.Client, s apitypes.RecoveryScope) string {
	v := s.Automatic
	if v == nil {
		return nextStep(c, s)
	}
	reason := client.Printable(v.Reason)
	switch v.Status {
	case "waiting":
		if v.Until != nil {
			reason += ", not before " + when(*v.Until)
		}
		return "the server goes on by itself: " + reason
	case "by-hand":
		return "by hand: " + reason + "; " + nextStep(c, s)
	}
	return "not known: " + reason
}

// nextStep is T31's next step for a scope in state s.State, with the reads it needs: the holding
// operation of an unresolved scope, and the last mark of a blocked one. A failed read names the
// command that shows it.
func nextStep(c *client.Client, s apitypes.RecoveryScope) string {
	m, x := client.ShellWord(s.Machine), c.Context
	mark := x.Command("recovery mark " + m)
	timeline := x.Command("machine timeline " + m)
	switch s.State {
	case "pre-restore-unaccounted":
		return "account the scope: " + x.Command("recovery scope-account "+m)
	case "ready":
		return "release: " + x.Command("recovery release "+m)
	case "released":
		return "none"
	case "unresolved":
		items, err := c.List("/operations?" + url.Values{"machine": {s.Machine}, "state": {"unresolved"}}.Encode())
		ops, derr := decode[apitypes.OperationBody](c, items...)
		if err != nil || derr != nil {
			return "an operation holds it: " + x.Command("operation list --machine "+m)
		}
		if len(ops) == 0 {
			// A cancelled or classified operation updates itself, not the scope: it stays unresolved
			// until it is marked again.
			return "no unresolved operation holds it now: " + mark
		}
		r, err := c.Get("/operations/" + url.PathEscape(ops[0].Id))
		var op apitypes.OperationBody
		if err != nil || json.Unmarshal(r.Body, &op) != nil {
			return "operation " + client.Printable(ops[0].Id) + " holds it: " + x.Command("operation show "+client.ShellWord(ops[0].Id))
		}
		if op.Attempts != nil && len(*op.Attempts) > 0 {
			return "operation " + client.Printable(op.Id) + " holds it, with an attempt: classified after the normal restart, then " + mark
		}
		return "operation " + client.Printable(op.Id) + " holds it, with no attempt: " + x.Command("recovery resolve "+client.ShellWord(op.Id))
	case "blocked":
		// Newest first, page by page, until the scope's latest move to blocked: later observations can
		// push it past the first page. A bound on the pages ends in the command that shows the history.
		path, cursor := "/machines/"+url.PathEscape(s.Machine)+"/timeline?order=newest&limit=100", ""
		for range 20 {
			pg, err := c.Page(path, cursor)
			var entries []apitypes.TimelineEntry
			if err == nil {
				entries, err = decode[apitypes.TimelineEntry](c, pg.Items...)
			}
			if err != nil {
				return "see " + timeline + ", then " + mark
			}
			for _, t := range entries {
				entry, _ := t.Entry.(map[string]any)
				if t.Kind != "scope-state" || entry["to"] != "blocked" {
					continue
				}
				var missing []string
				for _, v := range asList(entry["missing"]) {
					missing = append(missing, client.Printable(fmt.Sprint(v)))
				}
				if entry["cause"] != "restoration-mark" || len(missing) == 0 {
					return "not marked since it was blocked: " + mark
				}
				return "missing " + strings.Join(missing, ", ") + ": then " + mark + " again, or a new release for a lost key version"
			}
			if cursor = pg.Next; cursor == "" {
				return "not marked since it was blocked: " + mark
			}
		}
		return "see " + timeline + ", then " + mark
	}
	return "see " + timeline
}

func asList(v any) []any { l, _ := v.([]any); return l }

// shownIDs is count of ids a server named, each escaped as a value.
func shownIDs(ids []string) string {
	shown := make([]string, len(ids))
	for i, id := range ids {
		shown[i] = client.Printable(id)
	}
	return count(shown)
}

func restoredList(rs []apitypes.RestoredBackup) string {
	var s []string
	for _, b := range rs {
		s = append(s, fmt.Sprintf("%s backup %s taken at %s", client.Printable(string(b.Family)), client.Printable(b.Backup), when(b.TakenAt)))
	}
	return strings.Join(s, "; ")
}

// restoredFlag is --restored family=<f>,backup=<id>,taken-at=<time>, given once per family.
type restoredFlag []apitypes.RestoredBackup

func (r *restoredFlag) String() string { return "" }

func (r *restoredFlag) Set(s string) error {
	var b apitypes.RestoredBackup
	for _, kv := range strings.Split(s, ",") {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "family":
			b.Family = apitypes.RestoredBackupFamily(v)
		case "backup":
			b.Backup = v
		case "taken-at":
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return errors.New("taken-at: give an RFC 3339 time, such as 2026-11-01T08:30:00Z")
			}
			b.TakenAt = t
		default:
			return fmt.Errorf("\"%s\": give family=<f>,backup=<id>,taken-at=<time>", client.Quoted(kv))
		}
	}
	if b.Family == "" || b.Backup == "" || b.TakenAt.IsZero() {
		return errors.New("give family, backup and taken-at, all three")
	}
	*r = append(*r, b)
	return nil
}

// factsFlag is --fact name=value, given once per fact.
type factsFlag map[string]string

func (f *factsFlag) String() string { return "" }

func (f *factsFlag) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return errors.New("give name=value")
	}
	if *f == nil {
		*f = factsFlag{}
	}
	(*f)[k] = v
	return nil
}

// entryRepeat is T10's repeat of the recovery entry: its key and principal, never an epoch, since
// the entry is sent without one (client-contracts.md §8.4 items 3 and 4).
func (r *repeatFlags) entryRepeat() (*client.Repeat, error) {
	for name, g := range map[string]given{"idempotency-key": r.key, "expect-principal": r.principal} {
		if g.set && g.v == "" {
			return nil, usageError{fmt.Errorf("--%s was given an empty value: give it as printed; nothing was sent", name)}
		}
	}
	switch {
	case r.epoch.set || r.ifMatch.set:
		return nil, usageError{errors.New("the recovery entry is sent without an epoch or If-Match, so its repeat takes only --idempotency-key and --expect-principal; nothing was sent")}
	case !r.key.set && !r.principal.set:
		return nil, nil
	case !r.key.set || !r.principal.set:
		return nil, usageError{errors.New("a repeat needs --idempotency-key and --expect-principal, each as the outcome-unknown block printed it; nothing was sent")}
	case !client.KeyShape.MatchString(r.key.v):
		return nil, usageError{errors.New("--idempotency-key: give the key as printed, 16 to 128 of A-Z, a-z, 0-9, - and _; nothing was sent")}
	}
	return &client.Repeat{Key: r.key.v, Principal: r.principal.v}, nil
}

// recoveryEnter is T32's entry (POST /recovery/entries, admin, human only, served by a
// recovery start only). It states the entry's effects, then sends it only on a y; there is no --yes.
func (e *env) recoveryEnter(args []string) error {
	var in apitypes.EntryRequest
	var restored restoredFlag
	var stopped string
	var rf repeatFlags
	if _, err := e.parse("recovery enter", args, 0, func(fs *flag.FlagSet) {
		fs.Var(&restored, "restored", "")
		fs.StringVar(&stopped, "stopped-at", "", "")
		fs.StringVar(&in.Reason, "reason", "", "")
		rf.flags(fs)
	}); err != nil {
		return err
	}
	t, err := time.Parse(time.RFC3339, stopped)
	switch {
	case len(restored) == 0 || len(restored) > 3:
		return usageError{errors.New("give --restored once per restored family, one to three times")}
	case err != nil:
		return usageError{errors.New("--stopped-at: give the time the restore stopped writes, in RFC 3339, such as 2026-11-01T08:30:00Z")}
	case strings.TrimSpace(in.Reason) == "":
		return usageError{errors.New("give --reason")}
	case e.noInput:
		return notConfirmed{errors.New("recovery enter asks for a y, which --no-input forbids; nothing was sent")}
	}
	rp, err := rf.entryRepeat()
	if err != nil {
		return err
	}
	in.Restored, in.StoppedAt = restored, t
	body, _ := json.Marshal(in)
	w := &client.Write{Method: http.MethodPost, Path: "/recovery/entries", Body: body, HumanOnly: true, Entry: true,
		Repeat: rp, Check: "recovery status", Read: recoveryEntryRead}
	confirm := func(c *client.Client) error {
		fmt.Fprintf(e.err, "Recovery entry in %s\n  restored:   %s\n  stopped at: %s\n  reason:     %s\n", c.Context.Where(), restoredList(restored), when(t), client.Printable(in.Reason))
		fmt.Fprint(e.err, "The entry mints a new epoch: every other client's pending write is refused.\n"+
			"It marks every machine's scope pre-restore-unaccounted.\n"+
			"It takes over every non-terminal apply-config operation as unresolved, and ends the running import and publish jobs.\n"+
			"The server then releases each machine that passes every check, which takes several minutes; each other machine is yours to account, mark and release.\n"+
			"Once every machine is released, recovery mode ends by itself.\n"+
			"First, if you restored the database: put everybody removed after the moment you restored to in auth.deniedSubjects and restart the recovery instance, because the restore forgot those revocations.\n")
		return e.confirmWrite(c, w, "Enter recovery in "+c.Context.Where()+"?")
	}
	return e.writeAfter(confirm, w, func(c *client.Client, resp *client.Response) ([]string, error) {
		var x apitypes.EntryBody
		err := json.Unmarshal(resp.Body, &x)
		return []string{fmt.Sprintf("Recovery mode entered (act %s). Epoch %s, was %s.", client.Printable(x.Act), client.Printable(x.Epoch), client.Printable(x.PreviousEpoch)),
			fmt.Sprintf("Scopes marked pre-restore-unaccounted: %d machines. Apply-config operations taken over: %s.", x.Machines, shownIDs(x.Operations)),
			"Restart the server normally when ready; recovery mode continues.",
			"Next: " + c.Context.Command("recovery status") + "."}, err
	})
}

// recoveryRead is what GET /recovery shows after an exit of unknown outcome.
func recoveryRead(c *client.Client) (string, error) { return readRecovery(c, true) }

// recoveryEntryRead is the same for the entry, whose block prints no epoch (REC-04).
func recoveryEntryRead(c *client.Client) (string, error) { return readRecovery(c, false) }

func readRecovery(c *client.Client, epoch bool) (string, error) {
	r, err := c.Get("/recovery")
	if err != nil {
		return "", err
	}
	var x apitypes.RecoveryBody
	err = json.Unmarshal(r.Body, &x)
	s := fmt.Sprintf("GET /api/v1/recovery shows recovery mode %t", x.RecoveryMode)
	if epoch {
		s = fmt.Sprintf("GET /api/v1/recovery shows epoch %s, recovery mode %t", client.Printable(x.Epoch), x.RecoveryMode)
	}
	if x.Entry != nil {
		s += ", entered at " + when(x.Entry.EnteredAt) + " by " + client.Printable(x.Entry.EnteredBy)
	}
	if x.Exit != nil {
		s += ", exited at " + when(x.Exit.At)
	}
	return s, err
}

// recoveryExit is T32's exit (POST /recovery/exits, admin, human only). The server
// refuses it while a scope is not released and names the first one.
func (e *env) recoveryExit(args []string) error {
	var facts factsFlag
	var rf repeatFlags
	if _, err := e.parse("recovery exit", args, 0, func(fs *flag.FlagSet) {
		fs.Var(&facts, "fact", "")
		rf.flags(fs)
	}); err != nil {
		return err
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	in := apitypes.ExitRequest{}
	if facts != nil {
		in.Facts = (*map[string]string)(&facts)
	}
	body, _ := json.Marshal(in)
	err = e.write(&client.Write{Method: http.MethodPost, Path: "/recovery/exits", Body: body, HumanOnly: true, Repeat: rp,
		Check: "recovery status", Read: recoveryRead}, func(_ *client.Client, resp *client.Response) ([]string, error) {
		var x apitypes.ExitBody
		err := json.Unmarshal(resp.Body, &x)
		return []string{fmt.Sprintf("Recovery mode left (act %s) in epoch %s.", client.Printable(x.Act), client.Printable(x.Epoch)),
			"Scopes returned to normal: " + shownIDs(x.Scopes) + "."}, err
	})
	var p *client.Problem
	if errors.As(err, &p) && p.Code() == "conflict" && p.Doc["machine"] != nil {
		return &client.Blocked{Err: err, More: []string{fmt.Sprintf("The first scope not released: machine %s, %s. Its next step: %s.",
			client.ShellWord(fmt.Sprint(p.Doc["machine"])), client.ShellWord(fmt.Sprint(p.Doc["scope"])), p.Context.Command("recovery status"))}}
	}
	return err
}

// confirmable is what identity revoke confirms: printable ASCII with no space at either edge. An allow list, so an
// invisible, look-alike or non-ASCII character, a control character, a byte that is not UTF-8 and a space the question
// cannot show cannot reach a confirmation by construction: for every value that passes, the text printed between the
// quotes of the question is the value a y sends. An OpenID Connect subject is ASCII by definition (OIDC Core, ID Token;
// recalled, not read), the identity is our own idn_ identifier and the issuer must be the configured one.
var confirmable = regexp.MustCompile(`^[\x21-\x7e]([\x20-\x7e]*[\x21-\x7e])?$`)

// unconfirmable names the first of the identity, the issuer and the subject that is given and is not confirmable, or "".
func unconfirmable(identity, iss, sub string) string {
	for _, f := range []struct{ name, v string }{{"identity", identity}, {"issuer", iss}, {"subject", sub}} {
		if f.v != "" && !confirmable.MatchString(f.v) {
			return f.name
		}
	}
	return ""
}

// identityCmd is identity revoke, T36 (POST /identity-revocations, admin, human only).
func (e *env) identityCmd(args []string) error {
	_, rest, err := e.verb("identity", args, verbsOf("identity")...)
	if err != nil {
		return err
	}
	var in apitypes.RevocationInput
	var identity, iss, sub string
	var rf repeatFlags
	if _, err := e.parse("identity revoke", rest, 0, func(fs *flag.FlagSet) {
		fs.StringVar(&identity, "identity", "", "")
		fs.StringVar(&iss, "iss", "", "")
		fs.StringVar(&sub, "sub", "", "")
		fs.StringVar(&in.Reason, "reason", "", "")
		rf.flags(fs)
	}); err != nil {
		return err
	}
	// What the question names: the identity, or the subject and its issuer, each as given.
	named := "the identity " + client.ShellWord(identity)
	switch {
	case identity != "" && (iss != "" || sub != ""), identity == "" && (iss == "" || sub == ""):
		return usageError{errors.New("name the identity with --identity, or with --iss and --sub, not both")}
	case strings.TrimSpace(in.Reason) == "":
		return usageError{errors.New("give --reason")}
	case unconfirmable(identity, iss, sub) != "":
		// Refused, never trimmed or escaped, so the value sent stays the one named in the question; the server acts on a
		// value as typed (a padded subject records a new human and revokes that one, leaving the real one active).
		return usageError{errors.New("The " + unconfirmable(identity, iss, sub) + " holds a character that cannot be confirmed here. Only plain letters, digits and signs are accepted, with no space at the start or end.")}
	case e.noInput:
		return notConfirmed{errors.New("identity revoke asks for a y, which --no-input forbids; nothing was sent")}
	case identity != "":
		in.Identity = &identity
	default:
		in.Iss, in.Sub = &iss, &sub
		named = "the subject " + client.ShellWord(sub) + " of the issuer " + client.ShellWord(iss)
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(in)
	w := &client.Write{Method: http.MethodPost, Path: "/identity-revocations", Body: body, HumanOnly: true, Repeat: rp, Check: "act list --all"}
	confirm := func(c *client.Client) error {
		fmt.Fprintf(e.err, "Revoking %s in %s. Reason: %s\n", named, c.Context.Where(), client.Printable(in.Reason))
		fmt.Fprint(e.err, "A revocation is permanent: no command undoes it.\n"+
			"It adds no auth.deniedSubjects entry and reissues no token, and a restore of the database can erase it.\n"+
			"Administrator steps (operator guide, recovery): first add the subject to auth.deniedSubjects, a human by iss and sub,\n"+
			"  a service identity by its identity and name, and leave it there; after a restore, record this revocation again.\n")
		return e.confirmWrite(c, w, "Revoke "+named+" in "+c.Context.Where()+"? A revocation is permanent")
	}
	if identity != "" {
		w.Read = func(c *client.Client) (string, error) {
			return find(c, "/acts", "identity.revoke act for "+client.Printable(identity), func(a apitypes.ActItem) string {
				return map[bool]string{true: "the act " + client.Printable(a.Id) + " revoking " + client.Printable(identity)}[a.Action == "identity.revoke" && slices.Contains(a.Subjects, identity)]
			})
		}
	}
	return e.writeAfter(confirm, w, func(_ *client.Client, resp *client.Response) ([]string, error) {
		var x apitypes.RevocationBody
		err := json.Unmarshal(resp.Body, &x)
		listed := "yes"
		if !x.DeniedSubjectsListed {
			listed = "no: add it now, since a restore can erase this revocation"
		}
		return []string{fmt.Sprintf("Revoked %s (act %s).", client.Printable(x.Identity), client.Printable(x.Act)), "auth.deniedSubjects lists it: " + listed + ".", client.Printable(x.Note)}, err
	})
}

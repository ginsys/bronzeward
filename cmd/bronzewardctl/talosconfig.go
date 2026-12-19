package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// talosconfigRevision is the API revision that serves the handout (persistence-api.md §3.4). Only this
// command needs it.
const talosconfigRevision = 40

// What a handout that did not reach the person leaves behind: the server keeps no copy of the file and
// revokes none (persistence-api.md §3.4).
const (
	handoutMayExist    = "A file may have been handed out; it stays valid until it expires and nothing revokes it."
	handoutNotReceived = "A file was handed out for this request and you did not receive it. It stays valid until it expires and nothing revokes it. Run the command again for a new one."
)

// saveTalosconfig writes the file and closes it; a test replaces it to fail a write.
var saveTalosconfig = func(f *os.File, content string) error {
	_, err := f.WriteString(content)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// clusterTalosconfig is cluster talosconfig <cluster> --out <file> (persistence-api.md §3.4: POST
// /clusters/{id}/talosconfigs, warden, human only). The file holds a private key: it goes to --out,
// which the command creates before it asks, with mode 0600 and never over another file, and nothing
// the command prints holds it. A run that saves no file leaves none.
func (e *env) clusterTalosconfig(args []string) (err error) {
	var out, lifetime given
	var rf repeatFlags
	pos, err := e.parse("cluster talosconfig", args, 1, func(fs *flag.FlagSet) {
		fs.Var(&out, "out", "")
		fs.Var(&lifetime, "lifetime", "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	// A repeat that fails leaves the first request's outcome what it was, wherever it fails.
	defer func() {
		if err != nil && rp != nil && !warned(err) {
			err = &client.Blocked{Err: err, More: []string{handoutMayExist}}
		}
	}()
	if out.v == "" || out.v == "-" {
		return usageError{errors.New("--out: give the file to write; the command prints no talosconfig; nothing was sent")}
	}
	var in apitypes.TalosconfigInput
	if lifetime.set {
		d, err := time.ParseDuration(lifetime.v)
		if err != nil || d < time.Second || d%time.Second != 0 {
			return usageError{errors.New("--lifetime: give a duration of whole seconds, such as 8h or 720h; nothing was sent")}
		}
		n := int(d / time.Second)
		in.LifetimeSeconds = &n
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	file, made, err := createOut(out.v)
	if err != nil {
		return err
	}
	// Another process may remove or replace --out meanwhile: only the file made here is removed, and
	// only its contents still at --out count as saved.
	ours := func() bool {
		now, serr := os.Lstat(out.v)
		return serr == nil && os.SameFile(made, now)
	}
	saved := false
	defer func() {
		if !saved {
			if ours() {
				if rerr := os.Remove(out.v); rerr != nil {
					err = errors.Join(err, ef("the empty or partial file %s could not be removed: %w", out.v, rerr))
				}
			}
			_ = file.Close()
		}
	}()
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	w := &client.Write{Method: http.MethodPost, Body: body, Repeat: rp, HumanOnly: true, Check: "act list --all"}
	// A repeat is refused after its own reads alone, before any other (client-contracts.md §8.4 item 4).
	if err := c.CheckRepeat(w); err != nil {
		return err
	}
	_, srv, err := c.Server()
	if err != nil {
		return err
	}
	if err := needsRevision(srv, talosconfigRevision, "cluster talosconfig"); err != nil {
		return err
	}
	cluster := pos[0]
	if rp == nil {
		cl, err := ruleCluster(c, pos[0])
		if err != nil {
			return err
		}
		cluster = cl.Id
		e.typed.place(cluster)
		w.ReadsFrom(c)
	}
	w.Path = "/clusters/" + url.PathEscape(cluster) + "/talosconfigs"
	e.repeatLine(c, w)
	r, err := c.Send(w)
	if err != nil {
		return handoutRefused(err)
	}
	// The answer is never printed as received: a failed decode says nothing of its bytes.
	var x apitypes.TalosconfigBody
	var rest map[string]json.RawMessage
	if json.Unmarshal(r.Body, &x) != nil || json.Unmarshal(r.Body, &rest) != nil || x.Talosconfig == "" {
		return fmt.Errorf("the server's answer holds no file that can be read. %s Run the command again for a new one.", handoutMayExist)
	}
	moved := func() error {
		return outputFailed{ef("the file was handed out, and %s was removed or replaced while the command ran. Serial %s; it stays valid until %s and nothing revokes it. Run the command again for a new one.",
			out.v, x.Serial, when(x.NotAfter))}
	}
	// Before the key is written, so that it goes to no other pathname.
	if !ours() {
		return moved()
	}
	if werr := saveTalosconfig(file, x.Talosconfig); werr != nil {
		return outputFailed{ef("the file was handed out and could not be saved: %w. Serial %s; it stays valid until %s and nothing revokes it. Run the command again for a new one.",
			werr, x.Serial, when(x.NotAfter))}
	}
	if !ours() {
		return moved()
	}
	saved = true
	for k := range rest {
		if strings.EqualFold(k, "talosconfig") {
			delete(rest, k)
		}
	}
	shown, err := json.Marshal(rest)
	if err != nil {
		return err
	}
	endpoints := "The file names no Talos address: give one to talosctl with -e."
	if len(x.Endpoints) > 0 {
		endpoints = sf("Talos endpoints in the file: %s.", strings.Join(x.Endpoints, ", "))
	}
	return e.emit(shown, func(tw *tabwriter.Writer) {
		for _, l := range []string{
			sf("Saved the talosconfig of cluster %s to %s, readable by you alone.", x.Context, out.v),
			sf("It expires %s. Nothing revokes it: keep it secret and delete it when you are done.", when(x.NotAfter)),
			endpoints,
			sf("Certificate serial %s.", x.Serial),
		} {
			fmt.Fprintln(tw, client.Printable(l))
		}
	})
}

// warned: err already says what a handout means for the person, as one of this command's own sentences.
func warned(err error) bool {
	var b *client.Blocked
	if errors.As(err, &b) && (slices.Contains(b.More, handoutMayExist) || slices.Contains(b.More, handoutNotReceived)) {
		return true
	}
	return strings.Contains(err.Error(), handoutMayExist)
}

// createOut creates the file a handout is written to, before anything is asked of the server.
func createOut(path string) (*os.File, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		// The umask may have taken bits of the mode away.
		made, serr := f.Stat()
		cerr := f.Chmod(0o600)
		if serr != nil || cerr != nil {
			// Only the file made here is removed; where its identity cannot be read, nothing is.
			if now, lerr := os.Lstat(path); serr == nil && lerr == nil && os.SameFile(made, now) {
				_ = os.Remove(path)
			}
			return nil, nil, notSent{ef("--out: %w; nothing was sent", errors.Join(serr, cerr, f.Close()))}
		}
		return f, made, nil
	case !errors.Is(err, fs.ErrExist):
		return nil, nil, notSent{ef("--out: %w; nothing was sent", err)}
	}
	if st, serr := os.Lstat(path); serr == nil && st.Mode().IsRegular() && st.Size() == 0 {
		return nil, nil, notSent{ef("--out: %s already exists and is empty: another run may be writing it, or an earlier one was interrupted and a file may have been handed out then, which stays valid until it expires. Remove it only when no run is using it; nothing was sent", path)}
	}
	return nil, nil, notSent{ef("--out: %s already exists and is never overwritten; nothing was sent", path)}
}

// handoutRefused adds to a failed handout what it means for the person (persistence-api.md §3.4).
func handoutRefused(err error) error {
	var u *client.Unknown
	if errors.As(err, &u) {
		if u.SetAside && !u.Ambiguous {
			return err
		}
		// Blocked keeps the outcome block whole, its repeat line last (client-contracts.md §8.4 item 4).
		return &client.Blocked{Err: err, More: []string{handoutMayExist}}
	}
	var p *client.Problem
	if !errors.As(err, &p) {
		return err
	}
	var said string
	switch p.Code() {
	case "conflict":
		// The key's stored answer: the request that committed was answered with the file. The write
		// layer's own line for a replay, "that attempt was refused", is wrong here and is left out.
		var b *client.Blocked
		if errors.As(err, &b) && p.Doc["request"] == nil {
			return &client.Blocked{Err: p, More: []string{handoutNotReceived}}
		}
	case "validation-failed":
		switch p.Doc["rule"] {
		case "handout-lifetime-above-maximum":
			said = "The longest lifetime this server hands out is " + longestLifetime(p) + "."
		case "handout-lifetime-outlasts-authority":
			// This check moves with the clock, so it says nothing of an earlier attempt that got no answer.
			said = "The cluster's Talos CA certificate ends first: the longest it can give now is " + longestLifetime(p) + ". If an answer was lost before this one, act list --all shows whether a file was handed out; it needs the installation-wide viewer role, so ask someone who has it."
		}
	case "talos-access-unavailable":
		switch p.Doc["cause"] {
		case "absent", "version-gone", "version-changed", "malformed":
			said = "Supply a first key for this cluster (cluster first-key), then run the command again."
		case "denied", "provider-unavailable":
			said = "Bronzeward could not read the cluster's key from the secret store: check the store and the server's access to it."
		case "authority-expired":
			said = "The cluster's Talos CA certificate has expired: rotate the Talos CA, then supply a first key."
		}
	}
	if said == "" {
		return err
	}
	return &client.Blocked{Err: err, More: []string{said}}
}

// longestLifetime is the maximumSeconds of a lifetime's refusal, in the form --lifetime takes.
func longestLifetime(p *client.Problem) string {
	raw, _ := json.Marshal(p.Doc["maximumSeconds"])
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		return "shorter than you asked"
	}
	d := time.Duration(n) * time.Second
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return d.String()
}

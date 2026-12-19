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

// What a handout that did not reach the person leaves behind: the server keeps no copy of the file and
// revokes none (persistence-api.md §3.4).
const (
	handoutMayExist    = "A file may have been handed out; it stays valid until it expires and nothing revokes it."
	handoutNotReceived = "A file was handed out for this request and you did not receive it. It stays valid until it expires and nothing revokes it. Run the command again for a new one."
)

// handoutKind is one of the two files the server hands out (persistence-api.md §3.4).
type handoutKind struct {
	// name is the command's word and the answer's member that holds the file; the route is its plural.
	name string
	// revision is the API revision that serves the route. Only this command needs it.
	revision int
	// ca names the certificate authority that signs the file's certificate.
	ca string
	// answer reads a 201 body; false where it holds no file that can be read.
	answer func(body []byte) (handed, bool)
}

// handed is what the command reads of a handout's answer.
type handed struct {
	file, context, serial string
	notAfter              time.Time
	// about is what the table says of this file between its expiry and its serial.
	about []string
}

var talosconfigHandout = handoutKind{name: "talosconfig", revision: 40, ca: "Talos", answer: func(body []byte) (handed, bool) {
	var x apitypes.TalosconfigBody
	if json.Unmarshal(body, &x) != nil || x.Talosconfig == "" {
		return handed{}, false
	}
	endpoints := "The file names no Talos address: give one to talosctl with -e."
	if len(x.Endpoints) > 0 {
		endpoints = sf("Talos endpoints in the file: %s.", strings.Join(x.Endpoints, ", "))
	}
	return handed{x.Talosconfig, x.Context, x.Serial, x.NotAfter, []string{endpoints}}, true
}}

var kubeconfigHandout = handoutKind{name: "kubeconfig", revision: 42, ca: "Kubernetes", answer: func(body []byte) (handed, bool) {
	var x apitypes.KubeconfigBody
	if json.Unmarshal(body, &x) != nil || x.Kubeconfig == "" {
		return handed{}, false
	}
	return handed{x.Kubeconfig, x.Context, x.Serial, x.NotAfter, []string{
		"It gives full Kubernetes administrator access, whatever the cluster's role bindings say.",
		sf("Server: %s, the cluster's recorded endpoint. Where your machine cannot reach it, edit server in the file to an address the API server's certificate names.", x.Server),
		sf("The cluster's audit log shows bronzeward:%s.", x.Act),
	}}, true
}}

// saveHandout writes the file and closes it; a test replaces it to fail a write.
var saveHandout = func(f *os.File, content string) error {
	_, err := f.WriteString(content)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// handout is cluster talosconfig and cluster kubeconfig, <cluster> --out <file> (persistence-api.md
// §3.4: POST /clusters/{id}/<name>s, warden, human only). The file holds a private key: it goes to
// --out, which the command creates before it asks, with mode 0600 and never over another file, and
// nothing the command prints holds it. A run that saves no file leaves none.
func (e *env) handout(k handoutKind, args []string) (err error) {
	command := "cluster " + k.name
	var out, lifetime given
	var rf repeatFlags
	// A repeat that fails leaves the first request's outcome what it was, wherever it fails, an
	// incomplete one included: one that stops at a flag without its value too.
	defer func() {
		if err == nil || !rf.key.set && !rf.epoch.set && !rf.principal.set && !namesRepeat(args) || warned(err) {
			return
		}
		// The report of a Ctrl-C prints only what is joined beside it (besideCut), never a wrapper.
		if errors.As(err, new(*client.Interrupted)) {
			err = errors.Join(errors.New(handoutMayExist), err)
			return
		}
		err = &client.Blocked{Err: err, More: []string{handoutMayExist}}
	}()
	pos, err := e.parse(command, args, 1, func(fs *flag.FlagSet) {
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
	if out.v == "" || out.v == "-" {
		return usageError{fmt.Errorf("--out: give the file to write; the command prints no %s; nothing was sent", k.name)}
	}
	// The two routes take the same body.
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
	if err := needsRevision(srv, k.revision, command); err != nil {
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
	w.Path = "/clusters/" + url.PathEscape(cluster) + "/" + k.name + "s"
	e.repeatLine(c, w)
	r, err := c.Send(w)
	if err != nil {
		return handoutRefused(k, err)
	}
	// The answer is never printed as received: a failed decode says nothing of its bytes.
	x, ok := k.answer(r.Body)
	var rest map[string]json.RawMessage
	if !ok || json.Unmarshal(r.Body, &rest) != nil {
		return fmt.Errorf("the server's answer holds no file that can be read. %s Run the command again for a new one.", handoutMayExist)
	}
	moved := func() error {
		return outputFailed{ef("the file was handed out, and %s was removed or replaced while the command ran. Serial %s; it stays valid until %s and nothing revokes it. Run the command again for a new one.",
			out.v, x.serial, when(x.notAfter))}
	}
	// Before the key is written, so that it goes to no other pathname.
	if !ours() {
		return moved()
	}
	if werr := saveHandout(file, x.file); werr != nil {
		return outputFailed{ef("the file was handed out and could not be saved: %w. Serial %s; it stays valid until %s and nothing revokes it. Run the command again for a new one.",
			werr, x.serial, when(x.notAfter))}
	}
	if !ours() {
		return moved()
	}
	saved = true
	for member := range rest {
		if strings.EqualFold(member, k.name) {
			delete(rest, member)
		}
	}
	shown, err := json.Marshal(rest)
	if err != nil {
		return err
	}
	lines := []string{
		sf("Saved the %s of cluster %s to %s, readable by you alone.", k.name, x.context, out.v),
		sf("It expires %s. Nothing revokes it: keep it secret and delete it when you are done.", when(x.notAfter)),
	}
	lines = append(append(lines, x.about...), sf("Certificate serial %s.", x.serial))
	return e.emit(shown, func(tw *tabwriter.Writer) {
		for _, l := range lines {
			fmt.Fprintln(tw, client.Printable(l))
		}
	})
}

// namesRepeat: args hold a repeat flag, one cut off before its value too, which the flag parser never reports as set.
func namesRepeat(args []string) bool {
	for _, a := range args {
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if strings.HasPrefix(a, "-") && slices.Contains(repeatOnly, name) {
			return true
		}
	}
	return false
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
func handoutRefused(k handoutKind, err error) error {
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
			said = "The cluster's " + k.ca + " CA certificate ends first: the longest it can give now is " + longestLifetime(p) + ". If an answer was lost before this one, act list --all shows whether a file was handed out; it needs the installation-wide viewer role, so ask someone who has it."
		}
	case "talos-access-unavailable":
		switch p.Doc["cause"] {
		case "absent", "version-gone", "version-changed", "malformed":
			said = "Supply a first key for this cluster (cluster first-key), then run the command again."
		case "no-kubernetes-ca":
			said = "Supply a first key that holds the Kubernetes CA (a secrets bundle, a control plane machine configuration or a talosconfig) with cluster first-key, then run the command again."
		case "denied", "provider-unavailable":
			said = "Bronzeward could not read the cluster's key from the secret store: check the store and the server's access to it."
		case "authority-expired":
			said = "The cluster's " + k.ca + " CA certificate has expired: rotate the " + k.ca + " CA, then supply a first key."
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

package clitest

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestCards runs config cards and config card against a server: a card that a published fragment gives is listed,
// and a card is written whole as a change that waits, replaced with --base and undone, and nothing of it goes unsaid,
// neither what a publication gave a card since it was read nor on the repeat of a write whose outcome is unknown.
func TestCards(t *testing.T) {
	e := newWatchEnv(t) // its machine is adopted, so its import base is the one in force
	f := e.f
	author := func(args ...string) result {
		t.Helper()
		r := e.ctl(append([]string{"--context", "human"}, args...)...)
		t.Logf("$ bronzewardctl %s (exit %d)\n%s%s", strings.Join(args, " "), r.code, r.out, r.err) // -v shows what a person reads
		return r
	}
	// printed runs the command that stands in text after label, as printed.
	printed := func(text, label string) result {
		t.Helper()
		_, line, ok := strings.Cut(text, label+"bronzewardctl ")
		if !ok {
			t.Fatalf("no command after %q in\n%s", label, text)
		}
		line, _, _ = strings.Cut(line, "\n")
		args := strings.Fields(strings.ReplaceAll(line, "'", "")) // no printed value holds a space
		r := e.ctl(args...)
		t.Logf("$ bronzewardctl %s (exit %d)\n%s%s", strings.Join(args, " "), r.code, r.out, r.err)
		return r
	}

	links := filepath.Join(t.TempDir(), "net.yaml")
	if err := os.WriteFile(links, []byte("apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\naddresses:\n  - address: 192.0.2.10/24\n"+
		"  - address: 2001:db8::10/64\nroutes:\n  - gateway: 192.0.2.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	draft := regexp.MustCompile(`drf_[a-z2-7]{26}`).FindString(author("draft", "create", "--cluster", "lab-a", "--title", "cards").out)
	for _, step := range [][]string{{"fragment", "set", "net", "--draft", draft, "--layer", "role", "--file", links},
		{"profile", "set", "workers", "--draft", draft, "--fragments", "labels,net"}} {
		f.want(author(e.based(t, step)...), 0)
	}
	f.want(author("publish", draft), 0)

	list := []string{"config", "cards", "lab-a", "--machine", e.s.machine}
	write := func(card string, args ...string) result {
		t.Helper()
		return author(append([]string{"config", "card", "lab-a", card, "--machine", e.s.machine}, args...)...)
	}
	f.want(author(list...), 0, "eth0", "192.0.2.10/24, 2001:db8::10/64", "192.0.2.1", "To change one:")

	// An address alone would take the others and the gateway away.
	r := write("eth0", "--address", "192.0.2.11/24", "--dhcp", "off")
	f.want(r, 2, "that this command does not name", "eth0: This card cannot be given another address here: the fragment net",
		"Nothing was sent.")
	f.want(author("changes", "show", "lab-a"), 0, "No change waits in this cluster.")
	// The card stands in a fragment, so the server refuses a write that gives it another address, and no line does.
	if strings.Contains(r.err, ": bronzewardctl ") {
		t.Errorf("a line that the server refuses: %s", r.err)
	}
	f.want(author("config", "card", "lab-a", "eth0", "--machine", e.s.machine, "--address", "192.0.2.11/24", "--address", "192.0.2.10/24",
		"--address", "2001:db8::10/64", "--gateway", "192.0.2.1", "--dhcp", "off"), 1, "it cannot be changed here yet")

	// Every line that a stopped command prints for this card is taken by the server, with no change waiting and with one.
	offered := regexp.MustCompile(`(?m)^(To [^:\n]*: )bronzewardctl `)
	undoes := regexp.MustCompile(`changes undo '([^']*)' '(chg_[^']+)' --base (\d+)`)
	var undoWaiting []string // the line that undoes what waits for the card
	wait := func(waits []string) {
		t.Helper()
		r := write("eth0", waits...)
		f.want(r, 0)
		undoWaiting = undoes.FindStringSubmatch(r.out)
	}
	everyLine := func(waits []string) {
		t.Helper()
		ran := 0
		const addresses = "--address 192.0.2.10/24 --address 2001:db8::10/64 "
		for _, args := range []string{
			"--address 192.0.2.11/24 --dhcp off",
			"--address 192.0.2.10/24 --gateway 192.0.2.1 --dhcp off",
			addresses + "--dhcp off",
			"--no-address --dhcp off",
		} {
			stopped := write("eth0", strings.Fields(args)...)
			f.want(stopped, 2, "Nothing was sent.")
			for _, m := range offered.FindAllStringSubmatch(stopped.err, -1) {
				// Printed anew: the line before it moved the revision of what waits.
				done := printed(write("eth0", strings.Fields(args)...).err, m[1])
				f.want(done, 0)
				ran++
				u := undoes.FindStringSubmatch(done.out)
				if u == nil {
					t.Fatalf("no line that undoes it in\n%s", done.out)
				}
				f.want(author("changes", "undo", "lab-a", u[2], "--base", u[3]), 0)
				if waits != nil {
					wait(waits)
				}
			}
		}
		if ran == 0 {
			t.Error("no stopped command printed a line")
		}
	}
	everyLine(nil)
	waits := strings.Fields("--address 192.0.2.10/24 --address 2001:db8::10/64 --gateway 192.0.2.1 --dhcp on")
	wait(waits)
	everyLine(waits)
	f.want(author("changes", "undo", "lab-a", undoWaiting[2], "--base", undoWaiting[3]), 0)

	// A card that no text names is written into the machine's own settings.
	f.want(write("eth1", "--address", "192.0.2.20/24", "--address", "2001:db8:1::20/64", "--gateway", "2001:db8:1::1", "--dhcp", "off"), 0,
		"Network card eth1, set to 192.0.2.20/24, 2001:db8:1::20/64, gateway 2001:db8:1::1, DHCP off.",
		"No text of "+e.s.machine+" names eth1: this is a new card.", "Nothing is sent to a machine. Saving comes later.")
	f.want(author(list...), 0, "eth1", "Set to 192.0.2.20/24")

	// The change that waits is replaced only with its revision, and it is what the card has, with --base or without.
	r = write("eth1", "--address", "192.0.2.21/24", "--dhcp", "off")
	f.want(r, 2, "in the change that waits", "To keep what it has:", "Nothing was sent.")
	f.want(printed(r.err, "To put 192.0.2.21/24 in place of 192.0.2.20/24 and keep the rest: "), 0,
		"set to 192.0.2.21/24, 2001:db8:1::20/64, gateway 2001:db8:1::1, DHCP off.")
	whole := []string{"--address", "192.0.2.21/24", "--address", "2001:db8:1::20/64", "--gateway", "2001:db8:1::1", "--dhcp", "off"}
	r = write("eth1", whole...)
	f.want(r, 2, "A change of eth1 waits already", "To replace it:")
	f.want(printed(r.err, "To replace it: "), 0, "set to 192.0.2.21/24, 2001:db8:1::20/64")
	f.want(printed(write("eth1", "--address", "192.0.2.22/24", "--dhcp", "off").err, "To keep what it has: "), 0,
		"set to 192.0.2.22/24, 192.0.2.21/24, 2001:db8:1::20/64, gateway 2001:db8:1::1, DHCP off.")
	r = printed(write("eth1", "--address", "192.0.2.23/24", "--dhcp", "off").err, "To take them away: ")
	f.want(r, 0, "set to 192.0.2.23/24, DHCP off.")

	// Somebody undoes the change after the command read it: the server refuses the write, which names its revision.
	r = write("eth1", "--address", "192.0.2.23/24", "--dhcp", "off")
	retry := r.err
	row := regexp.MustCompile(`changes undo '[^']*' '(chg_[^']+)' --base (\d+)`).FindStringSubmatch(printed(retry, "To replace it: ").out)
	if row == nil {
		t.Fatalf("no line that undoes it after\n%s", retry)
	}
	retry = write("eth1", "--address", "192.0.2.23/24", "--dhcp", "off").err
	undone := false
	e.in.set(func(_ http.ResponseWriter, q *http.Request) bool {
		if q.Method == http.MethodPost && strings.HasSuffix(q.URL.Path, "/changes") && !undone {
			undone = true
			f.want(author("changes", "undo", "lab-a", row[1], "--base", row[2]), 0, "Undone: Network card eth1")
		}
		return false
	}, nil)
	f.want(write("eth1", "--address", "192.0.2.23/24", "--dhcp", "off", "--base", row[2]), 1, "nothing waits here now")
	e.in.set(nil, nil)
	// The same revision typed again: the command reads that nothing waits, and sends nothing.
	f.want(printed(retry, "To replace it: "), 2, "No change of eth1 waits", "To write it:")
	r = printed(write("eth1", "--address", "192.0.2.23/24", "--dhcp", "off", "--base", row[2]).err, "To write it: ")
	f.want(r, 0, "set to 192.0.2.23/24, DHCP off", "this is a new card")
	undo := regexp.MustCompile(`changes undo '([^']*)' '(chg_[^']+)' --base (\d+)`).FindStringSubmatch(r.out)
	if undo == nil {
		t.Fatalf("no line that undoes it in\n%s", r.out)
	}
	r = author(append([]string{"-o", "json"}, list...)...)
	f.want(r, 0)
	var both struct {
		Configuration struct{ Cards []struct{ Name string } }
		Changes       []struct{ Card string }
	}
	if err := json.Unmarshal([]byte(r.out), &both); err != nil || len(both.Changes) != 1 || both.Changes[0].Card != "eth1" || len(both.Configuration.Cards) == 0 {
		t.Errorf("%v: %s", err, r.out)
	}

	// Every odd form that the client sends, the server refuses; nothing waits for the card.
	for _, odd := range []string{"", " 192.0.2.20/24", "192.0.2.20", "192.0.02.20/24", "192.0.2.20/024", "fe80::1%eth0/64", "::ffff:192.0.2.20/120"} {
		f.want(write("eth9", "--address", odd, "--dhcp", "off"), 1, "Type an address")
	}
	for _, odd := range []string{"", "192.0.2.01", " 192.0.2.1", "fe80::1%eth0", "::ffff:192.0.2.1"} {
		f.want(write("eth9", "--address", "192.0.2.20/24", "--gateway", odd, "--dhcp", "off"), 1, "Type the gateway")
	}

	f.want(write("eht0", "--address", "2001:db8:2::5/64", "--dhcp", "off"), 0,
		"No text of "+e.s.machine+" names eht0: this is a new card.", "The cards that there are: eth0, eth1.")
	f.want(author(list...), 0, "eht0")
	if r = author(list...); strings.Contains(r.out, "eth9") {
		t.Errorf("a refused write waits:\n%s", r.out)
	}
	f.want(author("changes", "undo", "lab-a", undo[2], "--base", undo[3]), 0, "Undone: Network card eth1")

	// publish gives net these cards beside the one above, each with one address.
	first, err := os.ReadFile(links)
	if err != nil {
		t.Fatal(err)
	}
	publish := func(eth0 string, more ...string) {
		t.Helper()
		text := strings.Replace(string(first), "routes:", eth0+"routes:", 1)
		for _, card := range more {
			name, address, _ := strings.Cut(card, "=")
			text += "---\napiVersion: v1alpha1\nkind: LinkConfig\nname: " + name + "\naddresses:\n  - address: " + address + "\n"
		}
		if err := os.WriteFile(links, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		d := regexp.MustCompile(`drf_[a-z2-7]{26}`).FindString(author("draft", "create", "--cluster", "lab-a", "--title", "cards").out)
		for _, step := range [][]string{{"fragment", "set", "net", "--draft", d, "--layer", "role", "--file", links},
			{"profile", "set", "workers", "--draft", d, "--fragments", "labels,net"}} {
			f.want(author(e.based(t, step)...), 0)
		}
		f.want(author("publish", d), 0)
	}
	// post runs once before the next write of a change is forwarded, or answers each of them itself.
	post := func(hook func(http.ResponseWriter, *http.Request) bool) {
		e.in.set(func(w http.ResponseWriter, q *http.Request) bool {
			return q.Method == http.MethodPost && strings.HasSuffix(q.URL.Path, "/changes") && hook(w, q)
		}, nil)
	}
	const again = "To run it again:\n  "

	// A publication between the read and the write: the server refuses, and the command says what the card has now.
	f.want(author(list...), 0, "eth0: This card cannot be given another address here: the fragment net gives its addresses.")
	keep := []string{"--address", "192.0.2.10/24", "--address", "2001:db8::10/64", "--gateway", "192.0.2.1", "--dhcp", "on"}
	published := false
	post(func(http.ResponseWriter, *http.Request) bool {
		if !published {
			published = true
			publish("  - address: 198.51.100.5/24\n")
		}
		return false
	})
	r = write("eth0", keep...)
	f.want(r, 1, "Not changed: eth0 has changed since it was read. It now has: ", "198.51.100.5/24", "To run it again against what the card has now: ")
	e.in.set(nil, nil)
	f.want(printed(r.err, "To run it again against what the card has now: "), 2, "has 198.51.100.5/24 that this command does not name", "Nothing was sent.")

	// The first send arrived and nothing changed: the repeat gets the stored answer.
	post(func(w http.ResponseWriter, q *http.Request) bool { e.in.commit(w, q); return true })
	r = write("eth2", "--address", "192.0.2.32/24", "--dhcp", "off")
	f.want(r, 3, again)
	e.in.set(nil, nil)
	f.want(printed(r.err, again), 0, "Network card eth2, set to 192.0.2.32/24", "already done earlier")

	// It did not arrive, and a publication gave the card an address: the repeat sends nothing.
	post(func(w http.ResponseWriter, q *http.Request) bool { drop(w, q); return true })
	r = write("eth3", "--address", "192.0.2.33/24", "--dhcp", "off")
	f.want(r, 3, again)
	e.in.set(nil, nil)
	publish("", "eth3=198.51.100.33/24")
	f.want(printed(r.err, again), 2, "eth3 has 198.51.100.33/24 that this command does not name", "Nothing was sent.",
		"Whether the first send arrived is not known.")
	f.want(author("changes", "show", "lab-a"), 0, "eth2")

	// It arrived, and a publication gave the card the typed address since: the repeat says that it arrived.
	post(func(w http.ResponseWriter, q *http.Request) bool { e.in.commit(w, q); return true })
	r = write("eth4", "--address", "192.0.2.34/24", "--dhcp", "off")
	f.want(r, 3, again)
	e.in.set(nil, nil)
	publish("", "eth4=192.0.2.34/24")
	r = printed(r.err, again)
	f.want(r, 1, "The first send arrived", "See the card and what waits: ")
	f.want(printed(r.err, "See the card and what waits: "), 0, "eth4", "192.0.2.34/24")
	f.scanFiles()
}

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
// and a card is written whole as a change that waits,
// replaced with --base and undone, and nothing of it goes unsaid.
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
	f.want(r, 2, "that this command does not name", "To keep what it has:", "To take them away:", "Nothing was sent.")
	f.want(author("changes", "show", "lab-a"), 0, "No change waits in this cluster.")
	// The card stands in a fragment, so the server refuses a write that gives it another address.
	f.want(printed(r.err, "To keep what it has: "), 1, "it cannot be changed here yet")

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
	f.scanFiles()
}

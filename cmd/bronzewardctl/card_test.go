package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// config cards and config card (ginsys/bronzeward#1731) against a server that answers as given; internal/clitest has
// the same commands against the real one.

const cardsPath = "/api/v1/clusters/" + clusterA + "/configuration"

// cardsAnswer is the server's answer about machine w-1; rest is the members after ownText.
func cardsAnswer(rest string) string {
	return `{"machine":{"id":"mch_w","name":"w-1","role":"worker"},"ownTextNotRead":false,"compared":false,"settings":[],` + rest + `}`
}

// eth0 has two addresses and a gateway, eth1 cannot be changed and shows no value.
var someCards = cardsAnswer(`"ownText":"read","readable":true,"cards":[` +
	`{"name":"eth0","addresses":["192.0.2.10/24","2001:db8::10/64"],"gateways":["192.0.2.1"],"dhcp":false},` +
	`{"name":"eth1","unchangeable":"A value of this card holds a secret."}],"otherCards":{"dhcp":true}`)

func cardRow(card, revision, sets string) string {
	return `{"id":"chg_` + card + `","place":"machine","machine":"mch_w","act":"set","card":"` + card +
		`","author":"svc_BWSYNTH","at":"2026-12-30T05:00:00Z","revision":` + revision + sets + "}"
}

const (
	waitSets    = `,"addresses":["192.0.2.20/24"],"gateways":[],"dhcp":true`
	cardWritten = `,"addresses":["192.0.2.11/24"],"gateways":["192.0.2.1"],"dhcp":false`
)

func cardAnswers(configuration string, rows ...string) map[string]string {
	a := changesAnswers(rows...)
	a["GET "+cardsPath] = configuration
	return a
}

func TestConfigCards(t *testing.T) {
	t.Run("cards, one that cannot be changed, a waiting change and a waiting new card", func(t *testing.T) {
		rows := []string{cardRow("eth0", "3", waitSets), cardRow("bw0", "2", waitSets), setRow}
		changesServer(t, 67, cardAnswers(someCards, rows...), "")
		out := ctl(t, "config", "cards", "alpha", "--machine", "w-1")
		wantIn(t, out, "Network cards of machine mch_w (w-1), in cluster alpha.",
			"CARD ADDRESSES GATEWAYS DHCPV4 WAITS",
			"eth0 192.0.2.10/24, 2001:db8::10/64 192.0.2.1 off Set to 192.0.2.20/24, DHCP on (chg_eth0, revision 3)",
			"eth1 not shown not shown not shown -",
			"bw0 - - - Set to 192.0.2.20/24, DHCP on (chg_bw0, revision 2)",
			"eth1 cannot be changed here: A value of this card holds a secret.",
			"On a physical card that no text names, Talos runs DHCPv4 by itself.",
			"config card '"+clusterA+"' <card> --machine 'mch_w' (--address <address/prefix> | --no-address) [--gateway <address>] --dhcp on|off")
		if !slices.Contains(uris(), "GET "+cardsPath+"?cards=true&machine=mch_w") {
			t.Errorf("sent %q", uris())
		}
	})
	t.Run("a card with no address, no card named, and no new card", func(t *testing.T) {
		changesServer(t, 67, cardAnswers(cardsAnswer(`"ownText":"read","readable":true,"cards":[{"name":"eth0","addresses":[],"gateways":[],"dhcp":true}],"otherCards":{"dhcp":false,"unchangeable":"Why not."}`)), "")
		wantIn(t, ctl(t, "config", "cards", "alpha", "--machine", "w-1"), "eth0 none none on -", "No card that no text names can be typed: Why not.")
		changesServer(t, 67, cardAnswers(cardsAnswer(`"ownText":"read","readable":true,"otherCards":{"dhcp":false}`)), "")
		out := ctl(t, "config", "cards", "alpha", "--machine", "mch_w")
		wantIn(t, out, "No text of this machine names a network card.", "Talos does not run DHCPv4 by itself.")
		if strings.Contains(out, "CARD") {
			t.Errorf("a table with no card:\n%s", out)
		}
	})
	for _, x := range []struct{ name, rest, want string }{
		{"values not shown", `"ownText":"keys","ownTextNotRead":true`, "You may not read this machine's own settings, so its network cards are not shown."},
		{"hidden", `"ownText":"hidden"`, "a warden hid them, so its network cards are not shown."},
		{"not composed", `"ownText":"read","readable":false,"reason":null`, "This machine cannot be read setting by setting"},
		{"no reason given", `"ownText":"read","readable":true`, "The server gives no network cards for this machine."},
	} {
		t.Run(x.name, func(t *testing.T) {
			changesServer(t, 67, cardAnswers(cardsAnswer(x.rest)), "")
			out := ctl(t, "config", "cards", "alpha", "--machine", "w-1")
			wantIn(t, out, x.want)
			if strings.Contains(out, "CARD") {
				t.Errorf("a table with nothing read:\n%s", out)
			}
		})
	}
	t.Run("a waiting change of a machine whose cards are not read", func(t *testing.T) {
		changesServer(t, 67, cardAnswers(cardsAnswer(`"ownText":"read","readable":false,"reason":null`), cardRow("eth0", "3", waitSets)), "")
		wantIn(t, ctl(t, "config", "cards", "alpha", "--machine", "w-1"), "This machine cannot be read setting by setting",
			"Waits for eth0: Set to 192.0.2.20/24, DHCP on (chg_eth0, revision 3)")
	})
	t.Run("json and yaml hold the answer and the machine's card changes as served", func(t *testing.T) {
		row := cardRow("eth0", "3", waitSets)
		other := strings.Replace(cardRow("eth9", "1", waitSets), "mch_w", "mch_c", 1)
		changesServer(t, 67, cardAnswers(someCards, row, setRow, other), "")
		_, out, _ := runDrift(t, "config", "cards", "alpha", "--machine", "w-1", "-o", "json")
		var got struct {
			Configuration json.RawMessage
			Changes       []json.RawMessage
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Changes) != 1 || !sameJSON(t, string(got.Changes[0]), row) || !sameJSON(t, string(got.Configuration), someCards) {
			t.Errorf("%v: %s", err, out)
		}
		code, out, errOut := runDrift(t, "config", "cards", "alpha", "--machine", "w-1", "-o", "yaml")
		if code != 0 || !strings.Contains(out, "configuration:") || !strings.Contains(out, "card: eth0") {
			t.Errorf("exit %d, %q, %q", code, out, errOut)
		}
	})
	t.Run("an older server", func(t *testing.T) {
		seen := changesServer(t, 66, cardAnswers(someCards), "")
		code, _, errOut := runDrift(t, "config", "cards", "alpha", "--machine", "w-1")
		if code != 2 || !strings.Contains(errOut, "the server serves API revision 66; reading the network cards needs revision 67 or later; nothing was sent") {
			t.Errorf("exit %d, %q", code, errOut)
		}
		if slices.Contains(seen(), "GET "+cardsPath) {
			t.Errorf("asked: %v", seen())
		}
	})
}

func sameJSON(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

// cardArgs is config card on w-1 with the words of args.
func cardArgs(card, args string) []string {
	return append([]string{"config", "card", "alpha", card, "--machine", "w-1"}, strings.Fields(args)...)
}

func TestConfigCardWrites(t *testing.T) {
	body := func(card, addresses, rest string) string {
		return `{"act":"set","addresses":` + addresses + `,"card":"` + card + `",` + rest + `,"machine":"mch_w"}`
	}
	row := cardRow("eth0", "3", waitSets)
	for _, x := range []struct {
		name, card, args, configuration string
		rows                            []string
		body                            string
		want, not                       []string
	}{
		{"everything kept, written another way", "eth0", "--address 2001:DB8:0::10/64 --address 192.0.2.10/24 --gateway 192.0.2.1 --dhcp off", someCards, nil,
			body("eth0", `["2001:DB8:0::10/64","192.0.2.10/24"]`, `"dhcp":false,"gateways":["192.0.2.1"]`),
			[]string{"Waits at machine w-1: Network card eth0, set to 192.0.2.11/24, gateway 192.0.2.1, DHCP off.\n", "Nothing is sent to a machine. Saving comes later.",
				"changes show '" + clusterA + "' --machine 'mch_w'", "changes undo '" + clusterA + "' 'chg_eth0' --base 7"},
			[]string{"new card", "it was"}},
		{"DHCPv4 turned on is said", "eth0", "--address 192.0.2.10/24 --address 2001:db8::10/64 --gateway 192.0.2.1 --dhcp on", someCards, nil,
			body("eth0", `["192.0.2.10/24","2001:db8::10/64"]`, `"dhcp":true,"gateways":["192.0.2.1"]`),
			[]string{"DHCP on (it was off)."}, nil},
		{"values taken away by name", "eth0", "--address 192.0.2.11/24 --dhcp off --remove 192.0.2.10/24 --remove 2001:DB8::10/64 --remove 192.0.2.1", someCards, nil,
			body("eth0", `["192.0.2.11/24"]`, `"dhcp":false`), []string{"Waits at machine w-1:"}, nil},
		{"no address, each named", "eth0", "--no-address --dhcp on --remove 192.0.2.10/24 --remove 2001:db8::10/64 --remove 192.0.2.1", someCards, nil,
			body("eth0", `[]`, `"dhcp":true`), []string{"Waits at machine w-1:"}, nil},
		{"a new card", "eht0", "--address 2001:db8::1/64 --dhcp off", someCards, []string{cardRow("bw0", "2", waitSets)},
			body("eht0", `["2001:db8::1/64"]`, `"dhcp":false`),
			[]string{"DHCP off (on a physical card that no text names, it was on).\n", "No text of w-1 names eht0: this is a new card.\nThe cards that there are: eth0, eth1, bw0.\n"}, nil},
		{"a card that only a waiting change names is not new", "bw0", "--address 192.0.2.20/24 --dhcp on --base 2", someCards, []string{cardRow("bw0", "2", waitSets)},
			`{"act":"set","addresses":["192.0.2.20/24"],"baseRevision":2,"card":"bw0","dhcp":true,"machine":"mch_w"}`,
			[]string{"Waits at machine w-1:"}, []string{"new card"}},
		{"the waiting change that --base names is what the card has", "eth0", "--address 192.0.2.20/24 --dhcp on --base 3", someCards, []string{row},
			`{"act":"set","addresses":["192.0.2.20/24"],"baseRevision":3,"card":"eth0","dhcp":true,"machine":"mch_w"}`,
			[]string{"DHCP on."}, []string{"it was"}},
		{"a new card where no text names none gets no DHCPv4", "eth7", "--address 2001:db8::1/64 --dhcp on", cardsAnswer(`"ownText":"read","readable":true,"otherCards":{"dhcp":false}`), nil,
			body("eth7", `["2001:db8::1/64"]`, `"dhcp":true`), []string{"DHCP on (it was off)."}, nil},
		{"a value that does not parse is left to the server", "eth0", "--address 192.0.2.10 --dhcp off", someCards, nil,
			body("eth0", `["192.0.2.10"]`, `"dhcp":false`), []string{"Waits at machine w-1:"}, nil},
	} {
		t.Run(x.name, func(t *testing.T) {
			answer := cardWritten
			if strings.Contains(x.args, "--dhcp on") {
				answer = strings.Replace(cardWritten, `"dhcp":false`, `"dhcp":true`, 1)
			}
			changesServer(t, 67, cardAnswers(x.configuration, x.rows...), cardRow(x.card, "7", answer))
			code, out, errOut := runDrift(t, cardArgs(x.card, x.args)...)
			if code != 0 || !slices.Equal(posted(), []string{x.body}) {
				t.Fatalf("exit %d, stderr %q, posted %q; want %s", code, errOut, posted(), x.body)
			}
			shown := commandsBare(out)
			wantIn(t, shown, x.want...)
			for _, w := range x.not {
				if strings.Contains(shown, w) {
					t.Errorf("stdout holds %q:\n%s", w, out)
				}
			}
		})
	}
}

// TestConfigCardStops: what the command cannot judge, or what would take a value away unsaid, sends nothing.
func TestConfigCardStops(t *testing.T) {
	const cmd = "bronzewardctl --context lab config card alpha 'eth0' --machine 'w-1' "
	row := cardRow("eth0", "3", waitSets)
	for _, x := range []struct {
		name, card, args, configuration string
		rows                            []string
		want, not                       []string
	}{
		{"an address added alone", "eth0", "--address 192.0.2.11/24 --dhcp off", someCards, nil,
			[]string{"eth0 has 192.0.2.10/24, 2001:db8::10/64, gateway 192.0.2.1 that this command does not name, so the write would take it away.",
				"Goes: 192.0.2.10/24, 2001:db8::10/64, gateway 192.0.2.1\nComes: 192.0.2.11/24\n" +
					"To put 192.0.2.11/24 in place of 192.0.2.10/24 and keep the rest: " + cmd + "--address '192.0.2.11/24' --address '2001:db8::10/64' --dhcp off --gateway '192.0.2.1' --remove '192.0.2.10/24'\n",
				"To keep what it has: " + cmd + "--address '192.0.2.11/24' --address '192.0.2.10/24' --address '2001:db8::10/64' --dhcp off --gateway '192.0.2.1'",
				"To take them away: " + cmd, "Nothing was sent."}, []string{"usage:"}},
		{"two new addresses for the one that goes", "eth0", "--address 192.0.2.11/24 --address 192.0.2.12/24 --dhcp off", someCards, nil,
			[]string{"To take them away: "}, []string{"To put"}},
		{"no address of the network that goes", "eth0", "--address 2001:db8:1::5/64 --dhcp off", someCards, nil,
			[]string{"To keep what it has: "}, []string{"To put"}},
		{"the same address with another length", "eth0", "--address 192.0.2.10/25 --address 2001:db8::10/64 --gateway 192.0.2.1 --dhcp off", someCards, nil,
			[]string{"eth0 has 192.0.2.10/24 that", "To take them away:"}, []string{"To keep", "To put"}},
		{"another gateway of the same family", "eth0", "--address 192.0.2.10/24 --address 2001:db8::10/64 --gateway 192.0.2.2 --dhcp off", someCards, nil,
			[]string{"eth0 has gateway 192.0.2.1 that", "Comes: gateway 192.0.2.2"}, []string{"To keep"}},
		{"no address said, none named to remove", "eth0", "--no-address --dhcp on", someCards, nil,
			[]string{"would take it away", "Comes: nothing", "To keep what it has: " + cmd + "--dhcp on --address '192.0.2.10/24'"}, nil},
		{"what the waiting change gives", "eth0", "--address 192.0.2.10/24 --dhcp on --base 3", someCards, []string{row},
			[]string{"eth0 has 192.0.2.20/24 in the change that waits that", "--base '3'"}, nil},
		{"a removal of what the card has not", "eth0", "--address 192.0.2.10/24 --dhcp off --remove 192.0.2.99/24", someCards, nil,
			[]string{"eth0 has no 192.0.2.99/24 to remove."}, nil},
		{"a removal that does not parse", "eth0", "--address 192.0.2.10/24 --dhcp off --remove nonsense", someCards, nil,
			[]string{"eth0 has no nonsense to remove."}, nil},
		{"a card that cannot be changed", "eth1", "--address 192.0.2.11/24 --dhcp off", someCards, nil,
			[]string{"eth1 cannot be changed here: A value of this card holds a secret."}, nil},
		{"gateways not served", "eth0", "--address 192.0.2.10/24 --dhcp off", cardsAnswer(`"ownText":"read","readable":true,"cards":[{"name":"eth0","addresses":["192.0.2.10/24"],"dhcp":false}],"otherCards":{"dhcp":false}`), nil,
			[]string{"The values of eth0 are not shown"}, nil},
		{"a waiting change whose gateways are not served", "eth0", "--address 192.0.2.20/24 --dhcp on --base 3", someCards, []string{cardRow("eth0", "3", `,"addresses":["192.0.2.20/24"],"dhcp":true`)},
			[]string{"The change that waits for eth0 has a value not shown to you"}, nil},
		{"a gateway left without an address of its family", "eth0", "--address 2001:db8::20/64 --dhcp off --remove 192.0.2.10/24", someCards, nil,
			[]string{"gateway 192.0.2.1", "To take them away: "}, []string{"To keep", "To put"}},
		{"one gateway typed twice", "eth0", "--address 192.0.2.11/24 --gateway 192.0.2.1 --gateway 192.0.2.1 --dhcp off", someCards, nil,
			[]string{"To take them away: "}, []string{"To keep", "To put"}},
		{"values not shown", "eth0", "--address 192.0.2.11/24 --dhcp off", cardsAnswer(`"ownText":"keys"`), nil,
			[]string{"so its network cards are not shown.", "Nothing was sent."}, nil},
		{"a waiting change whose values are not shown", "eth0", "--address 192.0.2.11/24 --dhcp off --base 3", someCards, []string{cardRow("eth0", "3", "")},
			[]string{"The change that waits for eth0 has a value not shown to you"}, nil},
		{"no new card can be typed", "eth7", "--address 192.0.2.11/24 --dhcp off", cardsAnswer(`"ownText":"read","readable":true,"otherCards":{"dhcp":false,"unchangeable":"Why not."}`), nil,
			[]string{"eth7 cannot be typed: Why not."}, nil},
		{"--dhcp left out", "eth0", "--address 192.0.2.11/24", someCards, nil, []string{"needs --dhcp on or --dhcp off", "usage:"}, nil},
		{"no address and no --no-address", "eth0", "--dhcp on", someCards, nil, []string{"--no-address for a card with no fixed address"}, nil},
		{"both", "eth0", "--address 192.0.2.11/24 --no-address --dhcp on", someCards, nil, []string{"--no-address for a card with no fixed address"}, nil},
		{"a removal that the command also gives", "eth0", "--address 2001:db8::10/64 --dhcp off --remove 2001:DB8::10/64", someCards, nil,
			[]string{"contradict each other"}, nil},
		{"a base that is no revision", "eth0", "--no-address --dhcp on --base x", someCards, nil, []string{"the revision that config cards prints"}, nil},
	} {
		t.Run(x.name, func(t *testing.T) {
			changesServer(t, 67, cardAnswers(x.configuration, x.rows...), "")
			code, out, errOut := runDrift(t, cardArgs(x.card, x.args)...)
			if code != 2 || out != "" || len(posted()) != 0 {
				t.Errorf("exit %d, stdout %q, posted %q", code, out, posted())
			}
			shown := commandsBare(errOut)
			wantIn(t, shown, x.want...)
			for _, w := range x.not {
				if strings.Contains(shown, w) {
					t.Errorf("stderr holds %q:\n%s", w, errOut)
				}
			}
		})
	}
	t.Run("an older server", func(t *testing.T) {
		changesServer(t, 66, cardAnswers(someCards), "")
		code, _, errOut := runDrift(t, cardArgs("eth0", "--no-address --dhcp on")...)
		if code != 2 || len(posted()) != 0 || !strings.Contains(errOut, "config card reads the card before it writes it, which needs revision 67 or later; nothing was sent") {
			t.Errorf("exit %d, posted %q, %q", code, posted(), errOut)
		}
	})
}

// TestConfigCardPrintedCommands: the commands that the stop prints are run as printed, and do what it says.
func TestConfigCardPrintedCommands(t *testing.T) {
	for label, want := range map[string]string{
		"To put 192.0.2.11/24 in place of 192.0.2.10/24 and keep the rest: ": `{"act":"set","addresses":["192.0.2.11/24","2001:db8::10/64"],"card":"eth0","dhcp":false,"gateways":["192.0.2.1"],"machine":"mch_w"}`,
		"To keep what it has: ": `{"act":"set","addresses":["192.0.2.11/24","192.0.2.10/24","2001:db8::10/64"],"card":"eth0","dhcp":false,"gateways":["192.0.2.1"],"machine":"mch_w"}`,
		"To take them away: ":   `{"act":"set","addresses":["192.0.2.11/24"],"card":"eth0","dhcp":false,"machine":"mch_w"}`,
	} {
		changesServer(t, 67, cardAnswers(someCards), cardRow("eth0", "7", cardWritten))
		_, _, errOut := runDrift(t, cardArgs("eth0", "--address 192.0.2.11/24 --dhcp off")...)
		_, line, ok := strings.Cut(errOut, label+"bronzewardctl ")
		if !ok {
			t.Fatalf("no %q in %s", label, errOut)
		}
		line, _, _ = strings.Cut(line, "\n")
		args := strings.Fields(strings.ReplaceAll(line, "'", "")) // no printed value holds a space
		if code, _, errOut := runDrift(t, args...); code != 0 || !slices.Equal(posted(), []string{want}) {
			t.Errorf("%s: %q: exit %d, %q, posted %q", label, args, code, errOut, posted())
		}
	}
}

// TestConfigCardNotedCardPrintsNoCommandLine: a card that the list gives a note gets no command line, where the
// command stops and where the server refuses the write as stale. The note and what to do stand in their place.
func TestConfigCardNotedCardPrintsNoCommandLine(t *testing.T) {
	const note = "The addresses cannot be changed here."
	noted := strings.Replace(someCards, `"dhcp":false},`, `"dhcp":false,"addressNote":"`+note+`"},`, 1)
	const both = "--address 192.0.2.10/24 --address 2001:db8::10/64 "
	const three = both + "--address 192.0.2.11/24 "
	stale := func(members string) string { return changeRefusal("409", "conflict", `"rule":"stale-base",`+members) }
	for _, x := range []struct {
		name, args, post string
		rows             []string
		want             []string
	}{
		{"another in place of one", "--address 192.0.2.11/24 --dhcp off", "", nil, []string{"Goes: ", "Comes: 192.0.2.11/24"}},
		{"one address left out", "--address 192.0.2.10/24 --gateway 192.0.2.1 --dhcp off", "", nil, []string{"Goes: 2001:db8::10/64"}},
		{"the gateway left out", both + "--dhcp off", "", nil, []string{"Goes: gateway 192.0.2.1"}},
		{"the gateway replaced", both + "--gateway 192.0.2.2 --dhcp off", "", nil, []string{"Comes: gateway 192.0.2.2"}},
		{"to write it", three + "--gateway 192.0.2.1 --dhcp off --base 3", "", nil, []string{"No change of eth0 waits"}},
		{"to replace it", "--address 192.0.2.20/24 --address 2001:db8::10/64 --address 192.0.2.11/24 --dhcp on", "",
			[]string{cardRow("eth0", "3", waitSets)}, []string{"A change of eth0 waits already, at revision 3."}},
		{"stale, the texts moved", three + "--gateway 192.0.2.1 --dhcp off",
			stale(`"card":"eth0","now":{"addresses":["192.0.2.10/24"],"gateways":[],"dhcp":true},`), nil,
			[]string{"Not changed: eth0 has changed since it was read. It now has: 192.0.2.10/24, DHCP on."}},
		{"stale, another change waits", three + "--gateway 192.0.2.1 --dhcp off", stale(`"change":"chg_eth0","revision":3,`), nil,
			[]string{"Not changed: the change that was there is gone."}},
	} {
		t.Run(x.name, func(t *testing.T) {
			answers := cardAnswers(noted, x.rows...)
			if x.post != "" {
				answers["POST "+changesPath] = x.post
			}
			changesServer(t, 73, answers, "")
			code, _, errOut := runDrift(t, cardArgs("eth0", x.args)...)
			if code == 0 || (len(posted()) != 0) != (x.post != "") {
				t.Fatalf("exit %d, posted %q, %q", code, posted(), errOut)
			}
			wantIn(t, errOut, append(x.want, "eth0: "+note, "No command is printed for this card: decide whether to keep what the shared fragment "+
				"gives or to take it away, read the values in the list of this machine's network cards, and type the command yourself.")...)
			if strings.Contains(errOut, "bronzewardctl --context") {
				t.Errorf("a command line:\n%s", errOut)
			}
		})
	}
}

// TestConfigCardLinesOfAStoppedRepeat: a repeat judges the card by the texts, and the change that waits is probably
// its first send's. Every line that it prints names that change, and the command that stands there sends.
func TestConfigCardLinesOfAStoppedRepeat(t *testing.T) {
	first := cardRow("eth0", "7", `,"addresses":["192.0.2.10/24"],"gateways":[],"dhcp":false`)
	repeat := []string{"--idempotency-key", "BWSYNTHkey0000000000AA", "--expect-epoch", recoveryEpochHeader, "--expect-principal", "svc_BWSYNTH"}
	// --remove names a gateway of the texts, which the change that waits does not hold.
	// A repeat takes the IDs that the outcome-unknown block printed.
	typed := []string{"config", "card", clusterA, "eth0", "--machine", "mch_w", "--address", "192.0.2.10/24", "--remove", "192.0.2.1", "--dhcp", "off"}
	for _, label := range []string{"To take them away: ", "To keep what it has: "} {
		t.Run(label, func(t *testing.T) {
			changesServer(t, 73, cardAnswers(someCards, first), "")
			code, _, errOut := runDrift(t, append(slices.Clone(typed), repeat...)...)
			_, line, ok := strings.Cut(errOut, label+"bronzewardctl ")
			if code != 2 || len(posted()) != 0 || !ok {
				t.Fatalf("exit %d, posted %q, %q", code, posted(), errOut)
			}
			wantIn(t, errOut, "A change of eth0 waits, at revision 7: ")
			line, _, _ = strings.Cut(line, "\n")
			args := strings.Fields(strings.ReplaceAll(line, "'", ""))
			if code, _, errOut := runDrift(t, args...); code != 0 || len(posted()) != 1 {
				t.Errorf("%q: exit %d, %q, posted %q", args, code, errOut, posted())
			}
		})
	}
}

// TestConfigCardServerGoneBack: a write that holds was is not sent to a server that serves an earlier revision by the
// time of the send, which refuses the member.
func TestConfigCardServerGoneBack(t *testing.T) {
	changesServer(t, 73, cardAnswers(someCards), cardRow("eth0", "7", cardWritten))
	// The identity is read between the command's read of the revision and the send's own.
	recoveryRevisionByPath = map[string]int{"/api/v1/identity": 72}
	code, _, errOut := runDrift(t, cardArgs("eth0", "--address 192.0.2.10/24 --address 2001:db8::10/64 --gateway 192.0.2.1 --dhcp on")...)
	if code == 0 || len(posted()) != 0 || !strings.Contains(errOut, "needs revision 73") {
		t.Errorf("exit %d, %q, posted %q", code, errOut, posted())
	}
}

// TestConfigCardServerGoneForward: a server that takes was by the time the card is read is sent what was read,
// although it served an earlier revision when the command began.
func TestConfigCardServerGoneForward(t *testing.T) {
	changesServer(t, 72, cardAnswers(someCards), cardRow("eth0", "7", strings.Replace(cardWritten, `"dhcp":false`, `"dhcp":true`, 1)))
	recoveryRevisionByPath = map[string]int{cardsPath: 73}
	code, _, errOut := runDrift(t, cardArgs("eth0", "--address 192.0.2.10/24 --address 2001:db8::10/64 --gateway 192.0.2.1 --dhcp on")...)
	if code != 0 || len(posted()) != 1 || !strings.Contains(posted()[0], `"was":{`) {
		t.Errorf("exit %d, %q, posted %q", code, errOut, posted())
	}
}

// TestConfigCardServerGoneBackAtTheCard: the server took was when the command began and no longer does when the card
// is read: the write still holds what was read, so it is not sent.
func TestConfigCardServerGoneBackAtTheCard(t *testing.T) {
	changesServer(t, 73, cardAnswers(someCards), cardRow("eth0", "7", cardWritten))
	recoveryRevisionByPath = map[string]int{cardsPath: 72}
	code, _, errOut := runDrift(t, cardArgs("eth0", "--address 192.0.2.10/24 --address 2001:db8::10/64 --gateway 192.0.2.1 --dhcp on")...)
	if code == 0 || len(posted()) != 0 || !strings.Contains(errOut, "needs revision 73") {
		t.Errorf("exit %d, %q, posted %q", code, errOut, posted())
	}
}

// TestConfigCardKeepsNoAddress: where nothing fixed is left to give, the command that keeps still says so.
func TestConfigCardKeepsNoAddress(t *testing.T) {
	changesServer(t, 67, cardAnswers(cardsAnswer(`"ownText":"read","readable":true,"cards":[{"name":"eth0","addresses":[],"gateways":["192.0.2.1"],"dhcp":true}],"otherCards":{"dhcp":true}`)), cardRow("eth0", "7", cardWritten))
	_, _, errOut := runDrift(t, cardArgs("eth0", "--no-address --dhcp on")...)
	_, line, ok := strings.Cut(errOut, "To keep what it has: bronzewardctl ")
	if !ok {
		t.Fatalf("no command that keeps in %s", errOut)
	}
	line, _, _ = strings.Cut(line, "\n")
	args := strings.Fields(strings.ReplaceAll(line, "'", ""))
	want := `{"act":"set","addresses":[],"card":"eth0","dhcp":true,"gateways":["192.0.2.1"],"machine":"mch_w"}`
	if code, _, errOut := runDrift(t, args...); code != 0 || !slices.Equal(posted(), []string{want}) {
		t.Errorf("%q: exit %d, %q, posted %q", args, code, errOut, posted())
	}
}

// TestConfigCardAfterAnother: a change that waits is replaced only with its revision, and a repeat judges the card again.
func TestConfigCardAfterAnother(t *testing.T) {
	row := cardRow("eth0", "3", waitSets)
	const cmd = "bronzewardctl --context lab config card alpha 'eth0' --machine 'w-1' "
	for _, x := range []struct {
		name, args string
		rows       []string
		want       []string
	}{
		{"without --base", "--address 192.0.2.20/24 --dhcp off", []string{row}, []string{
			"A change of eth0 waits already, at revision 3.\n", "changed this at 2026-12-30T05:00:00Z: Set to 192.0.2.20/24, DHCP on.\n",
			"To replace it: " + cmd + "--address '192.0.2.20/24' --dhcp off --base '3'\n"}},
		{"after it changed", "--address 192.0.2.20/24 --dhcp on --base 2", []string{row}, []string{
			"The change that waits for eth0 is at revision 3, not 2.", "To replace it: " + cmd + "--address '192.0.2.20/24' --dhcp on --base '3'\n"}},
		{"what would go is said first", "--address 192.0.2.11/24 --dhcp on", []string{row}, []string{
			"eth0 has 192.0.2.20/24 in the change that waits that", "To take them away: " + cmd, "--base '3' --remove '192.0.2.20/24'"}},
		{"after it was undone", "--address 192.0.2.10/24 --address 2001:db8::10/64 --gateway 192.0.2.1 --dhcp off --base 3", nil, []string{
			"No change of eth0 waits, so there is none at revision 3 to replace.", "To write it: " + cmd + "--address '192.0.2.10/24' --address '2001:db8::10/64' --gateway '192.0.2.1' --dhcp off\n"}},
		{"after it was undone, where the texts' values would go", "--address 192.0.2.20/24 --dhcp on --base 3", nil, []string{
			"No change of eth0 waits, so there is none at revision 3 to replace.", "eth0 has 192.0.2.10/24, 2001:db8::10/64, gateway 192.0.2.1 that",
			"To take them away: " + cmd}},
	} {
		t.Run(x.name, func(t *testing.T) {
			changesServer(t, 67, cardAnswers(someCards, x.rows...), "")
			code, out, errOut := runDrift(t, cardArgs("eth0", x.args)...)
			if code != 2 || out != "" || len(posted()) != 0 {
				t.Fatalf("exit %d, stdout %q, posted %q, %q", code, out, posted(), errOut)
			}
			shown := commandsBare(errOut)
			wantIn(t, shown, append(x.want, "Nothing was sent.")...)
			if strings.Contains(x.name, "would go") && (strings.Contains(shown, "To replace it:") || strings.Contains(shown, "To write it:")) {
				t.Errorf("a retry that cannot succeed:\n%s", errOut)
			}
		})
	}
	// A repeat without --base reads the cards again and judges by the texts alone: the change that waits for the card is
	// probably its first send's. With --base it is the request as it was.
	repeat := []string{"--idempotency-key", "BWSYNTHkey0000000000AA", "--expect-epoch", recoveryEpochHeader, "--expect-principal", "svc_BWSYNTH"}
	whole := "--address 192.0.2.10/24 --address 2001:db8::10/64 --gateway 192.0.2.1 --dhcp on"
	for _, x := range []struct {
		name, args string
		revision   int
		code       int
		read, saw  bool
	}{
		{"a repeat", whole, 73, 0, true, true},
		{"a repeat on a server that takes no was", whole, 67, 0, true, false},
		{"a repeat that would leave a value out", "--address 192.0.2.10/24 --dhcp off", 73, 2, true, false},
		{"a repeat with --base", "--address 192.0.2.10/24 --dhcp off --base 7", 73, 0, false, false},
	} {
		t.Run(x.name, func(t *testing.T) {
			seen := changesServer(t, x.revision, cardAnswers(someCards), cardRow("eth0", "7", cardWritten))
			code, out, errOut := runDrift(t, append(append([]string{"config", "card", clusterA, "eth0", "--machine", "mch_w"}, strings.Fields(x.args)...), repeat...)...)
			sent := strings.Join(posted(), "")
			if code != x.code || slices.Contains(seen(), "GET "+cardsPath) != x.read || strings.Contains(out, "new card") ||
				strings.Contains(sent, `"was":{`) != x.saw || (sent == "") != (x.code != 0) {
				t.Errorf("exit %d, %q, %q, posted %q, asked %v", code, out, errOut, sent, seen())
			}
			if x.code != 0 {
				wantIn(t, errOut, "Nothing was sent.", "Whether the first send arrived is not known.")
				if strings.Contains(commandsBare(errOut), "--idempotency-key") {
					t.Errorf("a command that repeats:\n%s", errOut)
				}
			}
		})
	}
	t.Run("an unknown outcome prints the command with the cards' own words", func(t *testing.T) {
		a := cardAnswers(someCards)
		a["POST "+changesPath] = changeRefusal("500", "internal", "")
		changesServer(t, 67, a, "")
		code, _, errOut := runDrift(t, cardArgs("eth7", "--address 192.0.2.11/24 --address 2001:db8::11/64 --dhcp off")...)
		for _, w := range []string{"outcome unknown", "'" + clusterA + "'", "'mch_w'", "'192.0.2.11/24'", "'2001:db8::11/64'",
			"It reads the card again before it sends, and can then stop and send nothing. To run it again:"} {
			if code != 3 || !strings.Contains(errOut, w) {
				t.Errorf("exit %d, stderr lacks %q:\n%s", code, w, errOut)
			}
		}
	})
}

// TestConfigCardNothingLostUnsaid runs every pair of the state that the command reads and the state that its write
// finds, without --base and with it. The server takes a write only by the rule of its unmoved: no --base where no
// change waits, and --base equal to the revision of the one that does. So where the write is taken, it must give every
// address that the card then has.
func TestConfigCardNothingLostUnsaid(t *testing.T) {
	// What the card has: by the texts, by the change at revision 3, and by a later one at revision 4.
	has := map[string]string{"": "192.0.2.10/24", "3": "192.0.2.30/24", "4": "192.0.2.40/24"}
	published := cardsAnswer(`"ownText":"read","readable":true,"cards":[{"name":"eth0","addresses":["192.0.2.10/24"],"gateways":[],"dhcp":false}],"otherCards":{"dhcp":false}`)
	rows := func(revision string) []string {
		if revision == "" {
			return nil
		}
		return []string{cardRow("eth0", revision, `,"addresses":["`+has[revision]+`"],"gateways":[],"dhcp":false`)}
	}
	taken := 0
	for _, read := range []string{"", "3"} {
		for _, found := range []string{"", "3", "4"} { // no change, the one that was read, a later one
			for _, base := range []string{"", "2", "3", "4"} {
				for _, typed := range []string{has[""], has["3"], has["4"]} {
					changesServer(t, 67, cardAnswers(published, rows(read)...), cardRow("eth0", "7", cardWritten))
					args := "--dhcp off --address " + typed
					if base != "" {
						args += " --base " + base
					}
					runDrift(t, cardArgs("eth0", args)...)
					if len(posted()) == 0 {
						continue
					}
					var sent struct {
						Addresses    []string
						BaseRevision *int
					}
					if err := json.Unmarshal([]byte(posted()[0]), &sent); err != nil {
						t.Fatal(err)
					}
					unmoved := found == "" && sent.BaseRevision == nil ||
						found != "" && sent.BaseRevision != nil && strconv.Itoa(*sent.BaseRevision) == found
					if !unmoved {
						continue // the server answers stale-base and writes nothing
					}
					taken++
					if !slices.Contains(sent.Addresses, has[found]) {
						t.Errorf("read %q, found %q, --base %q, typed %s: the write takes %s away unsaid", read, found, base, typed, has[found])
					}
				}
			}
		}
	}
	// Taken only where the state stayed: the texts' value without --base, and the change's value with its revision.
	if taken != 2 {
		t.Errorf("%d writes taken, want 2", taken)
	}
}

package compile

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// The fragments of these tests: each a list, with its items.
func udev(rules string) string { return "machine:\n  udev: {rules: [" + rules + "]}\n" }
func nics(each string) string  { return "machine:\n  network: {interfaces: [" + each + "]}\n" }
func pods(nets string) string  { return "cluster:\n  network: {podSubnets: [" + nets + "]}\n" }
func service(name string) string {
	return "apiVersion: v1alpha1\nkind: ExtensionServiceConfig\nname: " + name + "\nenvironment: [A=1]\n"
}
func words(args string) string {
	return "apiVersion: v1alpha1\nkind: ContainerConfig\nname: x\nimage: docker.io/library/nginx:1.27\nargs: [" + args + "]\n"
}
func staticPod(words string) string {
	return "apiVersion: v1alpha1\nkind: KubeStaticPodConfig\nname: x\npod:\n  apiVersion: v1\n  kind: Pod\n  metadata: {name: x}\n" +
		"  spec: {containers: [{name: c, image: i, " + words + "}]}\n"
}
func admission(namespace string) string {
	return "cluster:\n  apiServer: {admissionControl: [{name: BWSYNTH, configuration: {namespaces: [" + namespace + "]}}]}\n"
}

// overImport is the generated configuration with own in it as the import base, and each document as a fragment.
func overImport(t *testing.T, generated []byte, own string, documents ...string) Input {
	t.Helper()
	plain := func(text string) Source { return source(t, text, ingest.Declarations{}, nil) }
	m, err := Compose(mustResolve(t, plain(string(generated))), []ingest.Resolved{mustResolve(t, plain(own))})
	if err != nil {
		t.Fatal(err)
	}
	in := Input{Base: plain(string(m.bytes())), Mode: ModeMetal, Contract: testContract}
	for i, d := range documents {
		s := plain(d)
		s.Name = "layer-" + string(rune('a'+i))
		s.Revision += s.Name // two layers of one text are two revisions
		in.Fragments = append(in.Fragments, s)
	}
	return in
}

// An output that holds an item of a list of the import base more often than the import base is refused,
// and only that (compilation.md §6 step 7).
func TestCompileRefusesARepeatedList(t *testing.T) {
	const a, b, c = "BWSYNTH-a", "BWSYNTH-b", "BWSYNTH-c"
	const eth0, eth1 = "{interface: eth0, addresses: [10.0.0.1/24]}", "{interface: eth1, addresses: [10.0.0.2/24]}"
	const bus0, bus1 = "{deviceSelector: {busPath: 00:*}, addresses: [10.0.0.1/24]}", "{deviceSelector: {busPath: 01:*}, addresses: [10.0.0.1/24]}"
	const vlan = "{interface: eth0, vlans: [{vlanId: 10, addresses: [10.0.0.1/24]}]}"
	const noRules, noNICs = "machine:\n  udev: {$patch: delete}\n", "machine:\n  network: {interfaces: {$patch: delete}}\n"
	const sysctls, file = "machine:\n  sysctls: {a: b}\n", "machine:\n  files: [{path: /var/a, permissions: 0o600, op: create, content: a}]\n"
	const rules, addresses = "/machine/udev/rules", "/machine/network/interfaces/0/addresses"
	generated := generatedBase(t)
	for _, x := range []struct {
		name, own string
		fragments []string
		path, by  string // the place refused and the fragments named, "" where it passes
	}{
		{"whole overlap", udev(a), []string{udev(a)}, rules, "layer-a"},
		{"another list", udev(a), []string{sysctls}, "", ""},
		{"another item", udev(a), []string{udev(b)}, "", ""},
		{"partial overlap", udev(a + ", " + b), []string{udev(b + ", " + c)}, rules, "layer-a"},
		{"partial overlap, another setting beside", udev(a), []string{udev(a) + "  sysctls: {a: b}\n"}, rules, "layer-a"},
		{"two fragments hold it", udev(a), []string{udev(a), udev(b), udev(a)}, rules, "layer-a, layer-c"},
		{"twice in the import base, in no fragment", udev(a + ", " + a), []string{udev(c)}, "", ""},
		{"twice in the import base and in a fragment", udev(a + ", " + a), []string{udev(a)}, rules, "layer-a"},
		{"an empty list", udev(""), []string{udev(a)}, "", ""},
		{"two fragments repeat each other", udev(a), []string{udev(b), udev(b)}, "", ""},
		{"repeated, then deleted, then set", udev(a), []string{udev(a), noRules, udev(a)}, "", ""},
		{"deleted, then set", udev(a), []string{noRules, udev(a)}, "", ""},
		{"deleted, then set twice", udev(a), []string{noRules, udev(a), udev(a)}, rules, "layer-b, layer-c"},
		{"deleted with another list, then set twice", udev(a), []string{noRules + "  sysctls: {a: b}\n", udev(a), udev(a)}, rules, "layer-b, layer-c"},
		{"an address", nics(eth0), []string{nics(eth0)}, addresses, "layer-a"},
		{"an address the fragment gives by an alias", nics(eth0 + ", " + eth1),
			[]string{nics("{interface: eth0, addresses: &a [10.0.0.2/24]}, {interface: eth1, addresses: *a}")},
			"/machine/network/interfaces/1/addresses", "layer-a"},
		{"another address", nics(eth0), []string{nics("{interface: eth0, addresses: [10.0.0.2/24]}")}, "", ""},
		{"an address of an interface by its selector", nics(bus0), []string{nics(bus0)}, addresses, "layer-a"},
		{"an address of another selector", nics(bus0), []string{nics(bus1)}, "", ""},
		{"an address of the second interface", nics(eth0 + ", " + eth1), []string{nics(eth1)}, "/machine/network/interfaces/1/addresses", "layer-a"},
		{"two interfaces of one name", nics(eth0 + ", " + eth0), []string{nics(eth0)}, addresses, "layer-a"},
		{"two interfaces of one name, another address", nics(eth0 + ", " + eth0),
			[]string{nics("{interface: eth0, addresses: [10.0.0.3/24]}")}, "", ""},
		{"interfaces deleted, the second set again", nics(eth0 + ", " + eth1), []string{noNICs, nics(eth1)}, "", ""},
		{"interfaces deleted, one address twice before", nics("{interface: eth0, addresses: [10.0.0.1/24, 10.0.0.1/24]}, " + eth1), []string{noNICs, nics(eth0)}, "", ""},
		{"interfaces deleted and set in the other order", nics(eth0 + ", " + eth1), []string{noNICs, nics(eth1), nics(eth0)}, "", ""},
		{"the same, the first set twice", nics(eth0 + ", " + eth1), []string{noNICs, nics(eth1), nics(eth0), nics(eth0)},
			"/machine/network/interfaces/1/addresses", "layer-c, layer-d"},
		{"a VLAN's address", nics(vlan), []string{nics(vlan)}, "/machine/network/interfaces/0/vlans/0/addresses", "layer-a"},
		{"a mapping", file, []string{file}, "/machine/files", "layer-a"},
		{"a replaced list, equal", pods("10.1.0.0/16"), []string{pods("10.1.0.0/16")}, "", ""},
		{"a replaced list, longer", pods("10.1.0.0/16"), []string{pods("10.2.0.0/16, 10.1.0.0/16")}, "", ""},
		{"a list replaced twice", pods("10.1.0.0/16"), []string{pods("10.2.0.0/16"), pods("10.1.0.0/16")}, "", ""},
		{"a list of another document", service("x"), []string{service("x")}, "/environment", "layer-a"},
		{"the same list of another name", service("x"), []string{service("y")}, "", ""},
		// Deleted first: two layers that both set the words are a merge refusal (contract-merge).
		{"a container's words", words("--a, x"), []string{"apiVersion: v1alpha1\nkind: ContainerConfig\nname: x\nargs: {$patch: delete}\n", words("--b, x, x")}, "", ""},
		{"a static pod's args", staticPod("args: [--a, x]"), []string{staticPod("args: [--a, x, --b, x]")}, "", ""},
		{"a static pod's command", staticPod("command: [--a, x]"), []string{staticPod("command: [--a, x, --b, x]")}, "", ""},
	} {
		t.Run(x.name, func(t *testing.T) {
			in := overImport(t, generated, x.own, x.fragments...)
			if x.path == "" {
				if _, err := Compile(in); err != nil {
					t.Fatal(err)
				}
				return
			}
			e := refusal(t, in, RuleRepeat, "BWSYNTH-", "10.0.0")
			if len(e.Paths) != 1 || !strings.HasSuffix(e.Paths[0], x.path) || !strings.HasSuffix(e.Message, ", which "+x.by+" also sets") {
				t.Errorf("paths %q, message %q", e.Paths, e.Message)
			}
		})
	}
}

// An admission plugin is found by its name. The generated configuration holds the plugins in a document of
// their own, beside which the older field is not valid, so this composes without it.
func TestRepeatedListOfAnAdmissionPlugin(t *testing.T) {
	for namespace, refused := range map[string]bool{"BWSYNTH-a": true, "BWSYNTH-b": false} {
		sources := []Source{source(t, "version: v1alpha1\nmachine: {type: controlplane}\n"+admission("BWSYNTH-a"), ingest.Declarations{}, nil),
			source(t, admission(namespace), ingest.Declarations{}, nil)}
		real := []ingest.Resolved{mustResolve(t, sources[0]), mustResolve(t, sources[1])}
		m, err := Compose(real[0], real[1:])
		if err != nil {
			t.Fatal(err)
		}
		var e *Error
		if errors.As(repeatRefusal(sources, real, m.bytes()), &e) != refused ||
			refused && !slices.Equal(e.Paths, []string{"doc[0]/cluster/apiServer/admissionControl/0/configuration/namespaces"}) {
			t.Errorf("%s: got %v, refused wanted: %v", namespace, e, refused)
		}
	}
}

// Only Talos's own lists are merged by a key: a plugin's settings of the same name are appended, so their
// entries are compared whole.
func TestRepeatedListIsNotKeyedInAPluginsSettings(t *testing.T) {
	plugin := func(mode string) string {
		return "cluster:\n  apiServer: {admissionControl: [{name: BWSYNTH, configuration: " +
			"{interfaces: [{interface: eth0, addresses: [BWSYNTH-a], mode: " + mode + "}]}}]}\n"
	}
	sources := []Source{source(t, "version: v1alpha1\nmachine: {type: controlplane}\n"+plugin("first"), ingest.Declarations{}, nil),
		source(t, plugin("second"), ingest.Declarations{}, nil)}
	real := []ingest.Resolved{mustResolve(t, sources[0]), mustResolve(t, sources[1])}
	m, err := Compose(real[0], real[1:])
	if err != nil {
		t.Fatal(err)
	}
	if err := repeatRefusal(sources, real, m.bytes()); err != nil {
		t.Error(err)
	}
}

// One refusal names every repeated list of the machine, and what to do.
func TestCompileNamesEveryRepeatedList(t *testing.T) {
	e := refusal(t, overImport(t, generatedBase(t), udev("BWSYNTH-a")+"---\n"+service("x"), udev("BWSYNTH-a"), service("x")), RuleRepeat, "BWSYNTH-a", "A=1")
	if len(e.Paths) != 2 || e.Input != "fragment[0]" || !strings.HasSuffix(e.Message, ". For this machine, select in a fragment's place "+
		"one without the entries that would then come twice, or stop selecting it if nothing else in it is wanted: "+
		"the machine configuration at "+e.Paths[0]+
		", which layer-a also sets; ExtensionServiceConfig at "+e.Paths[1]+", which layer-b also sets") {
		t.Fatalf("paths %q, input %q, message %q", e.Paths, e.Input, e.Message)
	}
}

// An item that is a reference's value is compared by the value, and only its place is named.
func TestCompileNamesNoRepeatedValue(t *testing.T) {
	const secret = "BWSYNTH-secret-item"
	decl := refs(map[string]ingest.Reference{"app/v": ref(provider.KindString)})
	values := map[string]provider.Value{"app/v": value(t, provider.KindString, secret)}
	in := layers(t)
	in.Base = source(t, strings.Replace(string(generatedBase(t)), "\nmachine:\n", "\nmachine:\n    udev:\n        rules: [!bwref app/v]\n", 1), decl, values)
	in.Fragments = append(in.Fragments, source(t, udev("!bwref app/v"), decl, values))
	if e := refusal(t, in, RuleRepeat, secret); !slices.Equal(e.Paths, []string{"doc[0]/machine/udev/rules"}) {
		t.Errorf("paths %q", e.Paths)
	}
}

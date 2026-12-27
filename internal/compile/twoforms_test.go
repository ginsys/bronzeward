package compile

import (
	"encoding/base64"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/cryptotest"
	"time"

	coreconfig "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"github.com/siderolabs/talos/pkg/machinery/config/validation"
)

const authentication = "apiVersion: v1alpha1\nkind: KubeAuthenticationConfig\nconfiguration:\n" +
	"  apiVersion: apiserver.config.k8s.io/v1\n  kind: AuthenticationConfiguration\n  anonymous: {enabled: false}\n"

// oldBase is a generated control-plane configuration that writes every setting in the old form,
// as a machine of contract v1.13 holds it.
func oldBase(t *testing.T) []byte {
	t.Helper()
	cryptotest.SetGlobalRandom(t, 1)
	vc, err := coreconfig.ParseContractFromVersion("v1.13")
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := secrets.NewBundle(secrets.NewFixedClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), vc)
	if err != nil {
		t.Fatal(err)
	}
	in, err := generate.NewInput("compile-test", "https://192.0.2.20:6443", "1.37.1",
		generate.WithInstallDisk("/dev/sda"), generate.WithSecretsBundle(bundle), generate.WithVersionContract(vc))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := in.Config(machine.TypeControlPlane)
	if err != nil {
		t.Fatal(err)
	}
	b, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The documents and fields of the pairs, each with a value that no refusal may hold.
func oldSysctl(name string) string { return "machine:\n  sysctls: {" + name + ": \"§old§\"}\n" }
func newSysctl(name string) string {
	return "apiVersion: v1alpha1\nkind: SysctlConfig\nparams: {" + name + ": \"§new§\"}\n"
}
func oldSysfs(name string) string { return "machine:\n  sysfs: {" + name + ": \"§old§\"}\n" }
func newSysfs(name string) string {
	return "apiVersion: v1alpha1\nkind: SysfsConfig\nparams: {" + name + ": \"§new§\"}\n"
}
func oldEnv(name string) string { return "machine:\n  env: {" + name + ": \"§old§\"}\n" }
func newEnv(name string) string {
	return "apiVersion: v1alpha1\nkind: EnvironmentConfig\nvariables: {" + name + ": \"§new§\"}\n"
}
func oldMirror(host string) string {
	return "machine:\n  registries: {mirrors: {" + host + ": {endpoints: [\"https://old.example\"]}}}\n"
}
func newMirror(host string) string {
	return "apiVersion: v1alpha1\nkind: RegistryMirrorConfig\nname: " + host + "\nendpoints: [{url: \"https://new.example\"}]\n"
}
func oldLogin(host string) string {
	return "machine:\n  registries: {config: {" + host + ": {auth: {username: u, password: \"§old-password§\"}}}}\n"
}
func newLogin(host string) string {
	return "apiVersion: v1alpha1\nkind: RegistryAuthConfig\nname: " + host + "\nusername: v\npassword: \"§new-password§\"\n"
}
func oldTLS(host string) string {
	return "machine:\n  registries: {config: {" + host + ": {tls: {insecureSkipVerify: true}}}}\n"
}
func newTLS(host string) string {
	return "apiVersion: v1alpha1\nkind: RegistryTLSConfig\nname: " + host + "\ninsecureSkipVerify: true\n"
}
func oldModule(name string) string {
	return "machine:\n  kernel: {modules: [{name: " + name + "}]}\n"
}
func newModule(name string) string {
	return "apiVersion: v1alpha1\nkind: KernelModuleConfig\nname: " + name + "\n"
}
func oldFile(path string) string {
	return "machine:\n  files: [{path: " + path + ", permissions: 0o600, op: create, content: \"§old§\"}]\n"
}
func newFile(name string) string {
	return "apiVersion: v1alpha1\nkind: EtcFileConfig\nname: " + name + "\nmode: 0o644\ncontents: \"§new§\"\n"
}

const oldRules, newRules = "machine:\n  udev: {rules: [\"§old§\"]}\n",
	"apiVersion: v1alpha1\nkind: UdevRulesConfig\nrules: [\"§new§\"]\n"

// A setting that one text gives in the old form and another in the newer document is refused: only one
// of the two would reach the node as written (ginsys/bronzeward#1705).
func TestCompileRefusesTwoForms(t *testing.T) {
	generated, old := generatedBase(t), oldBase(t)
	// On the old base: Talos refuses an authorizer document beside the old admission control list.
	const noAdmission = "cluster:\n  apiServer: {admissionControl: {$patch: delete}}\n"
	const oldAuthorizers = "cluster:\n  apiServer: {authorizationConfig: [{type: Node, name: node}]}\n"
	const newAuthorizers = "apiVersion: v1alpha1\nkind: KubeAuthorizerConfig\nname: rbac\ntype: RBAC\n"
	ca := certificate(t, generated)
	oldCAs := "cluster:\n  acceptedCAs: [{crt: " + base64.StdEncoding.EncodeToString([]byte(ca)) + "}]\n"
	newCAs := "apiVersion: v1alpha1\nkind: KubeAPIServerCAConfig\nacceptedCAs:\n  - |\n    " +
		strings.ReplaceAll(strings.TrimSpace(ca), "\n", "\n    ") + "\n"
	const imp, a, b = "the import base", "layer-a", "layer-b"

	for _, x := range []struct {
		name      string
		base      []byte
		own       string // what the import holds beside base
		fragments []string
		path      string // the place refused, "" where it composes
		old, new  string // the texts named for each form
	}{
		{"the newer document in the import", generated, newSysctl("vm.max_map_count"), []string{oldSysctl("vm.max_map_count")}, "/machine/sysctls/vm.max_map_count", a, imp},
		{"the old form in the import", generated, oldSysctl("vm.max_map_count"), []string{newSysctl("vm.max_map_count")}, "/machine/sysctls/vm.max_map_count", imp, a},
		{"two fragments", generated, "", []string{oldSysctl("vm.x"), newSysctl("vm.x")}, "/machine/sysctls/vm.x", a, b},
		{"a sysctl spelled two ways", generated, "", []string{oldSysctl("net.ipv4.ip_forward"), newSysctl("net/ipv4/ip_forward")}, "/machine/sysctls/net.ipv4.ip_forward", a, b},
		{"udev rules, other entries", generated, "", []string{oldRules, newRules}, "/machine/udev/rules", a, b},
		// The generated import holds the CA document itself: with it the old list is already not used.
		{"accepted CAs", generated, "", []string{oldCAs, newCAs}, "/cluster/acceptedCAs", a, imp + ", " + b},
		{"authorizers", old, noAdmission, []string{oldAuthorizers, newAuthorizers}, "/cluster/apiServer/authorizationConfig", a, b},
		{"the authentication document", old, "", []string{authentication}, "/cluster/apiServer", imp, a},
		{"a sysfs setting", generated, "", []string{oldSysfs("class.net.lo.mtu"), newSysfs("class.net.lo.mtu")}, "/machine/sysfs/class.net.lo.mtu", a, b},
		{"an environment variable", generated, "", []string{oldEnv("BWSYNTH"), newEnv("BWSYNTH")}, "/machine/env/BWSYNTH", a, b},
		{"a registry mirror", generated, "", []string{oldMirror("r.example"), newMirror("r.example")}, "/machine/registries/mirrors/r.example", a, b},
		{"a registry login", generated, "", []string{oldLogin("r.example"), newLogin("r.example")}, "/machine/registries/config/r.example/auth", a, b},
		{"a registry's TLS", generated, "", []string{oldTLS("r.example"), newTLS("r.example")}, "/machine/registries/config/r.example/tls", a, b},
		{"a kernel module", generated, "", []string{oldModule("dummy"), newModule("dummy")}, "/machine/kernel/modules/dummy", a, b},
		{"a file", generated, "", []string{oldFile("/etc/bwsynth"), newFile("bwsynth")}, "/machine/files/~1etc~1bwsynth", a, b},
		// The import holds both forms: it stays accepted, and a fragment that changes the old one is refused.
		{"both forms in the import", generated, oldSysctl("vm.x") + "---\n" + newSysctl("vm.x"), nil, "", "", ""},
		{"both forms in the import, the newer one changed", generated, oldSysctl("vm.x") + "---\n" + newSysctl("vm.x"), []string{newSysctl("vm.x")}, "", "", ""},
		{"both forms in the import, the old one changed", generated, oldSysctl("vm.x") + "---\n" + newSysctl("vm.x"), []string{oldSysctl("vm.x")}, "/machine/sysctls/vm.x", a, imp},
		{"both forms in one fragment", generated, "", []string{oldSysctl("vm.x") + "---\n" + newSysctl("vm.x")}, "", "", ""},
		{"the old form deleted", generated, oldSysctl("vm.x"), []string{"machine:\n  sysctls: {$patch: delete}\n", newSysctl("vm.x")}, "", "", ""},
		// Other names of one pair, which Talos adds together.
		{"two sysctls", generated, "", []string{oldSysctl("vm.x"), newSysctl("vm.y")}, "", "", ""},
		{"two sysfs settings", generated, "", []string{oldSysfs("class.net.lo.mtu"), newSysfs("class.net.lo.tx_queue_len")}, "", "", ""},
		{"two variables", generated, "", []string{oldEnv("BWSYNTH_A"), newEnv("BWSYNTH_B")}, "", "", ""},
		{"two mirrors", generated, "", []string{oldMirror("r.example"), newMirror("s.example")}, "", "", ""},
		{"two logins", generated, "", []string{oldLogin("r.example"), newLogin("s.example")}, "", "", ""},
		{"a login and TLS of one host", generated, "", []string{oldLogin("r.example"), newTLS("r.example")}, "", "", ""},
		{"two kernel modules", generated, "", []string{oldModule("dummy"), newModule("loop")}, "", "", ""},
		{"two files", generated, "", []string{oldFile("/etc/bwsynth-a"), newFile("bwsynth-b")}, "", "", ""},
		{"a file outside /etc", generated, "", []string{oldFile("/var/bwsynth"), newFile("bwsynth")}, "", "", ""},
		// Lists that Talos adds together.
		{"host entries", generated, "", []string{
			"machine:\n  network: {extraHostEntries: [{ip: 192.0.2.1, aliases: [bwsynth]}]}\n",
			"apiVersion: v1alpha1\nkind: StaticHostConfig\nname: 192.0.2.1\nhostnames: [bwsynth]\n",
		}, "", "", ""},
		{"static pods", generated, "", []string{
			"machine:\n  pods: [{apiVersion: v1, kind: Pod, metadata: {name: x}, spec: {containers: [{name: c, image: i}]}}]\n",
			staticPod("args: [a]"),
		}, "", "", ""},
	} {
		t.Run(x.name, func(t *testing.T) {
			own := x.own
			if own == "" {
				own = "machine:\n  certSANs: [bwsynth.example]\n" // a setting that no case touches
			}
			in := overImport(t, x.base, own, x.fragments...)
			if x.path == "" {
				if _, err := Compile(in); err != nil {
					t.Fatal(err)
				}
				return
			}
			e := refusal(t, in, Rule("two-forms"), "§")
			if want := []string{"doc[0]" + x.path}; !slices.Equal(e.Paths, want) {
				t.Fatalf("paths %q, want %q", e.Paths, want)
			}
			for _, part := range []string{"in the old form by " + x.old, "in the newer document by " + x.new} {
				if !strings.Contains(e.Message, part) {
					t.Fatalf("the refusal does not say %q: %s", part, e.Message)
				}
			}
		})
	}
}

// The table names every field of the old configuration that the pinned library marks as deprecated,
// and nothing else: a library that deprecates another field fails here (ginsys/bronzeward#1705 point 9).
func TestTwoFormsNamesEveryDeprecatedField(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(machineryDir(t), "config", "types", "v1alpha1", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	structs := map[string]*ast.StructType{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if ts, ok := n.(*ast.TypeSpec); ok {
				if st, ok := ts.Type.(*ast.StructType); ok {
					structs[ts.Name.Name] = st
				}
			}
			return true
		})
	}

	// Every deprecated field, one under another deprecated field too: each may have its own newer document.
	var deprecated []string
	var walk func(e ast.Expr, at string, open map[*ast.StructType]bool)
	walk = func(e ast.Expr, at string, open map[*ast.StructType]bool) {
		switch x := e.(type) {
		case *ast.StarExpr:
			walk(x.X, at, open)
		case *ast.ArrayType:
			walk(x.Elt, at, open)
		case *ast.MapType:
			walk(x.Value, at, open)
		case *ast.Ident:
			st := structs[x.Name]
			if st == nil || open[st] {
				return
			}
			open[st] = true
			defer delete(open, st)
			for _, f := range st.Fields.List {
				if f.Tag == nil {
					continue
				}
				tag, err := strconv.Unquote(f.Tag.Value)
				if err != nil {
					t.Fatal(err)
				}
				name, _, _ := strings.Cut(reflect.StructTag(tag).Get("yaml"), ",")
				if name == "" || name == "-" {
					continue
				}
				path := strings.TrimPrefix(at+"."+name, ".")
				if f.Doc != nil && strings.Contains(f.Doc.Text(), "Deprecated:") {
					deprecated = append(deprecated, path)
				}
				walk(f.Type, path, open)
			}
		}
	}
	walk(ast.NewIdent("Config"), "", map[*ast.StructType]bool{})

	named := slices.Clone(notCompared)
	for _, p := range pairs {
		named = append(named, p.old)
	}
	under := func(path, field string) bool { return path == field || strings.HasPrefix(path, field+".") }
	// A field is named itself, or lies under one not compared. A compared one does not cover what is under
	// it, and a name under a field does not stand in for the field, but for these three: each is marked
	// for what the table compares in it.
	wrappers := []string{"machine.kernel", "machine.registries", "machine.udev"}
	for _, field := range deprecated {
		if !slices.Contains(named, field) && !slices.Contains(wrappers, field) &&
			!slices.ContainsFunc(notCompared, func(n string) bool { return under(field, n) }) {
			t.Errorf("the table does not name the deprecated field %s", field)
		}
	}
	for _, n := range named {
		if !slices.ContainsFunc(deprecated, func(field string) bool { return under(n, field) }) {
			t.Errorf("the table names %s, which the library does not mark as deprecated", n)
		}
	}
}

// certificate is the API server CA certificate of a generated configuration.
func certificate(t *testing.T, generated []byte) string {
	t.Helper()
	cfg, err := configloader.NewFromBytes(generated)
	if err != nil {
		t.Fatal(err)
	}
	return string(cfg.K8sAPIServerCAConfig().IssuingCA().Crt)
}

// A comparison cannot decide about a side whose two forms clash: publication would refuse it.
func TestEquivalentDoesNotComposeTwoForms(t *testing.T) {
	clash, one := side(t, eqBase, oldSysctl("vm.x"), newSysctl("vm.x")), side(t, eqBase, newSysctl("vm.x"))
	want(t, Equivalent(one, one), VerdictSame, "")
	want(t, Equivalent(clash, one), VerdictCannotDecide, ReasonNotComposed)
	want(t, Equivalent(one, clash), VerdictCannotDecide, ReasonNotComposed)
}

// Beside the old API server section Talos accepts a KubeAuthenticationConfig and does not use it
// (ginsys/bronzeward#1705 point 5).
func TestAuthenticationBesideTheOldAPIServerSectionIsNotUsed(t *testing.T) {
	cfg, err := configloader.NewFromBytes([]byte(string(oldBase(t)) + "---\n" + authentication))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Validate(ModeMetal, validation.WithLocal()); err != nil {
		t.Fatal(err)
	}
	if cfg.K8sAuthenticationConfig() == nil || cfg.K8sAPIServerConfig() == nil {
		t.Fatal("the configuration does not hold both")
	}
	if cfg.K8sAPIServerConfig().UseAuthenticationConfig() {
		t.Fatal("the API server uses the authentication document")
	}
}

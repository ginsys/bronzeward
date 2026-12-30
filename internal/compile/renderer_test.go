package compile

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/constants"

	"github.com/ginsys/bronzeward/internal/contract"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// moduleLine is the machinery's line of the named module file, split into fields; in go.sum, the
// line of the module's content, not of its go.mod.
func moduleLine(t *testing.T, file string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && f[0] == machineryModule && !strings.HasSuffix(f[1], "/go.mod") {
			return f
		}
	}
	t.Fatalf("%s names no %s line", file, machineryModule)
	return nil
}

// The release records the machinery module version and its checksum (compilation.md §10.2) as
// the build that compiles it holds them: the version go.mod requires and go.sum's h1 checksum of
// the module's content, not of its go.mod.
func TestMachinery(t *testing.T) {
	version, sum, err := Machinery()
	if err != nil {
		t.Fatal(err)
	}
	if want := moduleLine(t, "../../go.mod")[1]; version != want {
		t.Errorf("version %q, go.mod requires %q", version, want)
	}
	if want := moduleLine(t, "../../go.sum")[2]; sum != want {
		t.Errorf("checksum %q, go.sum holds %q", sum, want)
	}
	if !regexp.MustCompile(`^h1:[A-Za-z0-9+/]{43}=$`).MatchString(sum) {
		t.Errorf("checksum %q is not an h1 checksum", sum)
	}
}

// A build that does not say which machinery it holds, or holds a replaced one, records nothing:
// the release would name a renderer it cannot show it ran.
func TestMachineryRefuses(t *testing.T) {
	dep := func(m debug.Module) *debug.BuildInfo { return &debug.BuildInfo{Deps: []*debug.Module{&m}} }
	good := debug.Module{Path: machineryModule, Version: "v1.14.5", Sum: "h1:s7tKS2fe2TjD8mVfD4NG2mF6GMJn5THhsgt4/x5+eUM="}
	if v, s, err := machinery(dep(good), true); err != nil || v != good.Version || s != good.Sum {
		t.Fatalf("a recorded machinery: %q %q %v", v, s, err)
	}
	replaced := good
	replaced.Replace = &debug.Module{Path: "../talos/pkg/machinery"}
	for name, c := range map[string]struct {
		bi *debug.BuildInfo
		ok bool
	}{
		"no build information":  {nil, false},
		"no machinery module":   {&debug.BuildInfo{Deps: []*debug.Module{{Path: "example.com/other", Version: "v1.0.0", Sum: good.Sum}}}, true},
		"a replaced machinery":  {dep(replaced), true},
		"no checksum":           {dep(debug.Module{Path: machineryModule, Version: "v1.14.5"}), true},
		"a development version": {dep(debug.Module{Path: machineryModule, Version: "(devel)", Sum: good.Sum}), true},
		"a checksum of no form": {dep(debug.Module{Path: machineryModule, Version: "v1.14.5", Sum: "h1:short="}), true},
		"a version of no form":  {dep(debug.Module{Path: machineryModule, Version: "v1.13", Sum: good.Sum}), true},
		"a leading zero":        {dep(debug.Module{Path: machineryModule, Version: "v1.013.6", Sum: good.Sum}), true},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := machinery(c.bi, c.ok); err == nil {
				t.Fatal("recorded")
			}
		})
	}
}

// A cluster's contract is supported when the list of supported contracts holds it and the machinery
// is not older than it (compilation.md §10.2, choices §16.25 and §16.33): a newer contract would be
// rendered silently as the machinery's. A machinery newer than the listed contract is a stand-in for
// the library after a bump: v1.14 is still accepted, as itself.
func TestCheckContract(t *testing.T) {
	for _, library := range []string{"v1.14.5", "v1.15.0", "v1.15.0-beta.1"} {
		if err := CheckContract(library, "v1.14"); err != nil {
			t.Errorf("machinery %s, contract v1.14: %v", library, err)
		}
	}
	for _, library := range []string{"v1.15.0", "v1.15.0-beta.1"} {
		if err := CheckContract(library, "v1.15"); err != nil {
			t.Errorf("machinery %s, contract v1.15: %v", library, err)
		}
	}
	for _, c := range [][2]string{
		{"v1.14.5", "v1.15"}, {"v1.14.5", "v1.13"}, {"v1.15.0", "v1.16"}, {"v1.15.0", "v1.13"}, {"v1.14.5", "v2.14"},
		{"v1.14.5", "1.14"}, {"v1.14.5", "v1.14.5"}, {"v1.14.5", ""}, {"v1.14", "v1.14"}, {"", "v1.14"},
		{"v1.13.6", "v1.14"},
	} {
		err := CheckContract(c[0], c[1])
		var e *Error
		if !errors.As(err, &e) || e.Rule != RuleContract {
			t.Errorf("machinery %q, contract %q: %v, want a %s refusal", c[0], c[1], err, RuleContract)
		}
	}
}

// kubelet is a fragment setting the kubelet image to image, in the KubeletConfig document that
// v1.14 keeps it in.
func kubelet(t *testing.T, image string) Source {
	t.Helper()
	return source(t, "apiVersion: v1alpha1\nkind: KubeletConfig\nimage: "+image+"\n", ingest.Declarations{}, nil)
}

// The release's Kubernetes version is the kubelet image tag of the validated configuration, the
// machinery's default when none is set, and must lie in the SupportedWith window of the cluster's
// contract, which validation does not check (compilation.md §10.2). The window is the contract's,
// not the library's: it is asked for the contract and for nothing else.
func TestKubernetesVersion(t *testing.T) {
	base := source(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	for name, c := range map[string]struct {
		frags []Source
		want  string
	}{
		"the generated image":     {nil, "v1.37.1"},
		"an explicit 1.32":        {[]Source{kubelet(t, "ghcr.io/siderolabs/kubelet:v1.32.0")}, "v1.32.0"},
		"the window's last patch": {[]Source{kubelet(t, "ghcr.io/siderolabs/kubelet:v1.37.98")}, "v1.37.98"},
		"a pinned digest":         {[]Source{kubelet(t, "ghcr.io/siderolabs/kubelet:v1.36.1@sha256:"+strings.Repeat("ab", 32))}, "v1.36.1"},
		"a registry with a port":  {[]Source{kubelet(t, "registry.example:5000/kubelet:v1.35.4")}, "v1.35.4"},
		"an explicitly empty one": {[]Source{kubelet(t, `""`)}, "v1.37.1"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := compiled(t, Input{Base: base, Fragments: c.frags, Mode: ModeMetal, Contract: testContract}).KubernetesVersion("v1.14")
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// v1.15's window starts at 1.33 and holds 1.38, which v1.14's does not (ginsys/bronzeward#1212).
func TestKubernetesVersionV115(t *testing.T) {
	base := source(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	for _, version := range []string{"v1.33.0", "v1.38.0"} {
		in := Input{Base: base, Fragments: []Source{kubelet(t, "ghcr.io/siderolabs/kubelet:"+version)}, Mode: ModeMetal, Contract: testContract}
		if got, err := compiled(t, in).KubernetesVersion("v1.15"); err != nil || got != version {
			t.Errorf("%s on v1.15: got %q, %v", version, got, err)
		}
	}
}

// The image is set by a KubeletConfig document or by the document without a kind, the v1alpha1 one:
// a key of another kind's document is not that configuration's (a VirtualMachineProfileConfig of
// Talos v1.15 has a string under `machine`). Where redaction replaced a key on the way, the kind
// included, whether an image is set is hidden, and a second image is refused too.
func TestShownImage(t *testing.T) {
	const (
		legacy  = "version: v1alpha1\nmachine:\n  kubelet:\n    image: a\n"
		kubelet = "apiVersion: v1alpha1\nkind: KubeletConfig\nimage: b\n"
		other   = "apiVersion: v1alpha1\nkind: VirtualMachineProfileConfig\nname: p\nmachine: q35\n"
		nested  = "apiVersion: v1alpha1\nkind: ExampleConfig\nmachine:\n  kubelet:\n    image: c\n"
	)
	for name, c := range map[string]struct {
		redacted, want string
		hidden         bool
	}{
		"a nested image in another kind":        {nested, "", false},
		"a nested image beside the real one":    {kubelet + "---\n" + nested, "b", false},
		"a string machine in another kind":      {legacy + "---\n" + other, "a", false},
		"a string machine alone":                {other, "", false},
		"the KubeletConfig document":            {kubelet + "---\n" + other, "b", false},
		"two images, one of each form":          {legacy + "---\n" + kubelet, "", true},
		"a hidden key in the v1alpha1 document": {"version: v1alpha1\nmachine:\n  \"<redacted:value>\": x\n  kubelet:\n    image: a\n", "", true},
		"a hidden top key of the v1alpha1 one":  {"version: v1alpha1\n\"<redacted:value>\": x\n", "", true},
		"a hidden kind key":                     {"apiVersion: v1alpha1\n\"<redacted:value>\": KubeletConfig\nimage: b\n", "", true},
		"a hidden key of a KubeletConfig":       {"apiVersion: v1alpha1\nkind: KubeletConfig\n\"<redacted:value>\": x\nimage: b\n", "", true},
		"a string machine in the v1alpha1 one":  {"version: v1alpha1\nmachine: q35\n", "", true},
		"a hidden kind value is not read here":  {legacy + "---\napiVersion: v1alpha1\nkind: \"<redacted:value>Config\"\nimage: b\n", "a", false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := shownImage(c.redacted)
			if (err != nil) != c.hidden || got != c.want {
				t.Errorf("got %q, %v; want %q, hidden %v", got, err, c.want, c.hidden)
			}
		})
	}
}

// Where no kubelet image is set, the version is the contract's default, not the library's. That is
// a configuration with neither a KubeletConfig document (validation refuses one without an image)
// nor machine.kubelet.image. An image either of them sets stands. The default here differs from
// the library's, as it does once the library is newer.
func TestKubernetesVersionDefault(t *testing.T) {
	was := contract.Supported[0].Default
	contract.Supported[0].Default = [3]uint64{1, 36, 0}
	t.Cleanup(func() { contract.Supported[0].Default = was })

	whole := string(generatedBase(t))
	docs := strings.Split(whole, "---\n")
	without := slices.DeleteFunc(slices.Clone(docs), func(d string) bool { return strings.Contains(d, "kind: KubeletConfig") })
	if len(without) != len(docs)-1 {
		t.Fatal("the generated base does not hold one KubeletConfig document")
	}
	// A mapping's key is redacted wherever it occurs, here in the document's kind, so the review
	// does not show the image; it is still set, so no version is recorded, the library's default or not.
	hidden := source(t, "machine:\n  nodeAnnotations: !bwref app/m\n",
		refs(map[string]ingest.Reference{"app/m": ref(provider.KindMapping)}),
		map[string]provider.Value{"app/m": value(t, provider.KindMapping, map[string]any{"Kubelet": "synthetic"})})
	for _, version := range []string{"v1.37.1", "v1.36.2", "v" + constants.DefaultKubernetesVersion} {
		in := Input{Base: source(t, whole, ingest.Declarations{}, nil), Fragments: []Source{hidden, kubelet(t, "ghcr.io/siderolabs/kubelet:"+version)},
			Mode: ModeMetal, Contract: testContract}
		got, err := compiled(t, in).KubernetesVersion("v1.14")
		var e *Error
		if !errors.As(err, &e) || e.Rule != RuleKubernetes || e.Message != "the kubelet image cannot be shown" {
			t.Errorf("an image %s the review does not show: got %q, %v", version, got, err)
		}
	}
	for name, c := range map[string]struct {
		base  string
		frags []Source
		want  string
	}{
		"no KubeletConfig":     {strings.Join(without, "---\n"), nil, "v1.36.0"},
		"an image that is set": {whole, nil, "v1.37.1"},
		"an image a fragment sets": {strings.Join(without, "---\n"),
			[]Source{kubelet(t, "ghcr.io/siderolabs/kubelet:v1.35.4")}, "v1.35.4"},
		"an image the main document sets": {strings.Join(without, "---\n"),
			[]Source{source(t, "machine:\n  kubelet:\n    image: ghcr.io/siderolabs/kubelet:v1.34.2\n", ingest.Declarations{}, nil)}, "v1.34.2"},
	} {
		t.Run(name, func(t *testing.T) {
			in := Input{Base: source(t, c.base, ingest.Declarations{}, nil), Fragments: c.frags, Mode: ModeMetal, Contract: testContract}
			got, err := compiled(t, in).KubernetesVersion("v1.14")
			if err != nil || got != c.want {
				t.Errorf("got %q, %v, want %q", got, err, c.want)
			}
		})
	}
}

// Each listed contract's default lies in its window, and is the library's own default while the
// pinned library is of that minor: a patch update that moves it fails here.
func TestContractDefaultKubernetes(t *testing.T) {
	version, _, err := Machinery()
	if err != nil {
		t.Fatal(err)
	}
	pinned, ok := contract.Minor(version)
	if !ok {
		t.Fatalf("the pinned module version %q has no readable minor", version)
	}
	for _, e := range contract.Supported {
		if less(e.Default, e.Min) || !less(e.Default, e.Max) {
			t.Errorf("contract %s: the default %v is outside the window", e.Contract, e.Default)
		}
		got := fmt.Sprintf("%d.%d.%d", e.Default[0], e.Default[1], e.Default[2])
		if e.Contract == pinned && got != constants.DefaultKubernetesVersion {
			t.Errorf("contract %s: the default is %s, the library's is %s", e.Contract, got, constants.DefaultKubernetesVersion)
		}
	}
}

func TestKubernetesVersionRefuses(t *testing.T) {
	base := source(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	placed := source(t, "apiVersion: v1alpha1\nkind: KubeletConfig\nimage: !bwref app/image\n",
		refs(map[string]ingest.Reference{"app/image": ref(provider.KindString)}),
		map[string]provider.Value{"app/image": value(t, provider.KindString, "ghcr.io/siderolabs/kubelet:v1.36.2")})
	for name, c := range map[string]struct {
		frag     Source
		contract string
	}{
		"Kubernetes 1.38":               {kubelet(t, "ghcr.io/siderolabs/kubelet:v1.38.0"), "v1.14"},
		"Kubernetes 1.31":               {kubelet(t, "ghcr.io/siderolabs/kubelet:v1.31.9"), "v1.14"},
		"the window's exclusive end":    {kubelet(t, "ghcr.io/siderolabs/kubelet:v1.37.99"), "v1.14"},
		"Kubernetes 2.32":               {kubelet(t, "ghcr.io/siderolabs/kubelet:v2.32.0"), "v1.14"},
		"a tag that is not a version":   {kubelet(t, "ghcr.io/siderolabs/kubelet:latest"), "v1.14"},
		"a v tag that is not a version": {kubelet(t, "ghcr.io/siderolabs/kubelet:vnext"), "v1.14"},
		"a prerelease":                  {kubelet(t, "ghcr.io/siderolabs/kubelet:v1.36.0-rc.1"), "v1.14"},
		"an image a reference placed":   {placed, "v1.14"},
		"a contract with no window":     {kubelet(t, "ghcr.io/siderolabs/kubelet:v1.36.2"), "v1.16"},
		"Kubernetes 1.32 on v1.15":      {kubelet(t, "ghcr.io/siderolabs/kubelet:v1.32.9"), "v1.15"},
		"Kubernetes 1.39 on v1.15":      {kubelet(t, "ghcr.io/siderolabs/kubelet:v1.39.0"), "v1.15"},
		"a contract of no form":         {kubelet(t, "ghcr.io/siderolabs/kubelet:v1.36.2"), "devel"},
		"a library version":             {kubelet(t, "ghcr.io/siderolabs/kubelet:v1.36.2"), "v1.14.5"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := compiled(t, Input{Base: base, Fragments: []Source{c.frag}, Mode: ModeMetal, Contract: testContract}).KubernetesVersion(c.contract)
			var e *Error
			if !errors.As(err, &e) || e.Rule != RuleKubernetes {
				t.Fatalf("got %q, %v; want a %s refusal", got, err, RuleKubernetes)
			}
			if strings.Contains(err.Error(), "kubelet:") || strings.Contains(err.Error(), "1.3") {
				t.Errorf("the refusal quotes the image: %v", err)
			}
			// A path is text a value could equal (§8.3); the refusal names the field in its fixed
			// message instead.
			if len(e.Paths) != 0 || e.Input != "" {
				t.Errorf("the refusal carries input-shaped text: %+v", e)
			}
		})
	}
	if _, err := (Compiled{}).KubernetesVersion("v1.14"); err == nil {
		t.Error("an empty compilation gave a version")
	}
}

// A configuration whose review cannot be produced (a token naming a reference whose name equals a
// value form, compilation.md §8.3) is refused for that cause, in fixed text that names no path and no
// value; a refusal for the image itself keeps its own text. The control is the same fragment with a
// value that is not its reference's name, which redacts and gives the default version.
func TestKubernetesVersionWithheldReview(t *testing.T) {
	base := source(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	withheld := func(name, secret string) Source {
		return source(t, "machine:\n  nodeLabels:\n    s: !bwref "+name+"\n", strRef(name),
			map[string]provider.Value{name: value(t, provider.KindString, secret)})
	}
	placed := source(t, "apiVersion: v1alpha1\nkind: KubeletConfig\nimage: !bwref app/image\n",
		refs(map[string]ingest.Reference{"app/image": ref(provider.KindString)}),
		map[string]provider.Value{"app/image": value(t, provider.KindString, "ghcr.io/siderolabs/kubelet:v1.36.2")})

	const review = "the configuration review could not be produced, so the kubelet image cannot be checked"
	for name, c := range map[string]struct {
		frag Source
		want string // "" for no refusal
	}{
		"a five-byte reference whose name is its value":     {withheld("abcde", "abcde"), review},
		"a reference whose value is not its name (control)": {withheld("abcde", "abcde-long-value"), ""},
		"an image placed by a reference keeps its own text": {placed, "the kubelet image holds a value"},
	} {
		t.Run(name, func(t *testing.T) {
			c0 := compiled(t, Input{Base: base, Fragments: []Source{c.frag}, Mode: ModeMetal, Contract: testContract})
			got, err := c0.KubernetesVersion("v1.14")
			if c.want == "" {
				if err != nil || got != "v1.37.1" {
					t.Fatalf("got %q, %v; want the default version", got, err)
				}
				return
			}
			var e *Error
			if !errors.As(err, &e) || e.Rule != RuleKubernetes {
				t.Fatalf("got %q, %v; want a %s refusal", got, err, RuleKubernetes)
			}
			if e.Message != c.want {
				t.Errorf("refusal text %q, want %q", e.Message, c.want)
			}
			if len(e.Paths) != 0 || e.Input != "" || strings.Contains(err.Error(), "abcde") {
				t.Errorf("the refusal carries input-shaped text: %+v", e)
			}
		})
	}
}

package compile

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// newerLibrary stands for a build whose library is version, for this test.
func newerLibrary(t *testing.T, version string) {
	t.Helper()
	was := LibraryVersion
	LibraryVersion = func() (string, error) { return version, nil }
	t.Cleanup(func() { LibraryVersion = was })
}

// narrowValues gives contract c the table change leaves of it, for this test.
func narrowValues(t *testing.T, c string, change func(map[string]ValueTable)) {
	t.Helper()
	was := ValueTables
	ValueTables = maps.Clone(was)
	change(ValueTables)
	t.Cleanup(func() { ValueTables = was })
}

const (
	tmpfsVolume = "apiVersion: v1alpha1\nkind: UserVolumeConfig\nname: cache\nvolumeType: tmpfs\nprovisioning:\n  maxSize: 1GiB\n"
	sysctlDoc   = "apiVersion: v1alpha1\nkind: SysctlConfig\nparams:\n  net.ipv4.ip_forward: \"1\"\n"
)

func composedWith(t *testing.T, fragment string) Input {
	t.Helper()
	return Input{
		Base:      source(t, string(generatedBase(t)), ingest.Declarations{}, nil),
		Fragments: []Source{source(t, fragment, ingest.Declarations{}, nil)},
		Mode:      ModeMetal, Contract: testContract,
	}
}

// A value the library knows and the contract's Talos does not is refused once the library is a minor
// above the contract (ginsys/bronzeward#1212). The pinned library refuses the values of the real
// table itself, so a value it accepts stands for one.
func TestCompileRefusesAValueNewerThanTheContract(t *testing.T) {
	narrowValues(t, testContract, func(m map[string]ValueTable) {
		m[testContract] = ValueTable{Refused: map[string]map[string]map[string]string{"UserVolumeConfig": {"volumeType": {"directory": "v1.15"}}}}
	})
	const directory = "apiVersion: v1alpha1\nkind: UserVolumeConfig\nname: cache\nvolumeType: directory\n"
	in := composedWith(t, directory)
	newerLibrary(t, "v1.14.9")
	if _, err := Compile(in); err != nil {
		t.Fatalf("control, the library of the contract's own minor: %v", err)
	}
	newerLibrary(t, "v1.15.0")
	e := refusal(t, in, RuleValue)
	if len(e.Paths) != 1 || !strings.HasSuffix(e.Paths[0], "/volumeType") {
		t.Fatalf("paths %q, want the volumeType field alone", e.Paths)
	}
	want := "a Talos v1.14 node does not know a value of this configuration: UserVolumeConfig at " + e.Paths[0] + ": directory needs Talos v1.15"
	if e.Message != want {
		t.Errorf("message %q, want %q", e.Message, want)
	}
	if _, err := Compile(composedWith(t, sysctlDoc)); err != nil {
		t.Errorf("control, no value of the table: %v", err)
	}
}

// The committed table finds its two values where the contract's decode data has them.
func TestValueTableFindsItsValues(t *testing.T) {
	const stream = tmpfsVolume + "---\napiVersion: v1alpha1\nkind: ExternalVolumeConfig\nname: share\nfilesystemType: nfs\n"
	places, err := undecodable(DecodeData[testContract], ValueTables[testContract].Refused, []byte(stream))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range places {
		got = append(got, p.kind+" "+p.path.String()+" "+p.value+" "+p.since)
	}
	want := []string{"UserVolumeConfig doc[0]/volumeType tmpfs v1.15", "ExternalVolumeConfig doc[1]/filesystemType nfs v1.15"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A newer library with no table for the contract publishes nothing for it.
func TestCompileRefusesANewerLibraryWithNoValueTable(t *testing.T) {
	in := composedWith(t, sysctlDoc)
	narrowValues(t, testContract, func(m map[string]ValueTable) { delete(m, testContract) })
	newerLibrary(t, "v1.14.9")
	if _, err := Compile(in); err != nil {
		t.Fatalf("control, the library of the contract's own minor: %v", err)
	}
	newerLibrary(t, "v1.15.0")
	refusal(t, in, RuleContract)
}

// A list row and a free map key of the data stand as "*" in the table.
func TestCompileMatchesAValueUnderAMapKey(t *testing.T) {
	newerLibrary(t, "v1.15.0")
	narrowValues(t, testContract, func(m map[string]ValueTable) {
		m[testContract] = ValueTable{Refused: map[string]map[string]map[string]string{"SysctlConfig": {"params/*": {"1": "v1.15"}}}}
	})
	e := refusal(t, composedWith(t, sysctlDoc), RuleValue)
	if len(e.Paths) != 1 || !strings.HasSuffix(e.Paths[0], "/params/net.ipv4.ip_forward") {
		t.Errorf("paths %q", e.Paths)
	}
}

// An empty string is a value like any other.
func TestCompileRefusesAnEmptyValueOfTheTable(t *testing.T) {
	newerLibrary(t, "v1.15.0")
	narrowValues(t, testContract, func(m map[string]ValueTable) {
		m[testContract] = ValueTable{Refused: map[string]map[string]map[string]string{"SysctlConfig": {"params/*": {"": "v1.15"}}}}
	})
	refusal(t, composedWith(t, strings.Replace(sysctlDoc, `"1"`, `""`, 1)), RuleValue)
}

// The value and a key of the path are left out where they hold a resolved value (compilation.md §8.3).
func TestValueRefusalRedactsValues(t *testing.T) {
	const secret = "SecretVolumeType"
	red := newRedactor([]Source{{Values: map[string]provider.Value{"app/v": value(t, provider.KindString, secret)}}})
	e := valueError("v1.14", []place{{kind: "Thing", path: ingest.Path{Doc: 1, Pointer: []string{"type"}}, value: secret, since: "v1.15"}}, red)
	if e.Rule != RuleValue || strings.Contains(e.Error(), secret) {
		t.Fatalf("the refusal quotes a value or has the wrong rule: %v", e)
	}
	if want := "Thing at doc[1]/type: its value needs Talos v1.15"; !strings.Contains(e.Message, want) {
		t.Errorf("message %q lacks %q", e.Message, want)
	}

	const spanning = "Thing at doc["
	red = newRedactor([]Source{{Values: map[string]provider.Value{"app/v": value(t, provider.KindString, spanning)}}})
	e = valueError("v1.14", []place{{kind: "Thing", path: ingest.Path{Doc: 1}, value: "x", since: "v1.15"}}, red)
	if strings.Contains(e.Message, spanning) || e.Message == "" || !slices.Equal(e.Paths, []string{"doc[1]"}) {
		t.Errorf("a value spelled across the parts: %q, paths %q", e.Message, e.Paths)
	}
}

// The committed tables hold the two values measured for v1.14 under the v1.15 library (report 6.2).
func TestValueTableOfV114(t *testing.T) {
	got := ValueTables["v1.14"]
	want := map[string]map[string]map[string]string{
		"ExternalVolumeConfig": {"filesystemType": {"nfs": "v1.15"}},
		"UserVolumeConfig":     {"volumeType": {"tmpfs": "v1.15"}},
	}
	if !maps.EqualFunc(got.Refused, want, func(a, b map[string]map[string]string) bool {
		return maps.EqualFunc(a, b, maps.Equal[map[string]string, map[string]string])
	}) {
		t.Errorf("refused %v, want %v", got.Refused, want)
	}
}

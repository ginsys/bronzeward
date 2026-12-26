package compile

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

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

// The pinned library, v1.15.0, accepts tmpfs and nfs volumes; a v1.14 cluster refuses both
// (ginsys/bronzeward#1212). A valid nfs volume needs a mount field v1.14 does not have, so that
// refusal comes first.
func TestCompileRefusesTmpfsAndNFSVolumes(t *testing.T) {
	e := refusal(t, composedWith(t, tmpfsVolume), RuleValue)
	if !strings.Contains(e.Message, "tmpfs needs Talos v1.15") {
		t.Errorf("tmpfs: message %q", e.Message)
	}
	const share = "apiVersion: v1alpha1\nkind: ExternalVolumeConfig\nname: share\nfilesystemType: nfs\nmount:\n  nfs:\n    server: nfs.example\n    path: /srv\n"
	e = refusal(t, composedWith(t, share), RuleDecode)
	if !strings.Contains(e.Message, "ExternalVolumeConfig at ") || !strings.Contains(e.Message, "/mount/nfs") {
		t.Errorf("nfs: message %q", e.Message)
	}
}

// A value the library knows and the contract's Talos does not is refused once the library is a minor
// above the contract (ginsys/bronzeward#1212). The table's values are replaced by one, to control
// the check with a library of each minor.
func TestCompileRefusesAValueNewerThanTheContract(t *testing.T) {
	narrowValues(t, testContract, func(m map[string]ValueTable) {
		m[testContract] = ValueTable{"UserVolumeConfig": {"volumeType": {"directory": "v1.15"}}}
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

// The library reads an enum in any case and writes its own spelling, which is what the table holds.
func TestCompileRefusesAValueInAnyCase(t *testing.T) {
	narrowValues(t, testContract, func(m map[string]ValueTable) {
		m[testContract] = ValueTable{"UserVolumeConfig": {"volumeType": {"directory": "v1.15"}}}
	})
	newerLibrary(t, "v1.15.0")
	refusal(t, composedWith(t, "apiVersion: v1alpha1\nkind: UserVolumeConfig\nname: cache\nvolumeType: DiReCtOrY\n"), RuleValue)
}

// The table finds its two values where the contract's decode data has them.
func TestValueTableFindsItsValues(t *testing.T) {
	const stream = tmpfsVolume + "---\napiVersion: v1alpha1\nkind: ExternalVolumeConfig\nname: share\nfilesystemType: nfs\n"
	places, err := undecodable(DecodeData[testContract], ValueTables[testContract], []byte(stream))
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
		m[testContract] = ValueTable{"SysctlConfig": {"params/*": {"1": "v1.15"}}}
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
		m[testContract] = ValueTable{"SysctlConfig": {"params/*": {"": "v1.15"}}}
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

// entryFaults says what is wrong with a table over the decode data of its contract.
func entryFaults(documents Documents, table ValueTable) []string {
	var faults []string
	for kind, paths := range table {
		for path, values := range paths {
			s := documents[kind][""]
			if s == nil {
				s = documents[kind]["v1alpha1"]
			}
			for _, part := range strings.Split(path, "/") {
				switch {
				case s == nil:
				case s.Kind == ShapeStruct:
					s = s.Fields[part]
				case (s.Kind == ShapeMap || s.Kind == ShapeList) && part == "*":
					s = s.Elem
				default:
					s = nil
				}
			}
			if s == nil || s.Kind != ShapeScalar {
				faults = append(faults, kind+" "+path+": the walk reaches no scalar there")
				continue
			}
			for value := range values {
				var read any
				if err := yaml.Unmarshal([]byte(value), &read); err != nil || read != any(value) {
					faults = append(faults, fmt.Sprintf("%s %s: YAML does not read %q as that string", kind, path, value))
				}
			}
		}
	}
	return faults
}

// Every entry of the table is one the walk can refuse, and one no resolved number, boolean or null
// can spell, so the refusal that names it quotes nothing resolved.
func TestValueTableEntries(t *testing.T) {
	for c, table := range ValueTables {
		for _, fault := range entryFaults(DecodeData[c], table) {
			t.Errorf("%s: %s", c, fault)
		}
	}
	document := Documents{"Thing": {"v1alpha1": {Kind: ShapeStruct, Fields: map[string]*Shape{
		"one": {Kind: ShapeScalar}, "any": {Kind: ShapeAny},
		"rows": {Kind: ShapeList, Elem: &Shape{Kind: ShapeScalar}},
	}}}}
	good := ValueTable{"Thing": {"one": {"nfs": "v1.15"}, "rows/*": {"tmpfs": "v1.15"}}}
	if faults := entryFaults(document, good); len(faults) != 0 {
		t.Errorf("control: %q", faults)
	}
	for _, path := range []string{"any", "rows", "gone", "one/deeper"} {
		if len(entryFaults(document, ValueTable{"Thing": {path: {"nfs": "v1.15"}}})) != 1 {
			t.Errorf("%s is not a scalar the walk reaches, and was accepted", path)
		}
	}
	if len(entryFaults(document, ValueTable{"Other": {"one": {"nfs": "v1.15"}}})) != 1 {
		t.Error("a kind with no decode data was accepted")
	}
	for _, value := range []string{"1", "1.5", "0x10", "true", "False", "null", "~", "", "[a]"} {
		if len(entryFaults(document, ValueTable{"Thing": {"one": {value: "v1.15"}}})) != 1 {
			t.Errorf("the value %q is not a plain string to YAML, and was accepted", value)
		}
	}
}

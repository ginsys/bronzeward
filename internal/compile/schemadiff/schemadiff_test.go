// Package schemadiff holds one check and no code of the product (compilation.md §10.2): the lists
// of values of two Talos modules' published configuration schemas differ only as
// testdata/<contract>.txt records, and a person reads each line of that record.
//
// It does not understand JSON Schema and must not start to. Every node is visited, and each enum and
// const is compared as it is written, at its address. A value whose meaning changed while no list
// did is not seen.
package schemadiff

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/contract"
)

const module = "github.com/siderolabs/talos/pkg/machinery"

// record is a committed difference: the module the build pinned when a person read it, the two
// versions compared, and one line for each address.
type record struct {
	pinned, older, newer string
	lines                []string
}

// parse reads a record, leaving out blank lines and the reasons, which start with "#".
func parse(b []byte) (record, error) {
	var data []string
	for line := range strings.Lines(string(b)) {
		if line = strings.TrimRight(line, "\r\n"); line != "" && !strings.HasPrefix(line, "#") {
			data = append(data, line)
		}
	}
	if len(data) >= 2 {
		pinned, isPinned := strings.CutPrefix(data[0], "pinned ")
		compared, isCompared := strings.CutPrefix(data[1], "compared ")
		older, newer, isPair := strings.Cut(compared, " ")
		if isPinned && isCompared && isPair {
			return record{pinned, older, newer, data[2:]}, nil
		}
	}
	return record{}, errors.New(`a record starts with "pinned <version>" and "compared <older> <newer>"`)
}

// difference lists every enum and const that differs between two schemas, in the order of their
// addresses.
func difference(older, newer []byte) ([]string, error) {
	was, is := map[string]string{}, map[string]string{}
	if err := lists(older, "", was); err != nil {
		return nil, err
	}
	if err := lists(newer, "", is); err != nil {
		return nil, err
	}
	all := maps.Clone(was)
	maps.Copy(all, is)
	var out []string
	for _, at := range slices.Sorted(maps.Keys(all)) {
		had, before := was[at]
		switch now, after := is[at]; {
		case !before:
			out = append(out, "new "+at+" "+now)
		case !after:
			out = append(out, "removed "+at+" "+had)
		case had != now:
			out = append(out, "changed "+at+" "+had+" "+now)
		}
	}
	return out, nil
}

var escape = strings.NewReplacer("~", "~0", "/", "~1")

// lists records every enum and const at or under node, as written, by its address.
func lists(node json.RawMessage, at string, out map[string]string) error {
	switch node = bytes.TrimSpace(node); {
	case bytes.HasPrefix(node, []byte("{")):
		var members map[string]json.RawMessage
		if err := json.Unmarshal(node, &members); err != nil {
			return err
		}
		for word, member := range members {
			address := at + "/" + escape.Replace(word)
			if word == "enum" || word == "const" {
				var written bytes.Buffer
				if err := json.Compact(&written, member); err != nil {
					return err
				}
				out[address] = written.String()
			}
			if err := lists(member, address, out); err != nil {
				return err
			}
		}
	case bytes.HasPrefix(node, []byte("[")):
		var rows []json.RawMessage
		if err := json.Unmarshal(node, &rows); err != nil {
			return err
		}
		for i, row := range rows {
			if err := lists(row, at+"/"+strconv.Itoa(i), out); err != nil {
				return err
			}
		}
	}
	return nil
}

// stale says why the record no longer holds for a build that pins pinned and a difference of lines.
func stale(r record, pinned string, lines []string) error {
	var why []string
	if pinned != r.pinned {
		why = append(why, fmt.Sprintf("the build pins machinery %s, and this was read with %s", pinned, r.pinned))
	}
	if r.pinned != r.older && r.pinned != r.newer {
		why = append(why, fmt.Sprintf("%s is neither of the two compared, %s and %s", r.pinned, r.older, r.newer))
	}
	for _, line := range lines {
		if !slices.Contains(r.lines, line) {
			why = append(why, "+ "+line)
		}
	}
	for _, line := range r.lines {
		if !slices.Contains(lines, line) {
			why = append(why, "- "+line)
		}
	}
	if why == nil {
		return nil
	}
	return errors.New("the record does not hold: read each new line, decide whether an existing field got a new value, " +
		"then update compile.ValueTables and this file. For the keys two layers merge differently, set both versions " +
		"written into experiments/talos-115-release/run/mergerules to the two compared, run " +
		"experiments/talos-115-release/run/mergerules <new directory> and compare with evidence/merge-rules.txt\n" +
		strings.Join(why, "\n"))
}

func TestTheRecordedDifference(t *testing.T) {
	pinned, err := compile.LibraryVersion()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range contract.Supported {
		// A contract of the pinned module's own minor with no table has nothing newer to compare.
		if _, tabled := compile.ValueTables[e.Contract]; !tabled && !contract.Newer(pinned, e.Contract) {
			continue
		}
		b, err := os.ReadFile(filepath.Join("testdata", e.Contract+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := parse(b)
		if err != nil {
			t.Fatal(err)
		}
		if minor, _ := contract.Minor(r.older); minor != e.Contract || !contract.Newer(r.newer, e.Contract) {
			t.Fatalf("%s: compare a version of %s with a newer one, not %q with %q", e.Contract, e.Contract, r.older, r.newer)
		}
		var schemas [2][]byte
		for i, version := range []string{r.older, r.newer} {
			if schemas[i], err = publishedSchema(filepath.Join("testdata", "probe", version)); err != nil {
				t.Fatal(err)
			}
		}
		lines, err := difference(schemas[0], schemas[1])
		if err != nil {
			t.Fatal(err)
		}
		if err := stale(r, pinned, lines); err != nil {
			t.Errorf("testdata/%s.txt: %v", e.Contract, err)
		}
	}
}

// Nothing is read for its meaning: a list counts wherever it stands, and is compared as written.
func TestEveryListIsCompared(t *testing.T) {
	const older = `{"$defs":{"T":{"properties":{
		"same":{"enum":["a"]},
		"grown":{"enum":["a"]},
		"gone":{"enum":["x"]},
		"number":{"enum":[1000000]},
		"a/b":{"const":"c"}}}}}`
	const newer = `{"oneOf":[{"$ref":"#/$defs/T","properties":{"beside":{"enum":["b"]}}}],"$defs":{"T":{"properties":{
		"same":{ "enum": ["a"] },
		"grown":{"enum":["a","b"]},
		"number":{"enum":[1000000,2000000]},
		"a/b":{"const":"d"},
		"odd":{"whatever":[{"then":{"const":true}}]}}}}}`
	got, err := difference([]byte(older), []byte(newer))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`changed /$defs/T/properties/a~1b/const "c" "d"`,
		`removed /$defs/T/properties/gone/enum ["x"]`,
		`changed /$defs/T/properties/grown/enum ["a"] ["a","b"]`,
		`changed /$defs/T/properties/number/enum [1000000] [1000000,2000000]`,
		`new /$defs/T/properties/odd/whatever/0/then/const true`,
		`new /oneOf/0/properties/beside/enum ["b"]`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The check fails on a difference the record does not hold, on a line of the record that is no
// longer one, and on another pinned module.
func TestTheRecordFails(t *testing.T) {
	r, err := parse([]byte("# why\npinned v1.14.9\ncompared v1.14.9 v1.15.0\n\n# a reason\nnew /a/enum [\"x\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	line := `new /a/enum ["x"]`
	if err := stale(r, "v1.14.9", []string{line}); err != nil {
		t.Fatalf("control, the record holds: %v", err)
	}
	for name, tc := range map[string]struct {
		pinned string
		lines  []string
		says   string
	}{
		"a new list":                       {"v1.14.9", []string{line, `new /b/enum ["y"]`}, `+ new /b/enum ["y"]`},
		"a line that is gone":              {"v1.14.9", nil, `- new /a/enum ["x"]`},
		"a bump":                           {"v1.14.10", []string{line}, "v1.14.10"},
		"a bump to the other one compared": {"v1.15.0", []string{line}, "v1.15.0"},
	} {
		err := stale(r, tc.pinned, tc.lines)
		if err == nil || !strings.Contains(err.Error(), tc.says) || !strings.Contains(err.Error(), "read each new line") ||
			!strings.Contains(err.Error(), "experiments/talos-115-release/run/mergerules <new directory>") {
			t.Errorf("%s: got %v, want a refusal that holds %q and says what to do", name, err, tc.says)
		}
	}
	// The record's own pin must be one of the two versions it compares.
	other := record{pinned: "v1.16.0", older: "v1.14.9", newer: "v1.15.0"}
	if err := stale(other, "v1.16.0", nil); err == nil {
		t.Error("a record that names a module it did not compare was accepted")
	}
}

// publishedSchema is the configuration schema of the version of dir, from the module as the go tool
// downloads it and verifies it against the committed go.sum.
func publishedSchema(dir string) ([]byte, error) {
	work, err := os.MkdirTemp("", "schemadiff-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	var sums []byte
	for _, name := range []string{"go.mod", "go.sum"} {
		b, err := os.ReadFile(filepath.Join(dir, name+".txt"))
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(work, name), b, 0o644); err != nil {
			return nil, err
		}
		sums = b
	}
	cmd := exec.Command("go", "mod", "download", "-json", module)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "GOENV=off", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var got struct{ Version, Dir, Error string }
	if jsonErr := json.Unmarshal(out, &got); err != nil || jsonErr != nil {
		return nil, fmt.Errorf("%s: go mod download: %w: %s%s", dir, errors.Join(err, jsonErr), got.Error, stderr.String())
	}
	if after, err := os.ReadFile(filepath.Join(work, "go.sum")); err != nil || !bytes.Equal(after, sums) {
		return nil, fmt.Errorf("%s: go.sum.txt does not hold every sum of the module: %w", dir, errors.Join(err, errors.New("the download changed it")))
	}
	if got.Version != filepath.Base(dir) {
		return nil, fmt.Errorf("%s: go.mod.txt requires %s", dir, got.Version)
	}
	return os.ReadFile(filepath.Join(got.Dir, "config", "schemas", "config.schema.json"))
}

// A committed go.sum that lacks a line stops the check: the download would add it unchecked.
func TestAnUnverifiedModuleIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "v1.15.0")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "probe", "v1.15.0"))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := publishedSchema(dir); err == nil || !strings.Contains(err.Error(), "go.sum") {
		t.Fatalf("got %v, want a refusal naming go.sum", err)
	}
}

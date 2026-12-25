// Package newergen makes the data that a library a minor above a contract is refused from:
// compile/valuetable/<contract>.json, what a newer module's published configuration schema adds to
// the values of the contract's own. Only its command (newerdata) and tests import it.
//
// The module versions compared are those with a directory in testdata/probe, one per minor, each
// holding go.mod.txt and go.sum.txt under names the go tool does not read as a module. To add one,
// copy a directory, set the version in its go.mod.txt and replace the two go.sum.txt lines with the
// new version's sums (`go mod download -json` prints Sum and GoModSum).
package newergen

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
	"strings"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/contract"
)

const module = "github.com/siderolabs/talos/pkg/machinery"

// Generate is the value table of contract c from the versions probes holds, as the bytes of its
// file. It refuses where the pinned module is not one of them.
func Generate(probes, c string) ([]byte, error) {
	pinned, err := compile.LibraryVersion()
	if err != nil {
		return nil, err
	}
	older, newer, err := versions(probes, c, pinned)
	if err != nil {
		return nil, err
	}
	base, err := publishedSchema(filepath.Join(probes, older))
	if err != nil {
		return nil, err
	}
	table := compile.ValueTable{Older: older, Pinned: pinned, Refused: map[string]map[string]map[string]string{}}
	// Lowest first, so a value keeps the first minor that has it.
	for _, version := range newer {
		schema, err := publishedSchema(filepath.Join(probes, version))
		if err != nil {
			return nil, err
		}
		values, err := added(base, schema)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", version, err)
		}
		since, _ := contract.Minor(version)
		for p, more := range values {
			if !decodes(compile.DecodeData[c][p.kind], p.path) {
				return nil, fmt.Errorf("%s adds %q at %s %s, a place the decode data of %s has no value at", version, more, p.kind, p.path, c)
			}
			if table.Refused[p.kind] == nil {
				table.Refused[p.kind] = map[string]map[string]string{}
			}
			if table.Refused[p.kind][p.path] == nil {
				table.Refused[p.kind][p.path] = map[string]string{}
			}
			for _, v := range more {
				if _, ok := table.Refused[p.kind][p.path][v]; !ok {
					table.Refused[p.kind][p.path][v] = since
				}
			}
		}
		table.Newer = version
	}
	b, err := json.MarshalIndent(table, "", " ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// versions are the probed version of contract c's minor and those of a newer one, lowest first.
func versions(probes, c, pinned string) (older string, newer []string, err error) {
	entries, err := os.ReadDir(probes)
	if err != nil {
		return "", nil, err
	}
	held := false
	minors := map[string]bool{}
	for _, e := range entries {
		version := e.Name()
		minor, ok := contract.Minor(version)
		if !ok || minors[minor] {
			return "", nil, fmt.Errorf("%s: %s is not a module version, or its minor has two", probes, version)
		}
		minors[minor], held = true, held || version == pinned
		switch {
		case minor == c:
			older = version
		case contract.Newer(version, c):
			newer = append(newer, version)
		}
	}
	if !held {
		return "", nil, fmt.Errorf("the pinned module %s has no directory in %s: add it", pinned, probes)
	}
	if older == "" || len(newer) == 0 {
		return "", nil, fmt.Errorf("%s needs a version of %s and a newer one", probes, c)
	}
	slices.SortFunc(newer, func(a, b string) int {
		if minor, _ := contract.Minor(b); contract.Newer(a, minor) {
			return 1
		}
		return -1
	})
	return older, newer, nil
}

// publishedSchema is the configuration schema of the version of dir, from the module as the go tool
// downloads it and verifies it against the committed go.sum.
func publishedSchema(dir string) ([]byte, error) {
	work, err := os.MkdirTemp("", "newergen-")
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
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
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

// place is where a schema allows a list of values: a document kind, and a path with "*" for a list
// row or a free map key.
type place struct{ kind, path string }

// schemaRead is one schema's values by place, and the enum lists some document reaches.
type schemaRead struct {
	defs    map[string]any
	values  map[place][]string
	reached map[string]bool
	places  map[place]bool // every place a document has, with a list or without
}

// has reports whether the schema already has place p, under its own name or under the other name a
// map key can go by: "*" for any key, or the key itself.
func (s schemaRead) has(p place) bool {
	segments := strings.Split(p.path, "/")
	for q := range s.places {
		if q.kind == p.kind && slices.EqualFunc(strings.Split(q.path, "/"), segments, func(a, b string) bool { return a == b || a == "*" || b == "*" }) {
			return true
		}
	}
	return false
}

// added are the values newer allows at a place where older lists others. A value added to a list no
// document reaches is an error: it has no place to be refused at.
func added(older, newer []byte) (map[place][]string, error) {
	was, err := read(older)
	if err != nil {
		return nil, err
	}
	is, err := read(newer)
	if err != nil {
		return nil, err
	}
	out := map[place][]string{}
	for p, values := range is.values {
		had, ok := was.values[p]
		if !ok {
			if was.has(p) {
				return nil, fmt.Errorf("%s %s has a list of values where the older schema has none: its added values cannot be told", p.kind, p.path)
			}
			continue // the field itself is new: the decode data refuses it
		}
		for _, v := range values {
			if !slices.Contains(had, v) && !slices.Contains(out[p], v) {
				out[p] = append(out[p], v)
			}
		}
		slices.Sort(out[p])
		if len(out[p]) == 0 {
			delete(out, p)
		}
	}
	before := was.lists()
	for at, values := range is.lists() {
		if !is.reached[at] && slices.ContainsFunc(values, func(v string) bool { return !slices.Contains(before[at], v) }) {
			return nil, fmt.Errorf("a value is added at %s, which no document reaches", at)
		}
	}
	return out, nil
}

// read walks every document of schema.
func read(schema []byte) (schemaRead, error) {
	var file struct {
		OneOf []struct {
			Ref string `json:"$ref"`
		} `json:"oneOf"`
		Defs map[string]any `json:"$defs"`
	}
	if err := json.Unmarshal(schema, &file); err != nil {
		return schemaRead{}, err
	}
	s := schemaRead{defs: file.Defs, values: map[place][]string{}, reached: map[string]bool{}, places: map[place]bool{}}
	for _, d := range file.OneOf {
		name := strings.TrimPrefix(d.Ref, "#/$defs/")
		def, _ := s.defs[name].(map[string]any)
		properties, _ := def["properties"].(map[string]any)
		kind := ""
		if k, ok := properties["kind"].(map[string]any); ok {
			if values := strs(k["enum"]); len(values) == 1 {
				kind = values[0]
			}
		} else if properties["machine"] != nil {
			kind = "v1alpha1" // the legacy machine configuration, which has no kind
		}
		if kind == "" {
			return schemaRead{}, fmt.Errorf("the schema's document %q names no kind", name)
		}
		if err := s.walk(kind, def, nil, name, map[string]bool{name: true}); err != nil {
			return schemaRead{}, err
		}
	}
	if len(s.values) == 0 {
		return schemaRead{}, errors.New("the schema lists no values: its shape is not the one this reads")
	}
	return s, nil
}

// The words of a schema node walk knows: those it reads, and those that add no value to a list.
// Any other stops the generation, so a shape nobody has read is not passed over.
var (
	readWords    = []string{"$ref", "additionalProperties", "enum", "items", "oneOf", "patternProperties", "properties"}
	ignoredWords = []string{"description", "markdownDescription", "maximum", "minItems", "minimum", "pattern", "required", "title", "type", "x-intellij-html-description"}
)

// walk records the values node allows at path of a document of kind. at names node within its
// definition, and open holds the definitions on the way, so one that holds itself ends.
func (s schemaRead) walk(kind string, node map[string]any, path []string, at string, open map[string]bool) error {
	ref, referred := node["$ref"].(string)
	for _, word := range slices.Sorted(maps.Keys(node)) {
		// The walk follows a reference alone, so only words that add no value may stand beside one.
		if !slices.Contains(ignoredWords, word) && !(referred && word == "$ref") && !(!referred && slices.Contains(readWords, word)) {
			return fmt.Errorf("%s uses %q, which this does not read", at, word)
		}
	}
	if referred {
		name := strings.TrimPrefix(ref, "#/$defs/")
		def, ok := s.defs[name].(map[string]any)
		if !ok {
			return fmt.Errorf("%s refers to %q, which the schema does not define", at, ref)
		}
		if open[name] {
			return nil
		}
		open[name] = true
		defer delete(open, name)
		return s.walk(kind, def, path, name, open)
	}
	p := place{kind, strings.Join(path, "/")}
	s.places[p] = true
	if values := strs(node["enum"]); values != nil {
		s.values[p] = append(s.values[p], values...)
		s.reached[at] = true
	}
	step := func(sub any, part, name string) error {
		next := path
		if part != "" {
			next = append(slices.Clone(path), part)
		}
		m, ok := sub.(map[string]any)
		if !ok {
			if sub == true { // anything is accepted there
				s.places[place{kind, strings.Join(next, "/")}] = true
			}
			return nil // absent, or "additionalProperties": false
		}
		return s.walk(kind, m, next, at+"/"+name, open)
	}
	properties, _ := node["properties"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(properties)) {
		if err := step(properties[k], k, "properties/"+k); err != nil {
			return err
		}
	}
	patterns, _ := node["patternProperties"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(patterns)) {
		if k != ".*" {
			return fmt.Errorf("%s allows other values for keys matching %q, which a table cannot name", at, k)
		}
		if err := step(patterns[k], "*", "patternProperties/"+k); err != nil {
			return err
		}
	}
	for _, k := range []string{"items", "additionalProperties"} {
		if err := step(node[k], "*", k); err != nil {
			return err
		}
	}
	alternatives, _ := node["oneOf"].([]any)
	for i, sub := range alternatives {
		if err := step(sub, "", fmt.Sprintf("oneOf/%d", i)); err != nil {
			return err
		}
	}
	return nil
}

// lists are every enum of every definition, by where it is written, reached or not.
func (s schemaRead) lists() map[string][]string {
	out := map[string][]string{}
	var walk func(node any, at string)
	walk = func(node any, at string) {
		switch n := node.(type) {
		case map[string]any:
			if values := strs(n["enum"]); values != nil {
				out[at] = values
			}
			for k, sub := range n {
				walk(sub, at+"/"+k)
			}
		case []any:
			for i, sub := range n {
				walk(sub, fmt.Sprintf("%s/%d", at, i))
			}
		}
	}
	for name, def := range s.defs {
		walk(def, name)
	}
	return out
}

// strs are the values of an enum as the composed output spells them; nil where v is not a list.
func strs(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = fmt.Sprint(e)
	}
	return out
}

// decodes reports whether the walk of a composed document of a kind reaches a value at path: it
// stops where the decode data takes anything.
func decodes(versions map[string]*compile.Shape, path string) bool {
	s := versions[""]
	if s == nil {
		s = versions["v1alpha1"]
	}
	for _, part := range strings.Split(path, "/") {
		switch {
		case s == nil:
			return false
		case s.Kind == compile.ShapeStruct:
			s = s.Fields[part]
		case (s.Kind == compile.ShapeMap || s.Kind == compile.ShapeList) && part == "*":
			s = s.Elem
		default:
			return false
		}
	}
	return s != nil && s.Kind == compile.ShapeScalar
}

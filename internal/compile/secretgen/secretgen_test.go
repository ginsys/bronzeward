package secretgen

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/contract"
)

// The web console reads which Talos fields are secret from two files of its own build per contract
// (docs/spec/configuration-editing.md section 3): <contract>.json, generated here from the contract's
// schema asset and committed, and <contract>.addendum.json, kept by hand. These tests tie both to the
// schema asset and to the pinned machinery module.
const (
	schemaDir = "../../../web/src/talos-schema"
	listDir   = "../../../web/src/talos-secret-fields"
)

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func readSchema(t *testing.T, dir, c string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, c+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// resolves reports whether path (tokens separated by "/", "*" one list row or one map key) names a
// field the schema describes inside the definition def, following $ref, properties, items and
// additionalProperties or patternProperties.
func resolves(defs map[string]any, def, path string) bool {
	node, ok := defs[def].(map[string]any)
	if !ok {
		return false
	}
	for _, tok := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		node = deref(defs, node)
		var next any
		switch {
		case tok == "*" && node["items"] != nil:
			next = node["items"]
		case tok == "*" && node["additionalProperties"] != nil:
			next = node["additionalProperties"]
		case tok == "*" && node["patternProperties"] != nil:
			for _, v := range node["patternProperties"].(map[string]any) {
				next = v
				break
			}
		default:
			if props, ok := node["properties"].(map[string]any); ok && tok != "*" {
				next = props[tok]
			}
		}
		n, ok := next.(map[string]any)
		if !ok {
			return false
		}
		node = n
	}
	return true
}

func deref(defs map[string]any, n map[string]any) map[string]any {
	for i := 0; i < 8; i++ {
		ref, ok := n["$ref"].(string)
		if !ok {
			return n
		}
		d, ok := defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
		if !ok {
			return n
		}
		n = d
	}
	return n
}

func defsOf(schema []byte) map[string]any {
	var doc struct {
		Defs map[string]any `json:"$defs"`
	}
	if err := json.Unmarshal(schema, &doc); err != nil {
		return nil
	}
	return doc.Defs
}

// listProblems lists what is wrong with the secret-field files in dir, one line each:
//   - a file that is neither <contract>.json nor <contract>.addendum.json;
//   - a contract with a schema asset and no list, which is never skipped, and a list with no schema;
//   - a list or an addendum that does not parse or names another contract;
//   - for the pinned minor only, a list that differs from a fresh generation;
//   - an addendum row whose kind is not a definition of the schema or whose path the schema lacks.
//
// A list for a contract older than the pinned minor can be checked for existence and contract only:
// the pinned module holds no schema of that minor to generate from.
func listProblems(dir, schemas, pinned string) []string {
	var out []string
	assets, err := os.ReadDir(schemas)
	if err != nil {
		return []string{fmt.Sprintf("schema directory: %v", err)}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{fmt.Sprintf("list directory: %v", err)}
	}
	lists, addenda := map[string]bool{}, map[string]bool{}
	for _, e := range entries {
		switch name := e.Name(); {
		case strings.HasSuffix(name, ".addendum.json"):
			addenda[strings.TrimSuffix(name, ".addendum.json")] = true
		case strings.HasSuffix(name, ".json"):
			lists[strings.TrimSuffix(name, ".json")] = true
		default:
			out = append(out, fmt.Sprintf("%s is neither a <contract>.json list nor a <contract>.addendum.json", name))
		}
	}
	minor, ok := contract.Minor(pinned)
	if !ok {
		out = append(out, fmt.Sprintf("the pinned module version %q has no readable minor, so no list is compared with a fresh generation", pinned))
	}
	have := map[string]bool{}
	for _, a := range assets {
		c, ok := strings.CutSuffix(a.Name(), ".json")
		if !ok {
			continue
		}
		have[c] = true
		if !lists[c] {
			out = append(out, fmt.Sprintf("contract %s has a schema asset and no secret-field list %s.json", c, c))
		}
		if !addenda[c] {
			out = append(out, fmt.Sprintf("contract %s has no %s.addendum.json (an empty table is a file with no rows)", c, c))
		}
	}
	for _, set := range []map[string]bool{lists, addenda} {
		for c := range set {
			if !have[c] {
				out = append(out, fmt.Sprintf("secret-field file for contract %s has no schema asset", c))
			}
		}
	}
	contracts := make([]string, 0, len(have))
	for c := range have {
		contracts = append(contracts, c)
	}
	sort.Strings(contracts)
	for _, c := range contracts {
		schema, err := os.ReadFile(filepath.Join(schemas, c+".json"))
		if err != nil {
			out = append(out, fmt.Sprintf("schema %s.json: %v", c, err))
			continue
		}
		if lists[c] {
			got, err := os.ReadFile(filepath.Join(dir, c+".json"))
			if err != nil {
				out = append(out, fmt.Sprintf("list %s.json: %v", c, err))
			} else {
				var doc struct {
					Contract string `json:"contract"`
				}
				if err := json.Unmarshal(got, &doc); err != nil {
					out = append(out, fmt.Sprintf("list %s.json does not parse: %v", c, err))
				} else if doc.Contract != c {
					out = append(out, fmt.Sprintf("list %s.json names contract %q", c, doc.Contract))
				} else if c == minor {
					want, err := Generate(schema, c)
					switch {
					case err != nil:
						out = append(out, fmt.Sprintf("list %s.json: generation fails: %v", c, err))
					case !bytes.Equal(got, want):
						out = append(out, fmt.Sprintf("list %s.json (sha256 %s) differs from a fresh generation (sha256 %s): run `mise run web-secret-fields` and commit the result", c, digest(got), digest(want)))
					}
				}
			}
		}
		if addenda[c] {
			out = append(out, addendumProblems(filepath.Join(dir, c+".addendum.json"), c, schema)...)
		}
	}
	return out
}

func addendumProblems(file, c string, schema []byte) []string {
	b, err := os.ReadFile(file)
	if err != nil {
		return []string{fmt.Sprintf("addendum %s: %v", c, err)}
	}
	var doc struct {
		Contract string `json:"contract"`
		Rows     []struct {
			Kind   string `json:"kind"`
			Path   string `json:"path"`
			Reason string `json:"reason"`
		} `json:"rows"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return []string{fmt.Sprintf("addendum %s.addendum.json does not parse: %v", c, err)}
	}
	var out []string
	if doc.Contract != c {
		out = append(out, fmt.Sprintf("addendum %s.addendum.json names contract %q", c, doc.Contract))
	}
	defs := defsOf(schema)
	for i, r := range doc.Rows {
		switch {
		case r.Reason == "":
			out = append(out, fmt.Sprintf("addendum %s row %d (%s %s) carries no reason", c, i, r.Kind, r.Path))
		case defs[r.Kind] == nil:
			out = append(out, fmt.Sprintf("addendum %s row %d names kind %q, which is not a definition of the schema", c, i, r.Kind))
		case !strings.HasPrefix(r.Path, "/") || !resolves(defs, r.Kind, r.Path):
			out = append(out, fmt.Sprintf("addendum %s row %d: the schema has no path %s in %s", c, i, r.Path, r.Kind))
		}
	}
	return out
}

// The committed files are the generated list of the pinned minor and a table whose rows the schema
// describes, and exist for every contract that has a schema asset.
func TestSecretFieldAssets(t *testing.T) {
	version, _, err := compile.Machinery()
	if err != nil {
		t.Fatal(err)
	}
	supported, err := compile.SupportedContracts()
	if err != nil {
		t.Fatal(err)
	}
	if len(supported) == 0 {
		t.Fatal("no supported contract: the check would pass on nothing")
	}
	for _, p := range listProblems(listDir, schemaDir, version) {
		t.Error(p)
	}
}

// kindOf is one kind of a generated list.
type kindOf struct {
	Status  string   `json:"status"`
	Secrets []string `json:"secrets"`
	NotSet  []struct {
		Path   string `json:"path"`
		Reason string `json:"reason"`
	} `json:"notSet"`
	Reason string `json:"reason"`
}

func generated(t *testing.T) map[string]kindOf {
	t.Helper()
	b, err := Generate(readSchema(t, schemaDir, "v1.14"), "v1.14")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Contract string            `json:"contract"`
		About    string            `json:"about"`
		Kinds    map[string]kindOf `json:"kinds"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Contract != "v1.14" {
		t.Fatalf("contract %q", doc.Contract)
	}
	// The file states what its words mean, so a reader of the file alone does not take
	// "complete" for "every secret found".
	for _, want := range []string{"complete", "never means"} {
		if !strings.Contains(doc.About, want) {
			t.Errorf("the file's own header lacks %q: %q", want, doc.About)
		}
	}
	return doc.Kinds
}

// The generator against the pinned machinery. Each control is a thing the generator must find, so a
// fill that sets nothing, or a redaction that changes nothing, fails here and does not read as a
// list that is simply short.
func TestGenerate(t *testing.T) {
	kinds := generated(t)
	has := func(def, path string) bool { return slices.Contains(kinds[def].Secrets, path) }
	// The main document is the decided thing: a list without it is not the list.
	for _, p := range []string{"/machine/token", "/machine/ca/key"} {
		if !has("v1alpha1.Config", p) {
			t.Errorf("v1alpha1.Config: no %s in %v (status %q, reason %q)", p, kinds["v1alpha1.Config"].Secrets, kinds["v1alpha1.Config"].Status, kinds["v1alpha1.Config"].Reason)
		}
	}
	for def, p := range map[string]string{
		"network.WireguardConfigV1Alpha1":      "/privateKey",
		"k8s.KubeServiceAccountConfigV1Alpha1": "/issuer/privateKey",
		"cri.RegistryAuthConfigV1Alpha1":       "/password",
		"block.VolumeConfigV1Alpha1":           "/encryption/keys/*/static/passphrase",
		"network.HCloudVIPConfigV1Alpha1":      "/apiToken",
	} {
		if !has(def, p) {
			t.Errorf("%s: no %s in %v", def, p, kinds[def].Secrets)
		}
	}
	// A list row and a map key are the token "*"; the fill's own index and key never appear.
	for def, k := range kinds {
		for _, s := range k.Secrets {
			if strings.Contains(s, "/0/") || strings.HasSuffix(s, "/0") || strings.Contains(s, "bwkey") {
				t.Errorf("%s: path %s holds a concrete fill token", def, s)
			}
		}
	}
	with := 0
	for _, k := range kinds {
		if len(k.Secrets) > 0 {
			with++
		}
	}
	if with < 14 {
		t.Errorf("%d kinds hold a secret field, want at least 14 (measured: 13 filled kinds and the main document)", with)
	}
	if got := kinds["network.HostnameConfigV1Alpha1"]; got.Status != "complete" || len(got.Secrets) != 0 {
		t.Errorf("a kind with no secret: %+v", got)
	}
	// A kind the schema lists and the module does not register cannot load, and the list says so.
	if got := kinds["network.KubespanEndpointsConfigV1Alpha1"]; got.Status != "unfilled" || got.Reason == "" {
		t.Errorf("KubespanEndpoints: %+v, want unfilled with a reason", got)
	}
	for def, k := range kinds {
		switch k.Status {
		case "complete":
			if len(k.NotSet) != 0 {
				t.Errorf("%s is complete and lists fields not set: %v", def, k.NotSet)
			}
		case "partial":
			if len(k.NotSet) == 0 {
				t.Errorf("%s is partial and lists no field not set", def)
			}
		case "unfilled":
			if k.Reason == "" || len(k.Secrets) != 0 {
				t.Errorf("%s is unfilled: reason %q, secrets %v", def, k.Reason, k.Secrets)
			}
		default:
			t.Errorf("%s: status %q", def, k.Status)
		}
	}
	schema := readSchema(t, schemaDir, "v1.14")
	var doc struct {
		OneOf []struct {
			Ref string `json:"$ref"`
		} `json:"oneOf"`
	}
	if err := json.Unmarshal(schema, &doc); err != nil {
		t.Fatal(err)
	}
	if len(kinds) != len(doc.OneOf) {
		t.Errorf("the list holds %d kinds, the schema lists %d: no kind may go missing", len(kinds), len(doc.OneOf))
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	schema := readSchema(t, schemaDir, "v1.14")
	a, errA := Generate(schema, "v1.14")
	b, errB := Generate(schema, "v1.14")
	if errA != nil || errB != nil || !bytes.Equal(a, b) {
		t.Fatalf("two generations differ or fail: %v %v", errA, errB)
	}
}

// The check itself: each defect it names is planted in a copy and found, and the clean copy passes.
func TestListProblems(t *testing.T) {
	version, _, err := compile.Machinery()
	if err != nil {
		t.Fatal(err)
	}
	minor, _ := contract.Minor(version)
	schema := readSchema(t, schemaDir, minor)
	list, err := Generate(schema, minor)
	if err != nil {
		t.Fatal(err)
	}
	const addendum = `{"contract":%q,"rows":[%s]}`
	row := `{"kind":"runtime.EtcFileConfigV1Alpha1","path":"/contents","reason":"file content"}`
	tree := func(t *testing.T, files map[string]string) string {
		t.Helper()
		dir := t.TempDir()
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	schemas := t.TempDir()
	if err := os.WriteFile(filepath.Join(schemas, minor+".json"), schema, 0o644); err != nil {
		t.Fatal(err)
	}
	good := map[string]string{minor + ".json": string(list), minor + ".addendum.json": fmt.Sprintf(addendum, minor, row)}
	with := func(name, body string) map[string]string {
		m := map[string]string{}
		for k, v := range good {
			m[k] = v
		}
		if body == "" {
			delete(m, name)
		} else {
			m[name] = body
		}
		return m
	}
	for _, c := range []struct {
		name  string
		files map[string]string
		want  string // a fragment of a problem expected; empty: none at all
	}{
		{"clean", good, ""},
		{"no list for a contract with a schema", with(minor+".json", ""), "has a schema asset and no secret-field list"},
		{"no addendum", with(minor+".addendum.json", ""), "has no " + minor + ".addendum.json"},
		{"stale list", with(minor+".json", string(list)+"\n"), "differs from a fresh generation"},
		{"list names another contract", with(minor+".json", strings.Replace(string(list), `"contract": "`+minor+`"`, `"contract": "v0.1"`, 1)), "names contract"},
		{"list does not parse", with(minor+".json", "{"), "does not parse"},
		{"stray file", with("notes.txt", "x"), "notes.txt is neither"},
		{"list without a schema", with("v0.9.json", string(list)), "has no schema asset"},
		{"unknown kind", with(minor+".addendum.json", fmt.Sprintf(addendum, minor, `{"kind":"no.Such","path":"/a","reason":"r"}`)), "not a definition of the schema"},
		{"path the schema lacks", with(minor+".addendum.json", fmt.Sprintf(addendum, minor, `{"kind":"runtime.EtcFileConfigV1Alpha1","path":"/nope","reason":"r"}`)), "the schema has no path /nope"},
		{"row without a reason", with(minor+".addendum.json", fmt.Sprintf(addendum, minor, `{"kind":"runtime.EtcFileConfigV1Alpha1","path":"/contents","reason":""}`)), "carries no reason"},
		{"unknown field in the addendum", with(minor+".addendum.json", fmt.Sprintf(addendum, minor, `{"kind":"runtime.EtcFileConfigV1Alpha1","path":"/contents","reason":"r","why":"x"}`)), "does not parse"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := listProblems(tree(t, c.files), schemas, version)
			if c.want == "" {
				if len(got) != 0 {
					t.Fatalf("problems %q, want none", got)
				}
				return
			}
			if !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, c.want) }) {
				t.Fatalf("problems %q, want one containing %q", got, c.want)
			}
		})
	}
	// A pin that moved on: the older contract's list is checked for existence and contract only.
	old := tree(t, map[string]string{"v1.13.json": strings.Replace(string(list), `"contract": "`+minor+`"`, `"contract": "v1.13"`, 1), "v1.13.addendum.json": fmt.Sprintf(addendum, "v1.13", row)})
	oldSchemas := t.TempDir()
	if err := os.WriteFile(filepath.Join(oldSchemas, "v1.13.json"), schema, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := listProblems(old, oldSchemas, "v1.15.0"); len(got) != 0 {
		t.Fatalf("an older contract gave %q, want none", got)
	}
}

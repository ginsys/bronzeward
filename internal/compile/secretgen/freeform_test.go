package secretgen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/contract"
)

// The fill cannot set a field of free-form (interface) type, and a document's own Redact is code that can
// reach inside one. So every kind that redacts AND has a field the fill did not set is read by a person,
// and this table records what was read and which paths the addendum must therefore name. A kind that
// becomes such a kind at a bump of the pinned module fails the test below until somebody reads its Redact.
// The table does not notice a changed Redact in a kind that is already on it.
type readRedact struct {
	read    string   // what that kind's Redact was read to do, in machinery v1.15.0
	covered []string // the paths the addendum must name for it; none: it reaches no field the fill skips
}

var readRedacts = map[string]readRedact{
	legacyDef: {
		read: "config/types/v1alpha1/v1alpha1_provider.go, Config.Redact: typed fields only (the machine token and CA key, registry " +
			"passwords, tokens and client keys, a WireGuard private key and VIP API tokens on interfaces and VLANs, static disk " +
			"encryption passphrases, and the cluster's secrets, tokens and CA and service account keys); no free-form field",
	},
	"k8s.KubeEtcdEncryptionConfigV1Alpha1": {
		read:    "config/types/k8s/etcd_encryption.go, Redact: replaces every key named secret, at any depth, inside the free-form config",
		covered: []string{"/config"},
	},
	"k8s.KubeAuthorizerConfigV1Alpha1": {
		read: "config/types/k8s/authorization.go, Redact: the typed kubeconfig only; the free-form webhook configuration is not touched",
	},
	"k8s.KubeCredentialProviderConfigV1Alpha1": {
		read: "config/types/k8s/credential_provider.go, Redact: the content of each typed config file only; the free-form configuration is not touched",
	},
}

// redacting reports whether the document of a definition has a Redact of its own, from a stub of it.
func redacting(t *testing.T, schema []byte, def string) bool {
	t.Helper()
	if def == legacyDef {
		cfg, err := configloader.NewFromBytes([]byte("version: v1alpha1\nmachine:\n  type: controlplane\n"))
		if err != nil {
			t.Fatal(err)
		}
		raw := cfg.RawV1Alpha1()
		_, ok := any(raw).(config.SecretDocument)
		return ok
	}
	props, _ := defsOf(schema)[def].(map[string]any)["properties"].(map[string]any)
	first := func(name string) string {
		p, _ := props[name].(map[string]any)
		e, _ := p["enum"].([]any)
		if len(e) == 0 {
			t.Fatalf("%s has no %s enum", def, name)
		}
		return e[0].(string)
	}
	stub := fmt.Sprintf("apiVersion: %s\nkind: %s\n", first("apiVersion"), first("kind"))
	if _, named := props["name"]; named {
		stub += "name: stub\n"
	}
	cfg, err := configloader.NewFromBytes([]byte(stub))
	if err != nil {
		t.Fatalf("%s: stub does not load: %v", def, err)
	}
	docs := cfg.Documents()
	if len(docs) == 0 {
		t.Fatalf("%s: no document", def)
	}
	_, ok := docs[0].(config.SecretDocument)
	return ok
}

// freeFormProblems lists, one line each: a kind that redacts and has a field not set that the table does
// not hold; a path the table requires that no addendum row names; and an entry of the table that no
// longer is such a kind.
func freeFormProblems(unset map[string]bool, table map[string]readRedact, rows map[string][]string) []string {
	var out []string
	for def := range unset {
		r, ok := table[def]
		if !ok {
			out = append(out, fmt.Sprintf("%s redacts and has a field the fill did not set: read its Redact and add it to readRedacts", def))
			continue
		}
		for _, p := range r.covered {
			if !slices.Contains(rows[def], p) {
				out = append(out, fmt.Sprintf("%s: the addendum has no row for %s, which its Redact reaches", def, p))
			}
		}
	}
	for def, r := range table {
		if !unset[def] {
			out = append(out, fmt.Sprintf("readRedacts holds %s, which is no longer a kind that redacts and has a field not set", def))
		}
		if r.read == "" {
			out = append(out, fmt.Sprintf("readRedacts entry %s says nothing was read", def))
		}
	}
	sort.Strings(out)
	return out
}

func addendumRows(t *testing.T, contract string) map[string][]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(listDir, contract+".addendum.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Rows []struct{ Kind, Path string } `json:"rows"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, r := range doc.Rows {
		out[r.Kind] = append(out[r.Kind], r.Path)
	}
	return out
}

// Each supported contract is read against its own schema and its own addendum, so a row that one
// contract's table has and another's lacks is found. An entry of readRedacts that no supported
// contract's schema lists is stale.
func TestRedactingKindsWithUnsetFieldsAreRead(t *testing.T) {
	listed := map[string]bool{}
	for _, e := range contract.Supported {
		schema := readSchema(t, schemaDir, e.Contract)
		defs := defsOf(schema)
		table := map[string]readRedact{}
		for def, r := range readRedacts {
			if _, ok := defs[def]; ok {
				table[def] = r
				listed[def] = true
			}
		}
		unset := map[string]bool{}
		for def, k := range generatedFor(t, e.Contract) {
			if k.Status == "partial" && redacting(t, schema, def) {
				unset[def] = true
			}
		}
		if len(unset) == 0 {
			t.Fatalf("%s: no redacting kind with an unset field: the check would pass on nothing", e.Contract)
		}
		for _, p := range freeFormProblems(unset, table, addendumRows(t, e.Contract)) {
			t.Errorf("%s: %s", e.Contract, p)
		}
	}
	for def := range readRedacts {
		if !listed[def] {
			t.Errorf("readRedacts holds %s, which no supported contract's schema lists", def)
		}
	}
}

func TestFreeFormProblems(t *testing.T) {
	table := map[string]readRedact{"a": {read: "typed only"}, "b": {read: "reaches /c", covered: []string{"/c"}}}
	for _, c := range []struct {
		name  string
		unset map[string]bool
		rows  map[string][]string
		want  string
	}{
		{"clean", map[string]bool{"a": true, "b": true}, map[string][]string{"b": {"/c"}}, ""},
		{"a new redacting kind", map[string]bool{"a": true, "b": true, "n": true}, map[string][]string{"b": {"/c"}}, "n redacts and has a field"},
		{"the covering row is gone", map[string]bool{"a": true, "b": true}, nil, "no row for /c"},
		{"a stale entry", map[string]bool{"b": true}, map[string][]string{"b": {"/c"}}, "no longer a kind"},
	} {
		got := freeFormProblems(c.unset, table, c.rows)
		if c.want == "" && len(got) != 0 || c.want != "" && !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, c.want) }) {
			t.Errorf("%s: problems %q, want %q", c.name, got, c.want)
		}
	}
}

// The finding itself, with a synthetic value: the machinery redacts a leaf inside the free-form config of
// the etcd encryption document, as the compiler reads it. The generated list cannot name it, so the
// addendum names the whole config, and the reader treats every path below a listed path as secret.
func TestEtcdEncryptionSecretIsCovered(t *testing.T) {
	const def = "k8s.KubeEtcdEncryptionConfigV1Alpha1"
	cfg, err := configloader.NewFromBytes([]byte(`apiVersion: v1alpha1
kind: KubeEtcdEncryptionConfig
config:
  apiVersion: apiserver.config.k8s.io/v1
  kind: EncryptionConfiguration
  resources:
    - resources: [secrets]
      providers:
        - aescbc:
            keys:
              - name: key1
                secret: SENTINEL-not-a-key
`))
	if err != nil {
		t.Fatal(err)
	}
	canon, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		t.Fatal(err)
	}
	leaves, err := compile.SchemaLeaves(canon)
	if err != nil {
		t.Fatal(err)
	}
	const leaf = "doc[0]/config/resources/0/providers/0/aescbc/keys/0/secret"
	if !leaves[leaf] {
		t.Fatalf("the machinery no longer redacts %s: %v. Read its Redact again", leaf, leaves)
	}
	for _, e := range contract.Supported {
		listed := append(slices.Clone(generatedFor(t, e.Contract)[def].Secrets), addendumRows(t, e.Contract)[def]...)
		if !slices.ContainsFunc(listed, func(p string) bool { return strings.HasPrefix(strings.TrimPrefix(leaf, "doc[0]"), p+"/") }) {
			t.Errorf("%s: neither the list nor the addendum names a path at or above %s: %v", e.Contract, leaf, listed)
		}
	}
}

package api

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"

	talosconfig "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"go.yaml.in/yaml/v3"
)

// roleConfigs generates one cluster's control plane and worker configurations, and the fragment that
// turns the worker's into a control plane's: the type, the control plane's issuing key, the cluster
// fields and the documents only the control plane's configuration holds.
func roleConfigs(t *testing.T) (controlplane, worker, promotion string) {
	t.Helper()
	in, err := generate.NewInput("role-test", "https://192.0.2.20:6443", "1.37.1",
		generate.WithInstallDisk("/dev/sda"), generate.WithVersionContract(talosconfig.TalosVersion1_14),
		generate.WithSecretsBundle(testSecrets(t, talosconfig.TalosVersion1_14)))
	if err != nil {
		t.Fatal(err)
	}
	text := func(role machine.Type) string {
		cfg, err := in.Config(role)
		if err != nil {
			t.Fatal(err)
		}
		out, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	controlplane, worker = text(machine.TypeControlPlane), text(machine.TypeWorker)
	// documents are a stream's documents by kind, the v1alpha1 one under "".
	documents := func(stream string) (kinds []string, byKind map[string]map[string]any) {
		byKind = map[string]map[string]any{}
		dec := yaml.NewDecoder(bytes.NewReader([]byte(stream)))
		for {
			var doc map[string]any
			if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
				return kinds, byKind
			} else if err != nil {
				t.Fatal(err)
			}
			kind, _ := doc["kind"].(string)
			kinds, byKind[kind] = append(kinds, kind), doc
		}
	}
	kinds, cp := documents(controlplane)
	_, wk := documents(worker)
	section := func(doc map[string]any, key string) map[string]any {
		m, ok := doc[key].(map[string]any)
		if !ok {
			t.Fatalf("the configuration has no %s section", key)
		}
		return m
	}
	cluster := map[string]any{}
	for k, v := range section(cp[""], "cluster") {
		if _, ok := section(wk[""], "cluster")[k]; !ok {
			cluster[k] = v
		}
	}
	docs := []any{map[string]any{
		"machine": map[string]any{"type": "controlplane",
			"ca": map[string]any{"key": section(section(cp[""], "machine"), "ca")["key"]}},
		"cluster": cluster,
	}}
	for _, kind := range kinds {
		if _, ok := wk[kind]; !ok {
			docs = append(docs, cp[kind])
		}
	}
	var parts []string
	for _, d := range docs {
		out, err := yaml.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, string(out))
	}
	return controlplane, worker, strings.Join(parts, "---\n")
}

// persistence-api.md §10.3.3, "The worker restriction": a release records for each machine the role its
// compiled artifact names, the machine.type of the composed configuration, and null where it names
// neither. The fixture's import bases store no role, so every role read back came from the compilation.
func TestPublicationRecordsMachineRole(t *testing.T) {
	controlplane, worker, promotion := roleConfigs(t)
	for _, c := range []struct {
		name, base, fragment, want string
		refused                    bool // publication refuses the composition as invalid
	}{
		{"a control plane", controlplane, buildFragment(""), "controlplane", false},
		{"a worker", worker, buildFragment(""), "worker", false},
		{"a fragment turns a worker into a control plane", worker, promotion, "controlplane", false},
		{"a fragment deletes a worker's type", worker, buildFragment("  type:\n    $patch: delete\n"), "", false},
		{"a fragment sets init on a control plane", controlplane, buildFragment("  type: init\n"), "", false},
		{"a fragment only turns the type of a worker", worker, buildFragment("  type: controlplane\n"), "", true},
		{"a fragment only turns the type of a control plane", controlplane, buildFragment("  type: worker\n"), "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBuildEnv(t)
			b.ibr = b.importBase(b.machine, c.base)
			b.fragment("network", "site", c.fragment)
			u, ref := b.build()
			if c.refused {
				if ref == nil || ref.extra["rule"] != "invalid" {
					t.Fatalf("buildRelease: %v; want a refusal of rule invalid", ref)
				}
				return
			}
			if ref != nil {
				t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
			}
			b.unit = u
			rel, ref := b.commit()
			if ref != nil {
				t.Fatalf("commit refused: %v %v", ref, ref.extra)
			}
			var role sql.NullString
			if err := b.db.QueryRow(`SELECT machine_role FROM release_machine WHERE release = $1 AND machine = $2`,
				rel, b.machine).Scan(&role); err != nil {
				t.Fatal(err)
			}
			if role.String != c.want || role.Valid != (c.want != "") {
				t.Fatalf("recorded role %q (set %v), want %q", role.String, role.Valid, c.want)
			}
		})
	}
}

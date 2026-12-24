//go:build resourceset

// The template is filled by the release script with stand-in values, rendered by the operator's own
// command line (the code its controller runs), and each Kustomization it makes is applied by
// kustomize to a copy of deploy/kubernetes. Nothing reaches a cluster.
package resourceset_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"
)

const (
	release     = "v0.0.0-test.1"
	configName  = "bronzeward-config-" + release
	serverImage = "ghcr.io/ginsys/bronzeward@sha256:0000000000000000000000000000000000000000000000000000000000000000"
	webImage    = "ghcr.io/ginsys/bronzeward-web@sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

// repo is the repository's root: this package is two directories below it.
func repo(parts ...string) string {
	return filepath.Join(append([]string{"..", ".."}, parts...)...)
}

var filled = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "resourceset-*")
	if err != nil {
		return "", err
	}
	out := filepath.Join(dir, "resourceset.yaml")
	cmd := exec.Command("python3", "-I", repo("scripts", "release", "fill-resourceset.py"),
		"--tag", release, "--server-image", serverImage, "--web-image", webImage, "--output", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		// The error too: a script that cannot run writes nothing.
		return "", fmt.Errorf("fill-resourceset.py: %w: %s", err, b)
	}
	return out, nil
})

// minimal is the smallest set of parameters that renders: external database and OpenBao, no route.
func minimal() map[string]any {
	role := func(group string) []any { return []any{map[string]any{"group": group, "installation": true}} }
	return map[string]any{
		"hostname":                "bronzeward.example.com",
		"internalTLSSecret":       "bronzeward-internal-tls",
		"database.host":           "postgres.db.svc",
		"database.passwordSecret": "bronzeward-database",
		"secretStore.address":     "https://openbao.vault.svc:8200",
		"oidc.issuer":             "https://idp.example.com",
		"oidc.audience":           "123456789012345678",
		"oidc.cliClientId":        "cli-client",
		"oidc.webClientId":        "web-client",
		"roles.viewer":            role("bw-viewers"),
		"roles.admin":             role("bw-recovery"),
	}
}

// params is minimal() with set added and unset removed. A nil value in set removes the parameter.
func params(set map[string]any, unset ...string) map[string]any {
	p := minimal()
	for _, k := range unset {
		delete(p, k)
	}
	for k, v := range set {
		if v == nil {
			delete(p, k)
			continue
		}
		p[k] = v
	}
	return p
}

// nest turns dotted parameter names into the provider's nested values.
func nest(flat map[string]any) map[string]any {
	out := map[string]any{}
	for name, v := range flat {
		parts := strings.Split(name, ".")
		m := out
		for _, p := range parts[:len(parts)-1] {
			next, ok := m[p].(map[string]any)
			if !ok {
				next = map[string]any{}
				m[p] = next
			}
			m = next
		}
		m[parts[len(parts)-1]] = v
	}
	return out
}

type object = map[string]any

// render renders the ResourceSet file with the given nested provider values. A refusal is returned
// as the command's output.
func render(t *testing.T, file, namespace string, values map[string]any) ([]object, error) {
	t.Helper()
	provider := filepath.Join(t.TempDir(), "provider.yaml")
	b, err := json.Marshal(object{
		"apiVersion": "fluxcd.controlplane.io/v1", "kind": "ResourceSetInputProvider",
		"metadata": object{"name": "bronzeward", "namespace": namespace},
		"spec":     object{"type": "Static", "defaultValues": values},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provider, b, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("flux-operator", "build", "rset", "-f", file, "--inputs-from-provider", provider, "-n", namespace)
	cmd.Env = []string{"HOME=" + t.TempDir(), "KUBECONFIG=/dev/null"}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		return nil, errors.New(stderr.String())
	}
	objects := documents(t, stdout.Bytes())
	if len(objects) == 0 {
		t.Fatalf("no object on standard output; standard error:\n%s", stderr.String())
	}
	return objects, nil
}

func documents(t *testing.T, b []byte) []object {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var out []object
	for {
		var o object
		if err := dec.Decode(&o); err != nil {
			if errors.Is(err, io.EOF) {
				return out
			}
			t.Fatalf("%v in:\n%s", err, b)
		}
		if o != nil {
			out = append(out, o)
		}
	}
}

// at follows keys, and list elements by their name member, from o. It is nil where the path ends.
func at(o any, keys ...string) any {
	for _, k := range keys {
		switch v := o.(type) {
		case map[string]any:
			o = v[k]
		case []any:
			o = nil
			for _, e := range v {
				if m, ok := e.(map[string]any); ok && m["name"] == k {
					o = m
				}
			}
		default:
			return nil
		}
	}
	return o
}

func find(objects []object, kind, name string) object {
	for _, o := range objects {
		if o["kind"] == kind && at(o, "metadata", "name") == name {
			return o
		}
	}
	return nil
}

// build applies each generated Kustomization to a copy of deploy/kubernetes, as Flux would, and
// returns what each builds, by the Kustomization's name.
func build(t *testing.T, objects []object) map[string][]object {
	t.Helper()
	tree := t.TempDir()
	if err := os.CopyFS(tree, os.DirFS(repo("deploy", "kubernetes"))); err != nil {
		t.Fatal(err)
	}
	out := map[string][]object{}
	for _, o := range objects {
		if o["kind"] != "Kustomization" {
			continue
		}
		name := at(o, "metadata", "name").(string)
		source := path.Clean(at(o, "spec", "path").(string))
		k := object{
			"apiVersion": "kustomize.config.k8s.io/v1beta1", "kind": "Kustomization",
			"resources": []string{"../" + source},
			"namespace": at(o, "spec", "targetNamespace"),
		}
		if p := at(o, "spec", "patches"); p != nil {
			k["patches"] = p
		}
		if c, ok := at(o, "spec", "components").([]any); ok {
			var components []string
			for _, component := range c {
				components = append(components, "../"+path.Join(source, component.(string)))
			}
			k["components"] = components
		}
		dir := filepath.Join(tree, "build-"+name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		writeJSON(t, filepath.Join(dir, "kustomization.yaml"), k)
		var stderr bytes.Buffer
		cmd := exec.Command("kustomize", "build", dir)
		cmd.Stderr = &stderr
		b, err := cmd.Output()
		if err != nil {
			t.Fatalf("Kustomization %s does not build: %v\n%s", name, err, stderr.String())
		}
		out[name] = documents(t, b)
	}
	return out
}

func writeJSON(t *testing.T, file string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

//go:build resourceset

package resourceset_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/config"
)

type result struct {
	namespace string
	objects   []object            // what the ResourceSet makes
	built     map[string][]object // what each of its Kustomizations builds
	config    config.Config
	rawConfig object
	client    *client.ClientConfig
	rawClient object
}

// app is the Deployment as bronzeward-app applies it.
func (r result) app(t *testing.T) object {
	t.Helper()
	d := find(r.built["bronzeward-app"], "Deployment", "bronzeward")
	if d == nil {
		t.Fatal("bronzeward-app builds no Deployment bronzeward")
	}
	return d
}

func (r result) pod(t *testing.T, keys ...string) any {
	t.Helper()
	return at(r.app(t), append([]string{"spec", "template", "spec"}, keys...)...)
}

// check renders p and asserts what every supported installation must satisfy.
func check(t *testing.T, namespace string, p map[string]any) result {
	t.Helper()
	file, err := filled()
	if err != nil {
		t.Fatal(err)
	}
	objects, err := render(t, file, namespace, nest(p))
	if err != nil {
		t.Fatal(err)
	}
	r := result{namespace: namespace, objects: objects, built: build(t, objects)}

	for _, o := range objects {
		if at(o, "metadata", "namespace") != namespace {
			t.Errorf("%s %s is in namespace %v", o["kind"], at(o, "metadata", "name"), at(o, "metadata", "namespace"))
		}
		if o["kind"] != "Kustomization" {
			continue
		}
		spec := func(k ...string) any { return at(o, append([]string{"spec"}, k...)...) }
		if spec("sourceRef", "name") != "bronzeward-"+release || spec("serviceAccountName") != "bronzeward-reconciler" ||
			spec("targetNamespace") != namespace || spec("retryInterval") != "2m" {
			t.Errorf("Kustomization %v: spec %v", at(o, "metadata", "name"), o["spec"])
		}
		// What holds data is never pruned.
		name := at(o, "metadata", "name")
		if want := name != "bronzeward-database" && name != "bronzeward-vault"; spec("prune") != want {
			t.Errorf("Kustomization %v: prune %v, want %v", name, spec("prune"), want)
		}
		// A Cluster with no status yet counts as ready for Flux, so the database says when it is.
		exprs, _ := spec("healthCheckExprs").([]any)
		if name != "bronzeward-database" && exprs != nil {
			t.Errorf("Kustomization %v: healthCheckExprs %v", name, exprs)
		}
		// Without wait nothing here is health-checked, and an expression applies only to its apiVersion
		// and kind.
		if name == "bronzeward-database" && (spec("wait") != true || len(exprs) != 1 ||
			at(exprs[0], "apiVersion") != "postgresql.cnpg.io/v1" || at(exprs[0], "kind") != "Cluster" ||
			at(exprs[0], "current") != "status.conditions.exists(e, e.type == 'Ready' && e.status == 'True')") {
			t.Errorf("Kustomization %v: healthCheckExprs %v", name, exprs)
		}
	}

	cm := find(objects, "ConfigMap", configName)
	if cm == nil {
		t.Fatalf("no ConfigMap %s", configName)
	}
	file1, _ := at(cm, "data", "bronzeward.yaml").(string)
	if r.config, err = config.Load(strings.NewReader(file1)); err != nil {
		t.Fatalf("config.Load: %v\n%s", err, file1)
	}
	if err := yaml.Unmarshal([]byte(file1), &r.rawConfig); err != nil {
		t.Fatal(err)
	}
	clientText, _ := at(cm, "data", "bronzeward-client.json").(string)
	r.client = loadClient(t, clientText)
	if err := json.Unmarshal([]byte(clientText), &r.rawClient); err != nil {
		t.Fatal(err)
	}

	// Kustomize moves patched containers to the front: migrate fails before prepare.
	var order []string
	inits, _ := r.pod(t, "initContainers").([]any)
	for _, c := range inits {
		order = append(order, at(c, "name").(string))
	}
	if !slices.Equal(order, []string{"prepare", "migrate"}) {
		t.Errorf("init containers run as %v", order)
	}
	for what, got := range map[string]any{
		"the configuration volume": r.pod(t, "volumes", "config", "configMap", "name"),
		"the client file volume":   r.pod(t, "volumes", "client", "configMap", "name"),
		"BW_ISSUER_ORIGIN":         r.pod(t, "containers", "web", "env", "BW_ISSUER_ORIGIN", "valueFrom", "configMapKeyRef", "name"),
		"BW_PROVIDER_ORIGINS":      r.pod(t, "containers", "web", "env", "BW_PROVIDER_ORIGINS", "valueFrom", "configMapKeyRef", "name"),
	} {
		if got != configName {
			t.Errorf("%s names ConfigMap %v, want %s", what, got, configName)
		}
	}
	for _, c := range [][]string{{"initContainers", "prepare"}, {"initContainers", "migrate"}, {"containers", "server"}, {"containers", "web"}} {
		if image, _ := r.pod(t, c[0], c[1], "image").(string); image == "" || strings.HasSuffix(image, ":unset") {
			t.Errorf("container %s has image %q", c[1], image)
		}
	}
	for _, name := range []string{"server", "web"} {
		wantStopDelay(t, name, r.pod(t, "containers", name))
	}
	// The checksum covers everything of the ConfigMap the pod reads, so a change of any replaces it.
	var read strings.Builder
	for _, key := range []string{"bronzeward.yaml", "bronzeward-client.json", "issuerOrigin", "providerOrigins"} {
		value, _ := at(cm, "data", key).(string)
		read.WriteString(value)
	}
	sum := at(r.app(t), "spec", "template", "metadata", "annotations", "bronzeward/config-checksum")
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(read.String()))); sum != want {
		t.Errorf("config checksum %v, want %s", sum, want)
	}
	// Without it the ResourceSet counts the update complete before the new pods are ready.
	if wait := at(find(r.objects, "Kustomization", "bronzeward-app"), "spec", "wait"); wait != true {
		t.Errorf("bronzeward-app waits for its pods: %v", wait)
	}
	wantMounts(t, r)
	rbacCovers(t, r)
	keepForValidation(t, r)
	return r
}

// wantStopDelay: a gateway may still send to a pod for a moment after its deletion, so the container
// sleeps before it is told to stop.
func wantStopDelay(t *testing.T, name string, container any) {
	t.Helper()
	if got := at(container, "lifecycle", "preStop", "sleep", "seconds"); got != 10 {
		t.Errorf("%s sleeps %v s before it stops, want 10", name, got)
	}
}

// plainManifests: deploy/kubernetes/base is also applied without the ResourceSet.
func plainManifests(t *testing.T) {
	b, err := os.ReadFile(repo("deploy", "kubernetes", "base", "deployment.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var d object
	if err := yaml.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"server", "web"} {
		wantStopDelay(t, name, at(d, "spec", "template", "spec", "containers", name))
	}
}

// wantMounts: the pod's token reaches only the server, and the certificate's key only the web server.
func wantMounts(t *testing.T, r result) {
	t.Helper()
	for _, c := range []struct {
		list, name string
		want       []string
	}{
		{"initContainers", "prepare", []string{"certs", "private-cas"}},
		{"initContainers", "migrate", []string{"certs", "config"}},
		{"containers", "server", []string{"bao-token", "certs", "config"}},
		{"containers", "web", []string{"client", "tls", "web-config", "web-data"}},
	} {
		var got []string
		list, _ := r.pod(t, c.list, c.name, "volumeMounts").([]any)
		for _, m := range list {
			got = append(got, at(m, "name").(string))
		}
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s mounts %v, want %v", c.name, got, c.want)
		}
	}
	// The web server serves this one file of the ConfigMap, not the directory.
	if got := r.pod(t, "containers", "web", "volumeMounts", "client", "subPath"); got != "bronzeward-client.json" {
		t.Errorf("the client file is mounted from %v", got)
	}
}

// wantCAs: the pod trusts the ca.crt, and nothing else, of exactly these Secrets.
func wantCAs(t *testing.T, r result, want ...string) {
	t.Helper()
	var got []string
	sources, _ := r.pod(t, "volumes", "private-cas", "projected", "sources").([]any)
	for _, s := range sources {
		name, _ := at(s, "secret", "name").(string)
		got = append(got, name)
		if items, _ := at(s, "secret", "items").([]any); len(items) != 1 || at(items[0], "key") != "ca.crt" {
			t.Errorf("Secret %s gives %v", name, items)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("private CAs %v, want %v", got, want)
	}
}

// loadClient reads the client file as bronzewardctl does.
func loadClient(t *testing.T, text string) *client.ClientConfig {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(text))
	}))
	defer srv.Close()
	cc, err := client.FetchClientConfigContext(context.Background(), &client.Context{}, srv.URL, nil)
	if err != nil {
		t.Fatalf("the client file: %v\n%s", err, text)
	}
	return cc
}

// validation is where every case leaves what it made, for one run of manifests-check.sh.
var validation string

func keepForValidation(t *testing.T, r result) {
	t.Helper()
	if validation == "" {
		return
	}
	dir, err := os.MkdirTemp(validation, "case-*")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	add := func(name string, objects []object) {
		var b strings.Builder
		for _, o := range objects {
			y, err := yaml.Marshal(o)
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString("---\n")
			b.Write(y)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, name+".yaml")
	}
	add("generated", r.objects)
	for name, objects := range r.built {
		add(name, objects)
	}
	writeJSON(t, filepath.Join(dir, "kustomization.yaml"), object{
		"apiVersion": "kustomize.config.k8s.io/v1beta1", "kind": "Kustomization", "resources": files,
	})
}

var (
	inClusterDB    = map[string]any{"database.provisioning": "in-cluster", "database.host": nil, "database.passwordSecret": nil}
	inClusterStore = map[string]any{"secretStore.provisioning": "in-cluster", "secretStore.address": nil, "secretStore.tlsSecret": "bronzeward-openbao-tls"}
	httpRoute      = map[string]any{
		"exposure.type": "httproute", "internalTLSCAConfigMap": "bronzeward-internal-ca",
		"exposure.gateway.name": "public", "exposure.gateway.namespace": "gateways", "exposure.gateway.sectionName": "https",
	}
	ingress = map[string]any{"exposure.type": "ingress", "exposure.tlsSecret": "bronzeward-public-tls"}

	transitSettings = map[string]any{"address": "https://openbao.example.com:8200", "key_name": "bronzeward-unseal", "mount_path": "transit"}
	transit         = merge(inClusterStore, map[string]any{
		"secretStore.seal.type": "transit", "secretStore.seal.settings": transitSettings,
		"secretStore.seal.credentialsSecret": "my-transit-token",
	})
)

func merge(maps ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestSupported(t *testing.T) {
	validation = t.TempDir()
	t.Run("combinations", combinations)
	t.Run("seal and setup", sealAndSetup)
	t.Run("transit seal", transitSeal)
	t.Run("one at a time", oneAtATime)
	t.Run("every parameter", everyParameter)
	t.Run("steps", steps)
	t.Run("plain manifests", plainManifests)
	if !t.Failed() { // a -run that leaves cases out would report rules as unused
		t.Run("the Role grants nothing more", roleIsMinimal)
	}
	cmd := exec.Command("bash", repo("scripts", "ci", "manifests-check.sh"), validation)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("manifests-check.sh on what the cases made: %v\n%s", err, b)
	}
}

func combinations(t *testing.T) {
	stores := map[string]map[string]any{"external OpenBao": nil, "in-cluster OpenBao": inClusterStore}
	dbs := map[string]map[string]any{"external database": nil, "in-cluster database": inClusterDB}
	exposures := map[string]map[string]any{"no route": nil, "httproute": httpRoute, "ingress": ingress}
	for dbName, db := range dbs {
		for storeName, store := range stores {
			for exposureName, exposure := range exposures {
				t.Run(dbName+", "+storeName+", "+exposureName, func(t *testing.T) {
					r := check(t, "bronzeward", params(merge(db, store, exposure)))
					wantDatabase(t, r, db != nil)
					wantStore(t, r, store != nil)
					wantExposure(t, r, exposureName)
					var cas []string
					if db != nil {
						cas = append(cas, "bronzeward-db-ca")
					}
					if store != nil {
						cas = append(cas, "bronzeward-openbao-tls")
					}
					wantCAs(t, r, cas...)
				})
			}
		}
	}
}

func wantDatabase(t *testing.T, r result, included bool) {
	t.Helper()
	dsn, secret := "postgres://bronzeward@postgres.db.svc:5432/bronzeward?sslmode=verify-full", "bronzeward-database"
	if included {
		dsn, secret = "postgres://bronzeward@bronzeward-db-rw."+r.namespace+".svc:5432/bronzeward?sslmode=verify-full", "bronzeward-db-app"
	}
	if r.config.Database.DSN != dsn {
		t.Errorf("DSN %q, want %q", r.config.Database.DSN, dsn)
	}
	for _, c := range [][]string{{"initContainers", "migrate"}, {"containers", "server"}} {
		if got := r.pod(t, c[0], c[1], "env", "PGPASSWORD", "valueFrom", "secretKeyRef", "name"); got != secret {
			t.Errorf("%s reads the password from %v, want %s", c[1], got, secret)
		}
	}
	if got := find(r.built["bronzeward-database"], "Cluster", "bronzeward-db") != nil; got != included {
		t.Errorf("a Cluster: %v, want %v", got, included)
	}
	depends := at(find(r.objects, "Kustomization", "bronzeward-app"), "spec", "dependsOn", "bronzeward-database") != nil
	if depends != included {
		t.Errorf("bronzeward-app waits for bronzeward-database: %v, want %v", depends, included)
	}
}

func wantStore(t *testing.T, r result, included bool) {
	t.Helper()
	address := "https://openbao.vault.svc:8200"
	if included {
		address = "https://bronzeward-openbao." + r.namespace + ".svc:8200"
	}
	if got := r.config.Provider.Address; got != address {
		t.Errorf("provider.address %q, want %q", got, address)
	}
	vault := r.built["bronzeward-vault"]
	if got := find(vault, "StatefulSet", "bronzeward-openbao") != nil; got != included {
		t.Errorf("a StatefulSet: %v, want %v", got, included)
	}
	if included {
		hcl, _ := at(find(vault, "ConfigMap", "bronzeward-openbao-config"), "data", "config.hcl").(string)
		if want := `"https://bronzeward-openbao.` + r.namespace + `.svc:8200"`; !strings.Contains(hcl, want) {
			t.Errorf("config.hcl does not name %s:\n%s", want, hcl)
		}
	}
	if find(r.objects, "ConfigMap", "bronzeward-openbao-setup") == nil {
		t.Error("no ConfigMap bronzeward-openbao-setup: an external OpenBao is set up from it too")
	}
}

func wantExposure(t *testing.T, r result, exposure string) {
	t.Helper()
	route := r.built["bronzeward-route"]
	switch exposure {
	case "no route":
		if find(r.objects, "Kustomization", "bronzeward-route") != nil {
			t.Error("a bronzeward-route Kustomization without exposure")
		}
	case "httproute":
		h := find(route, "HTTPRoute", "bronzeward")
		parent, _ := at(h, "spec", "parentRefs").([]any)
		if len(parent) != 1 || at(parent[0], "name") != "public" || at(parent[0], "namespace") != "gateways" || at(parent[0], "sectionName") != "https" {
			t.Errorf("parentRefs %v", parent)
		}
		if got := at(h, "spec", "hostnames"); !reflect.DeepEqual(got, []any{"bronzeward.example.com"}) {
			t.Errorf("hostnames %v", got)
		}
		validation := at(find(route, "BackendTLSPolicy", "bronzeward"), "spec", "validation")
		ca, _ := at(validation, "caCertificateRefs").([]any)
		if at(validation, "hostname") != "bronzeward."+r.namespace+".svc" || len(ca) != 1 || at(ca[0], "name") != "bronzeward-internal-ca" {
			t.Errorf("BackendTLSPolicy validation %v", validation)
		}
	case "ingress":
		spec := at(find(route, "Ingress", "bronzeward"), "spec")
		tls, _ := at(spec, "tls").([]any)
		rules, _ := at(spec, "rules").([]any)
		if len(tls) != 1 || at(tls[0], "secretName") != "bronzeward-public-tls" || len(rules) != 1 || at(rules[0], "host") != "bronzeward.example.com" {
			t.Errorf("Ingress %v", spec)
		}
	}
}

func sealAndSetup(t *testing.T) {
	for _, seal := range []string{"shamir", "static", "transit"} {
		for _, setup := range []string{"manual", "job"} {
			t.Run(seal+", "+setup, func(t *testing.T) {
				set := merge(inClusterStore, map[string]any{"secretStore.seal.type": seal, "secretStore.setup": setup})
				switch seal {
				case "static":
					set["secretStore.seal.keySecret"] = "my-seal-key"
				case "transit":
					set = merge(transit, map[string]any{"secretStore.setup": setup})
				}
				if setup == "job" {
					set["secretStore.rootTokenSecret"] = "my-root-token"
				}
				r := check(t, "bronzeward", params(set))
				sources, _ := at(find(r.built["bronzeward-vault"], "StatefulSet", "bronzeward-openbao"), "spec", "template", "spec", "volumes", "seal", "projected", "sources").([]any)
				var secrets []any
				for _, s := range sources {
					if n := at(s, "secret", "name"); n != nil {
						secrets = append(secrets, n)
					}
				}
				if want := seal == "static"; want != (len(secrets) == 1 && secrets[0] == "my-seal-key") {
					t.Errorf("seal secrets %v with seal %s", secrets, seal)
				}
				job := find(r.built["bronzeward-setup"], "Job", "bronzeward-openbao-setup")
				if (job != nil) != (setup == "job") {
					t.Errorf("a setup Job: %v", job != nil)
				}
				if job != nil {
					if got := at(job, "spec", "template", "spec", "volumes", "root-token", "secret", "secretName"); got != "my-root-token" {
						t.Errorf("root token from %v", got)
					}
				}
			})
		}
	}
}

// transitSeal checks what the transit seal hands OpenBao: seal.hcl as written from the settings, the
// token's one variable, and the CA file.
func transitSeal(t *testing.T) {
	all := merge(transitSettings, map[string]any{"mount_path": "ops/transit/", "namespace": "ops/bronzeward", "tls_server_name": "bao.example.com"})
	for _, c := range []struct {
		name string
		set  map[string]any
		ca   any
		hcl  string
	}{
		{"required settings", transit, nil, `seal "transit" {
  address = "https://openbao.example.com:8200"
  key_name = "bronzeward-unseal"
  mount_path = "transit"
  tls_ca_cert = "/etc/ssl/certs/ca-certificates.crt"
}
`},
		{"every setting and a CA", merge(transit, map[string]any{"secretStore.seal.settings": all, "secretStore.seal.caSecret": "my-transit-ca", "images.openbao": "registry.example.com/openbao:1"}), "my-transit-ca", `seal "transit" {
  address = "https://openbao.example.com:8200"
  key_name = "bronzeward-unseal"
  mount_path = "ops/transit/"
  namespace = "ops/bronzeward"
  tls_server_name = "bao.example.com"
  tls_ca_cert = "/seal/ca.crt"
}
`},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := check(t, "bronzeward", params(c.set))
			vault := r.built["bronzeward-vault"]
			if got := at(find(vault, "ConfigMap", "bronzeward-openbao-seal-config"), "data", "seal.hcl"); got != c.hcl {
				t.Errorf("seal.hcl:\n%v\nwant:\n%s", got, c.hcl)
			}
			// Created once: a changed parameter does not reach it, which the operator page says.
			if got := at(find(vault, "ConfigMap", "bronzeward-openbao-seal-config"), "metadata", "annotations", "kustomize.toolkit.fluxcd.io/ssa"); got != "IfNotPresent" {
				t.Errorf("seal ConfigMap ssa %v", got)
			}
			pod := at(find(vault, "StatefulSet", "bronzeward-openbao"), "spec", "template", "spec")
			ref := at(pod, "containers", "openbao", "env", "VAULT_TRANSIT_SEAL_TOKEN", "valueFrom", "secretKeyRef")
			if want := map[string]any{"name": "my-transit-token", "key": "VAULT_TRANSIT_SEAL_TOKEN"}; !reflect.DeepEqual(ref, want) {
				t.Errorf("the token comes from %v", ref)
			}
			if from := at(pod, "containers", "openbao", "envFrom"); from != nil {
				t.Errorf("envFrom %v", from)
			}
			if command, _ := at(pod, "containers", "openbao", "command").([]any); !slices.Contains(command, any("-config=/seal/seal.hcl")) {
				t.Errorf("command %v", command)
			}
			var secrets []any
			env, _ := at(pod, "containers", "openbao", "env").([]any)
			for _, e := range env {
				if name := at(e, "valueFrom", "secretKeyRef", "name"); name != nil {
					secrets = append(secrets, at(e, "name"))
				}
			}
			if want := []any{"VAULT_TRANSIT_SEAL_TOKEN"}; !reflect.DeepEqual(secrets, want) {
				t.Errorf("variables from Secrets %v", secrets)
			}
			want := []any{map[string]any{"configMap": map[string]any{"name": "bronzeward-openbao-seal-config"}}}
			if c.ca != nil {
				want = append(want, map[string]any{"secret": map[string]any{"name": c.ca, "items": []any{map[string]any{"key": "ca.crt", "path": "ca.crt"}}}})
			}
			if sources := at(pod, "volumes", "seal", "projected", "sources"); !reflect.DeepEqual(sources, want) {
				t.Errorf("projected sources %v, want %v", sources, want)
			}
			if at(pod, "containers", "openbao", "volumeMounts", "seal", "mountPath") != "/seal" {
				t.Errorf("mounts %v", at(pod, "containers", "openbao", "volumeMounts"))
			}
		})
	}
}

func oneAtATime(t *testing.T) {
	replicas := func(t *testing.T, r result, want int, pdb bool) {
		t.Helper()
		if got := at(r.app(t), "spec", "replicas"); got != want {
			t.Errorf("replicas %v, want %d", got, want)
		}
		budget := find(r.objects, "PodDisruptionBudget", "bronzeward")
		if (budget != nil) != pdb {
			t.Errorf("a PodDisruptionBudget: %v, want %v", budget != nil, pdb)
		}
		if budget != nil && at(budget, "spec", "maxUnavailable") != 1 {
			t.Errorf("PodDisruptionBudget %v", at(budget, "spec"))
		}
	}
	run := func(name, namespace string, set map[string]any, want func(*testing.T, result)) {
		t.Run(name, func(t *testing.T) {
			r := check(t, namespace, params(set))
			if want != nil {
				want(t, r)
			}
		})
	}
	run("defaults", "bronzeward", nil, func(t *testing.T, r result) {
		replicas(t, r, 1, false)
		if got := r.pod(t, "terminationGracePeriodSeconds"); got != 330 {
			t.Errorf("terminationGracePeriodSeconds %v, want 330", got)
		}
		if got := r.config.Provider.Namespace; got != "bronzeward" {
			t.Errorf("provider.namespace %q", got)
		}
		source := find(r.objects, "OCIRepository", "bronzeward-"+release)
		if at(source, "spec", "ref", "tag") != release || at(source, "spec", "verify", "provider") != "cosign" {
			t.Errorf("OCIRepository %v", at(source, "spec"))
		}
		policiesEqualFixtures(t, r)
		if got := at(find(r.objects, "ConfigMap", configName), "data", "providerOrigins"); got != "https://idp.example.com" {
			t.Errorf("providerOrigins %v, want the issuer's origin", got)
		}
		if got := at(find(r.objects, "ConfigMap", "bronzeward-openbao-setup"), "metadata", "annotations", "fluxcd.controlplane.io/prune"); got != "disabled" {
			t.Errorf("the setup ConfigMap is pruned with the installation: %v", got)
		}
	})
	run("long transport deadline", "bronzeward", map[string]any{"execution.maxTransportDeadline": "20m", "talos.maxCertLifetime": "30m"}, func(t *testing.T, r result) {
		if got := r.pod(t, "terminationGracePeriodSeconds"); got != 1230 {
			t.Errorf("terminationGracePeriodSeconds %v, want 1230", got)
		}
	})
	// Zero-padded numbers are decimal: an octal reading would refuse "08" or shorten "010".
	for _, c := range []struct {
		deadline string
		grace    int
	}{{"010m", 630}, {"1h08m", 4110}} {
		run("zero-padded deadline "+c.deadline, "bronzeward", map[string]any{"execution.maxTransportDeadline": c.deadline, "talos.maxCertLifetime": "2h"}, func(t *testing.T, r result) {
			if got := r.pod(t, "terminationGracePeriodSeconds"); got != c.grace {
				t.Errorf("terminationGracePeriodSeconds %v, want %d", got, c.grace)
			}
		})
	}
	run("replicas", "bronzeward", map[string]any{"replicas": 2}, func(t *testing.T, r result) { replicas(t, r, 2, true) })
	run("stopped", "bronzeward", map[string]any{"replicas": 2, "stopped": true}, func(t *testing.T, r result) { replicas(t, r, 0, false) })
	// An unready database must not keep a stop from being applied.
	run("stopped with an included database", "bronzeward", merge(inClusterDB, map[string]any{"stopped": true}), func(t *testing.T, r result) {
		replicas(t, r, 0, false)
		if got := at(find(r.objects, "Kustomization", "bronzeward-app"), "spec", "dependsOn"); got != nil {
			t.Errorf("bronzeward-app waits for %v while stopped", got)
		}
	})
	run("recovery start", "bronzeward", map[string]any{"replicas": 3, "recoveryStart": true}, func(t *testing.T, r result) {
		replicas(t, r, 1, false)
		command, _ := r.pod(t, "containers", "server", "command").([]any)
		if !slices.Contains(command, any("-recovery-start")) {
			t.Errorf("server command %v", command)
		}
		if got := at(r.app(t), "spec", "strategy"); !reflect.DeepEqual(got, map[string]any{"type": "Recreate"}) {
			t.Errorf("strategy %v", got)
		}
	})
	run("backup", "bronzeward", merge(inClusterDB, map[string]any{"database.backup.objectStore": "my-store", "database.backup.schedule": "0 0 3 * * *"}), func(t *testing.T, r result) {
		db := r.built["bronzeward-database"]
		if got := at(find(db, "ScheduledBackup", "bronzeward-db"), "spec", "schedule"); got != "0 0 3 * * *" {
			t.Errorf("schedule %v", got)
		}
		plugins, _ := at(find(db, "Cluster", "bronzeward-db"), "spec", "plugins").([]any)
		if len(plugins) != 1 || at(plugins[0], "parameters", "barmanObjectName") != "my-store" || at(plugins[0], "isWALArchiver") != true {
			t.Errorf("plugins %v", plugins)
		}
	})
	run("database size", "bronzeward", merge(inClusterDB, map[string]any{"database.instances": 3, "database.storage.size": "20Gi", "database.storage.class": "fast", "images.postgres": "mirror.example.com/postgresql:17"}), func(t *testing.T, r result) {
		spec := at(find(r.built["bronzeward-database"], "Cluster", "bronzeward-db"), "spec")
		if at(spec, "instances") != 3 || at(spec, "storage", "size") != "20Gi" || at(spec, "storage", "storageClass") != "fast" || at(spec, "imageName") != "mirror.example.com/postgresql:17" {
			t.Errorf("Cluster %v", spec)
		}
	})
	run("OpenBao size and image", "bronzeward", merge(inClusterStore, map[string]any{"secretStore.storage.size": "20Gi", "secretStore.storage.class": "fast", "images.openbao": "mirror.example.com/openbao:2.6.6", "secretStore.tlsSecret": "my-bao-tls", "secretStore.setup": "job", "secretStore.rootTokenSecret": "root"}), func(t *testing.T, r result) {
		set := find(r.built["bronzeward-vault"], "StatefulSet", "bronzeward-openbao")
		claims, _ := at(set, "spec", "volumeClaimTemplates").([]any)
		if len(claims) != 1 || at(claims[0], "spec", "resources", "requests", "storage") != "20Gi" || at(claims[0], "spec", "storageClassName") != "fast" {
			t.Errorf("claims %v", claims)
		}
		job := find(r.built["bronzeward-setup"], "Job", "bronzeward-openbao-setup")
		for what, o := range map[string]object{"StatefulSet": set, "Job": job} {
			if got := at(o, "spec", "template", "spec", "volumes", "tls", "secret", "secretName"); got != "my-bao-tls" {
				t.Errorf("%s: tls from %v", what, got)
			}
		}
		if got := at(set, "spec", "template", "spec", "containers", "openbao", "image"); got != "mirror.example.com/openbao:2.6.6" {
			t.Errorf("StatefulSet image %v", got)
		}
		if got := at(job, "spec", "template", "spec", "containers", "setup", "image"); got != "mirror.example.com/openbao:2.6.6" {
			t.Errorf("Job image %v", got)
		}
		wantCAs(t, r, "my-bao-tls")
	})
	run("optional identities", "bronzeward", map[string]any{"secretStore.signer": false, "secretStore.presence": false, "secretStore.report": true}, func(t *testing.T, r result) {
		roles := r.config.Provider.KubernetesAuth.Roles
		if roles.Signer != "" || roles.Presence != "" || roles.OrphanReport != "bw-orphan-report" {
			t.Errorf("roles %+v", roles)
		}
	})
	run("key names", "bronzeward", map[string]any{
		// Swapped with the defaults on purpose: a replacement in sequence would rewrite its own result.
		"secretStore.keys.baseline": "bw-staging", "secretStore.keys.staging": "bw-baseline",
		"secretStore.keys.digest": "team.a_digest", "secretStore.keys.artifact": "team.a-artifact",
	}, func(t *testing.T, r result) {
		keys := r.config.Provider.Keys
		if keys.Baseline != "bw-staging" || keys.Staging != "bw-baseline" || keys.Digest != "team.a_digest" || keys.Artifact != "team.a-artifact" {
			t.Errorf("keys %+v", keys)
		}
		policiesNameKeys(t, r, map[string]string{"baseline": "bw-staging", "staging": "bw-baseline", "digest": "team.a_digest", "artifact": "team.a-artifact"})
	})
	run("root namespace", "bronzeward", map[string]any{"secretStore.namespace": ""}, func(t *testing.T, r result) {
		if r.config.Provider.Namespace != "" {
			t.Errorf("provider.namespace %q", r.config.Provider.Namespace)
		}
	})
	run("another source, unverified", "bronzeward", map[string]any{"source.url": "oci://mirror.example.com:5000/bronzeward/deploy", "source.verify": false}, func(t *testing.T, r result) {
		source := find(r.objects, "OCIRepository", "bronzeward-"+release)
		if at(source, "spec", "url") != "oci://mirror.example.com:5000/bronzeward/deploy" || at(source, "spec", "verify") != nil {
			t.Errorf("OCIRepository %v", at(source, "spec"))
		}
	})
	run("images and resources", "bronzeward", map[string]any{
		"images.server": "mirror.example.com/bronzeward:1", "images.web": "mirror.example.com/bronzeward-web:1",
		"resources.server": map[string]any{"requests": map[string]any{"cpu": "100m"}}, "resources.web": map[string]any{"limits": map[string]any{"memory": "64Mi"}},
	}, func(t *testing.T, r result) {
		for _, c := range []struct{ list, name, image string }{
			{"initContainers", "prepare", "mirror.example.com/bronzeward-web:1"},
			{"initContainers", "migrate", "mirror.example.com/bronzeward:1"},
			{"containers", "server", "mirror.example.com/bronzeward:1"},
			{"containers", "web", "mirror.example.com/bronzeward-web:1"},
		} {
			if got := r.pod(t, c.list, c.name, "image"); got != c.image {
				t.Errorf("%s image %v", c.name, got)
			}
		}
		if r.pod(t, "containers", "server", "resources", "requests", "cpu") != "100m" || r.pod(t, "containers", "web", "resources", "limits", "memory") != "64Mi" {
			t.Errorf("resources %v", r.pod(t, "containers"))
		}
	})
	run("private authority", "bronzeward", map[string]any{"caBundleSecret": "my-authorities"}, func(t *testing.T, r result) {
		wantCAs(t, r, "my-authorities")
	})
	run("plain HTTP OpenBao", "bronzeward", map[string]any{"secretStore.address": "http://openbao.vault:8200", "secretStore.plainHTTPHosts": []any{"openbao.vault"}}, nil)
	run("sslMode require, IPv6, port and names", "bronzeward", map[string]any{"database.sslMode": "require", "database.host": "fd00::1", "database.port": 6432, "database.name": "bw.data", "database.user": "bw-user_1"}, func(t *testing.T, r result) {
		if want := "postgres://bw-user_1@[fd00::1]:6432/bw.data?sslmode=require"; r.config.Database.DSN != want {
			t.Errorf("DSN %q, want %q", r.config.Database.DSN, want)
		}
	})
	run("accepted shell values", "bronzeward", merge(inClusterStore, map[string]any{
		"secretStore.auth.mount": "team-a/kubernetes", "secretStore.auth.audience": "https://bao.example.com:8200/a_b",
		"secretStore.namespace": "ops/bw", "secretStore.signer": false, "secretStore.report": true,
	}), func(t *testing.T, r result) {
		if got := r.config.Provider.KubernetesAuth.Mount; got != "team-a/kubernetes" {
			t.Errorf("mount %q", got)
		}
		if got := r.pod(t, "volumes", "bao-token", "projected", "sources"); !strings.Contains(fmt.Sprint(got), "audience:https://bao.example.com:8200/a_b") {
			t.Errorf("token %v", got)
		}
		setupDefaults(t, r, []string{"ops/bw", "team-a/kubernetes", "https://bao.example.com:8200/a_b", "bw-baseline", "bw-staging", "bw-digest", "bw-artifact", "false", "true", "true"})
	})

	t.Run("the origins alone replace the pods", func(t *testing.T) {
		sum := func(set map[string]any) any {
			return at(check(t, "bronzeward", params(set)).app(t), "spec", "template", "metadata", "annotations", "bronzeward/config-checksum")
		}
		before := sum(nil)
		if after := sum(map[string]any{"oidc.providerOrigins": "https://idp.example.com https://token.example.com"}); after == before {
			t.Errorf("checksum %v unchanged by oidc.providerOrigins", after)
		}
	})

	// Values no pattern restricts reach the file and the client file byte for byte.
	const hostile = "a\"b'c$(id) d: e #f\ng\\h{{ << >> `i`"
	// A role's group takes no line break (TestRefused).
	group := strings.ReplaceAll(hostile, "\n", " ")
	role := []any{map[string]any{"group": group, "installation": true}}
	run("hostile free values", "bronzeward", map[string]any{
		"oidc.audience": hostile, "oidc.cliClientId": hostile, "oidc.webClientId": hostile,
		"oidc.groupsClaim": hostile, "oidc.displayClaim": hostile, "roles.viewer": role,
	}, func(t *testing.T, r result) {
		o := r.config.Auth.OIDC
		for what, got := range map[string]string{
			"audience": o.Audience, "groupsClaim": o.GroupsClaim, "displayClaim": o.DisplayClaim,
			"client audience": r.client.Audience, "cliClientId": r.client.CLIClientID, "webClientId": r.client.WebClientID,
		} {
			if got != hostile {
				t.Errorf("%s arrives as %q", what, got)
			}
		}
		if got := r.config.Auth.Roles.Viewer[0].Group; got != group {
			t.Errorf("group arrives as %q", got)
		}
	})
}

// everyParameter sets every setting the server's file and the client file hold, so that a field
// neither writes is found here: a new one fails this test until the template sets it or it is named
// below with the reason.
func everyParameter(t *testing.T) {
	role := func(group string) []any { return []any{map[string]any{"group": group, "installation": true}} }
	annotation := map[string]any{"nginx.ingress.kubernetes.io/backend-protocol": "HTTPS # \"x\": $(y)\n"}
	r := check(t, "bw-prod", params(merge(inClusterDB, ingress, map[string]any{
		"secretStore.plainHTTPHosts": []any{"openbao.vault"}, "secretStore.address": "http://openbao.vault:8200",
		"secretStore.report": true,
		"oidc.groupsClaim":   "roles", "oidc.displayClaim": "name", "oidc.maxTokenLifetime": "10m",
		"oidc.scopes": "urn:zitadel:iam:org:project:id:1:aud", "oidc.providerOrigins": "https://idp.example.com https://token.example.com:8443",
		"web.ingestWaitSeconds": 30,
		"roles.author":          role("bw-authors"), "roles.publisher": role("bw-publishers"), "roles.warden": role("bw-approvers"),
		"deniedSubjects":                 []any{map[string]any{"iss": "https://idp.example.com", "sub": "1"}},
		"execution.maxTransportDeadline": "4m", "execution.settleFloor": "45s", "execution.driftInterval": "9m",
		"execution.planDefaults.expiry": "12h", "execution.planDefaults.maxObservationAge": "3m",
		"execution.planDefaults.checkValidity": "6m", "execution.planDefaults.transportDeadline": "2m",
		"execution.planDefaults.verificationDeadline": "8m", "execution.planDefaults.maxAttempts": 2,
		"talos.maxCertLifetime": "20m", "handouts.maxLifetime": "48h",
		"ingestion.heartbeat": "6s", "ingestion.lease": "20s", "ingestion.absoluteExpiry": "12m", "ingestion.sweep": "30s",
		"exposure.ingressClassName": "nginx", "exposure.annotations": annotation,
	})))
	excluded := map[string]string{
		"auth.oidc.plainHTTPHosts":    "the deployment refuses an http issuer",
		"provider.ingestionTokenFile": "pod sign-in replaces token files",
		"provider.compilerTokenFile":  "pod sign-in replaces token files",
		"provider.metadataTokenFile":  "pod sign-in replaces token files",
		"provider.executorTokenFile":  "pod sign-in replaces token files",
		"provider.reportTokenFile":    "pod sign-in replaces token files",
		"provider.signerTokenFile":    "pod sign-in replaces token files",
		"provider.presenceTokenFile":  "pod sign-in replaces token files",
	}
	for _, field := range yamlFields(reflect.TypeFor[config.Config](), "") {
		_, skipped := excluded[field]
		written := at(r.rawConfig, strings.Split(field, ".")...) != nil
		if written == skipped {
			t.Errorf("config field %s: written %v, excluded %v", field, written, skipped)
		}
	}
	members := []string{"ingestWaitSeconds"} // read by the web client only (web/src/config.ts)
	for f := range reflect.TypeFor[client.ClientConfig]().Fields() {
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "-" {
			members = append(members, name)
		}
	}
	for _, m := range members {
		if r.rawClient[m] == nil {
			t.Errorf("the client file has no %s", m)
		}
	}
	for m := range r.rawClient {
		if !slices.Contains(members, m) {
			t.Errorf("the client file has a member no reader knows: %s", m)
		}
	}
	if got := r.rawClient["ingestWaitSeconds"]; got != float64(30) {
		t.Errorf("ingestWaitSeconds %v", got)
	}
	for field, want := range map[string]any{
		"listen": "127.0.0.1:8080", "health.listen": ":8082", "auth.oidc.groupsClaim": "roles", "auth.oidc.displayClaim": "name",
		"auth.oidc.maxTokenLifetime": "10m", "execution.maxTransportDeadline": "4m", "execution.settleFloor": "45s",
		"execution.driftInterval": "9m", "execution.planDefaults.expiry": "12h",
		"execution.planDefaults.maxObservationAge": "3m", "execution.planDefaults.checkValidity": "6m",
		"execution.planDefaults.transportDeadline": "2m", "execution.planDefaults.verificationDeadline": "8m",
		"execution.planDefaults.maxAttempts": 2, "talos.maxCertLifetime": "20m", "handouts.maxLifetime": "48h",
		"ingestion.instance": "bronzeward", "ingestion.heartbeat": "6s", "ingestion.lease": "20s",
		"ingestion.absoluteExpiry": "12m", "ingestion.sweep": "30s", "provider.plainHTTPHosts": []any{"openbao.vault"},
		"auth.deniedSubjects": []any{map[string]any{"iss": "https://idp.example.com", "sub": "1"}},
	} {
		if got := at(r.rawConfig, strings.Split(field, ".")...); !reflect.DeepEqual(got, want) {
			t.Errorf("%s is %v, want %v", field, got, want)
		}
	}
	cm := find(r.objects, "ConfigMap", configName)
	if at(cm, "data", "issuerOrigin") != "https://idp.example.com" || at(cm, "data", "providerOrigins") != "https://idp.example.com https://token.example.com:8443" {
		t.Errorf("origins %v", at(cm, "data"))
	}
	in := find(r.built["bronzeward-route"], "Ingress", "bronzeward")
	if at(in, "spec", "ingressClassName") != "nginx" || !reflect.DeepEqual(at(in, "metadata", "annotations"), map[string]any{"nginx.ingress.kubernetes.io/backend-protocol": annotation["nginx.ingress.kubernetes.io/backend-protocol"]}) {
		t.Errorf("Ingress %v %v", at(in, "metadata"), at(in, "spec"))
	}
}

// steps: the operator health-checks its last step only after it has deleted what is no longer
// rendered, so everything that needs a check is in an earlier one, and the last holds a marker alone.
func steps(t *testing.T) {
	file, err := filled()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var rs object
	if err := yaml.Unmarshal(b, &rs); err != nil {
		t.Fatal(err)
	}
	all, _ := at(rs, "spec", "steps").([]any)
	if len(all) < 2 {
		t.Fatalf("%d step: old objects are deleted before it is health-checked", len(all))
	}
	if at(rs, "spec", "wait") != true {
		t.Error("the ResourceSet does not health-check its steps")
	}
	p := nest(params(merge(inClusterDB, inClusterStore, ingress, map[string]any{
		"replicas": 2, "secretStore.setup": "job", "secretStore.rootTokenSecret": "root",
		"database.backup.objectStore": "my-store", "database.backup.schedule": "0 0 3 * * *",
	})))
	only := func(part []any) []object {
		t.Helper()
		at(rs, "spec").(map[string]any)["steps"] = part
		cut := filepath.Join(t.TempDir(), "resourceset.yaml")
		writeJSON(t, cut, rs)
		objects, err := render(t, cut, "bronzeward", p)
		if err != nil {
			t.Fatal(err)
		}
		return objects
	}
	whole, before, last := only(all), only(all[:len(all)-1]), only(all[len(all)-1:])
	if len(last) != 1 || last[0]["kind"] != "ConfigMap" || at(last[0], "metadata", "name") != "bronzeward-release" ||
		!reflect.DeepEqual(last[0]["data"], map[string]any{"release": release}) {
		t.Errorf("the last step holds %v", last)
	}
	if len(before)+1 != len(whole) || find(before, "ConfigMap", "bronzeward-release") != nil {
		t.Errorf("%d objects in all, %d before the last step", len(whole), len(before))
	}
}

// yamlFields lists the settings of a configuration type, as dotted paths of their yaml names.
func yamlFields(t reflect.Type, prefix string) []string {
	var out []string
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "-" {
			continue
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct && ft != reflect.TypeFor[yaml.Node]() {
			out = append(out, yamlFields(ft, prefix+name+".")...)
			continue
		}
		out = append(out, prefix+name)
	}
	return out
}

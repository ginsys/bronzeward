//go:build resourceset

package resourceset_test

import (
	"bytes"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func setupFiles(t *testing.T, r result) map[string]any {
	t.Helper()
	data, _ := at(find(r.objects, "ConfigMap", "bronzeward-openbao-setup"), "data").(map[string]any)
	if len(data) != 8 {
		t.Fatalf("bronzeward-openbao-setup holds %d files, want setup.sh and 7 policies", len(data))
	}
	return data
}

func policiesEqualFixtures(t *testing.T, r result) {
	t.Helper()
	for name, got := range setupFiles(t, r) {
		if name == "setup.sh" {
			continue
		}
		want, err := os.ReadFile(repo("fixtures", "openbao", "policies", name))
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s differs from the fixture:\n%s", name, got)
		}
	}
}

var transitPath = regexp.MustCompile(`(?m)^path "transit/(encrypt|decrypt|hmac)/([^"]+)"`)

// policiesNameKeys asserts that every Transit path holds the operator's name for the key the
// fixture's policy names.
func policiesNameKeys(t *testing.T, r result, keys map[string]string) {
	t.Helper()
	seen := 0
	for name, got := range setupFiles(t, r) {
		if name == "setup.sh" {
			continue
		}
		fixture, err := os.ReadFile(repo("fixtures", "openbao", "policies", name))
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, m := range transitPath.FindAllStringSubmatch(string(fixture), -1) {
			want = append(want, m[1]+"/"+keys[strings.TrimPrefix(m[2], "bw-")])
		}
		var paths []string
		for _, m := range transitPath.FindAllStringSubmatch(got.(string), -1) {
			paths = append(paths, m[1]+"/"+m[2])
		}
		if !slices.Equal(paths, want) {
			t.Errorf("%s: Transit paths %v, want %v", name, paths, want)
		}
		seen += len(paths)
	}
	if seen == 0 {
		t.Error("no policy names a Transit path")
	}
}

// setupDefaults runs the lines the ResourceSet adds to setup.sh in an empty environment and compares
// the values the script would read.
func setupDefaults(t *testing.T, r result, want []string) {
	t.Helper()
	script := setupFiles(t, r)["setup.sh"].(string)
	original, err := os.ReadFile(repo("deploy", "kubernetes", "options", "openbao-setup", "setup.sh"))
	if err != nil {
		t.Fatal(err)
	}
	var added []string
	var rest []string
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(line, "BW_") || strings.HasPrefix(line, "# Set by the ResourceSet") {
			added = append(added, line)
		} else {
			rest = append(rest, line)
		}
	}
	if strings.Join(rest, "\n") != string(original) {
		t.Error("setup.sh differs from the repository's beyond the added lines")
	}
	if !strings.HasPrefix(script, "#!/bin/sh\n# Set by the ResourceSet") {
		t.Errorf("the added lines do not follow the first line:\n%.300s", script)
	}
	names := []string{"BW_BAO_NAMESPACE", "BW_AUTH_MOUNT", "BW_AUDIENCE", "BW_KEY_BASELINE", "BW_KEY_STAGING", "BW_KEY_DIGEST", "BW_KEY_ARTIFACT", "BW_SIGNER", "BW_PRESENCE", "BW_REPORT"}
	show := "set -u\n" + strings.Join(added, "\n") + "\nprintf '%s\\n' \"$" + strings.Join(names, "\" \"$") + "\"\n"
	run := func(env ...string) []string {
		var out bytes.Buffer
		cmd := exec.Command("sh", "-c", show)
		cmd.Env = append([]string{}, env...)
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		return strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	}
	if got := run(); !slices.Equal(got, want) {
		t.Errorf("setup.sh reads %v, want %v", got, want)
	}
	if got := run("BW_AUTH_MOUNT=mine", "BW_BAO_NAMESPACE="); got[1] != "mine" || got[0] != "" {
		t.Errorf("a variable already set does not win: %v", got)
	}
}

// The parameters page holds one table row per parameter, with the template's default.
func TestParametersPage(t *testing.T) {
	template, err := os.ReadFile(repo("deploy", "kubernetes", "install", "resourceset.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*<<- \$_ := set \$p "([^"]+)" (.+?) >>$`).FindAllStringSubmatch(string(template), -1) {
		value := strings.Trim(m[2], `"`)
		if value != "" {
			value = "`" + value + "`"
		}
		declared[m[1]] = value
	}
	if len(declared) < 50 {
		t.Fatalf("read %d parameters from the template", len(declared))
	}
	page, err := os.ReadFile(repo("docs", "operator", "deployment", "kubernetes-parameters.md"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([A-Za-z.]+)` \\| ([^|]*) \\|").FindAllStringSubmatch(string(page), -1) {
		if _, twice := listed[m[1]]; twice {
			t.Errorf("the page lists %s twice", m[1])
		}
		listed[m[1]] = strings.TrimSpace(m[2])
	}
	for name, def := range declared {
		got, ok := listed[name]
		switch {
		case !ok:
			t.Errorf("the page does not list %s", name)
		case def != "" && got != def:
			t.Errorf("%s: the page says default %q, the template %q", name, got, def)
		case def == "" && strings.HasPrefix(got, "`"):
			t.Errorf("%s: the page names default %s, the template has none", name, got)
		}
	}
	for name := range listed {
		if _, ok := declared[name]; !ok {
			t.Errorf("the page lists %s, which the template does not have", name)
		}
	}
}

// The reconciler's Role: what each kind is called in a rule. Pods and ReplicaSets are not made, only
// read, by the health check of a Deployment.
var (
	resourceOf = map[string]string{
		"/ServiceAccount": "/serviceaccounts", "/ConfigMap": "/configmaps", "/Service": "/services",
		"apps/Deployment": "apps/deployments", "apps/StatefulSet": "apps/statefulsets", "batch/Job": "batch/jobs",
		"policy/PodDisruptionBudget":                 "policy/poddisruptionbudgets",
		"networking.k8s.io/Ingress":                  "networking.k8s.io/ingresses",
		"gateway.networking.k8s.io/HTTPRoute":        "gateway.networking.k8s.io/httproutes",
		"gateway.networking.k8s.io/BackendTLSPolicy": "gateway.networking.k8s.io/backendtlspolicies",
		"postgresql.cnpg.io/Cluster":                 "postgresql.cnpg.io/clusters",
		"postgresql.cnpg.io/ScheduledBackup":         "postgresql.cnpg.io/scheduledbackups",
		"source.toolkit.fluxcd.io/OCIRepository":     "source.toolkit.fluxcd.io/ocirepositories",
		"kustomize.toolkit.fluxcd.io/Kustomization":  "kustomize.toolkit.fluxcd.io/kustomizations",
		"fluxcd.controlplane.io/ResourceSet":         "fluxcd.controlplane.io/resourcesets",
	}
	healthOnly = []string{"/pods", "apps/replicasets"}
)

// role returns the verbs the reconciler's Role grants, by group/resource.
func role(t *testing.T) map[string][]string {
	t.Helper()
	b, err := os.ReadFile(repo("deploy", "kubernetes", "prerequisites", "reconciler-rbac.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	granted := map[string][]string{}
	for _, o := range documents(t, b) {
		switch o["kind"] {
		case "ServiceAccount", "RoleBinding":
		case "Role":
			rules, _ := o["rules"].([]any)
			for _, rule := range rules {
				// A rule limited to names would not cover what the tests count it for.
				if names := at(rule, "resourceNames"); names != nil {
					t.Errorf("a rule is limited to %v", names)
				}
				for _, g := range at(rule, "apiGroups").([]any) {
					for _, r := range at(rule, "resources").([]any) {
						for _, v := range at(rule, "verbs").([]any) {
							key := g.(string) + "/" + r.(string)
							granted[key] = append(granted[key], v.(string))
						}
					}
				}
			}
		default:
			t.Errorf("reconciler-rbac.yaml holds a %v", o["kind"])
		}
	}
	return granted
}

func resourceKey(t *testing.T, o object) string {
	t.Helper()
	group, _, versioned := strings.Cut(o["apiVersion"].(string), "/")
	if !versioned {
		group = ""
	}
	key, ok := resourceOf[group+"/"+o["kind"].(string)]
	if !ok {
		t.Fatalf("no rule name known for %v %v", o["apiVersion"], o["kind"])
	}
	return key
}

// made collects every resource the cases make, for roleIsMinimal; pruned, those something deletes:
// the ResourceSet what it no longer renders, a Kustomization with prune what it no longer builds.
var (
	made   = map[string]bool{"fluxcd.controlplane.io/resourcesets": true}
	pruned = map[string]bool{"fluxcd.controlplane.io/resourcesets": true}
)

// verbs the Role must give on a resource Flux applies; delete only where something deletes it.
func verbs(prunes bool) []string {
	v := []string{"create", "get", "list", "patch", "update", "watch"}
	if prunes {
		v = []string{"create", "delete", "get", "list", "patch", "update", "watch"}
	}
	return v
}

func rbacCovers(t *testing.T, r result) {
	t.Helper()
	granted := role(t)
	need := func(o object, prunes bool) {
		key := resourceKey(t, o)
		made[key] = true
		pruned[key] = pruned[key] || prunes
		for _, verb := range verbs(prunes) {
			if !slices.Contains(granted[key], verb) {
				t.Errorf("the reconciler may not %s %s", verb, key)
			}
		}
	}
	for _, o := range r.objects {
		need(o, true)
	}
	for name, objects := range r.built {
		prunes := at(find(r.objects, "Kustomization", name), "spec", "prune") == true
		for _, o := range objects {
			need(o, prunes)
		}
	}
}

// Run after the supported cases, which fill made: a rule for a kind nothing makes is a right too many.
func roleIsMinimal(t *testing.T) {
	for key, got := range role(t) {
		want := verbs(pruned[key])
		switch {
		case slices.Contains(healthOnly, key):
			want = []string{"get", "list", "watch"}
		case !made[key]:
			t.Errorf("a rule for %s, which no case makes", key)
			continue
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: verbs %v, want %v", key, got, want)
		}
	}
}

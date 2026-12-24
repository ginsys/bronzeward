//go:build resourceset

// The published installation example verifies the artifact's signature (ginsys/bronzeward#1611).
// The identity of a keyless signature is the workflow file and ref of the job that signs, so the
// patterns of the example, the specification and the template are held against that file, and the
// release workflow is held to the shape that gives that identity.
package resourceset_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const (
	oidcIssuer = "https://token.actions.githubusercontent.com"
	repository = "https://github.com/ginsys/bronzeward"
	notDryRun  = "${{ !inputs.dry_run }}"
)

type identity struct{ issuer, subject string }

func read(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(repo(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// pageIdentity runs the extractor the release runs before it verifies its own signature.
func pageIdentity(page string) (identity, string, error) {
	cmd := exec.Command("python3", "-I", repo("scripts", "release", "page-identity.py"), page)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return identity{}, stderr.String(), err
	}
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(lines) != 2 {
		return identity{}, stdout.String(), os.ErrInvalid
	}
	return identity{lines[0], lines[1]}, "", nil
}

// yamlBlocks are the contents of a Markdown file's YAML code blocks.
func yamlBlocks(markdown string) []string {
	var out []string
	for _, m := range regexp.MustCompile("(?ms)^```yaml\n(.*?)^```$").FindAllStringSubmatch(markdown, -1) {
		out = append(out, m[1])
	}
	return out
}

// identities are the matchOIDCIdentity entries of a Markdown file's YAML, only where Flux reads
// them: an OCIRepository's spec.verify, or a block that is a verify section alone.
func identities(t *testing.T, markdown string) []identity {
	t.Helper()
	var out []identity
	for _, block := range yamlBlocks(markdown) {
		for _, d := range documents(t, []byte(block)) {
			var verify any
			switch d["kind"] {
			case "OCIRepository":
				verify = at(d, "spec", "verify")
			case nil:
				verify = at(d, "verify")
			}
			list, _ := at(verify, "matchOIDCIdentity").([]any)
			for _, m := range list {
				out = append(out, identity{at(m, "issuer").(string), at(m, "subject").(string)})
			}
		}
	}
	return out
}

func workflow(t *testing.T, name string) object {
	t.Helper()
	var w object
	if err := yaml.Unmarshal([]byte(read(t, ".github", "workflows", name)), &w); err != nil {
		t.Fatal(err)
	}
	return w
}

// jobSteps are the steps of one job of a workflow.
func jobSteps(w object, job string) []object {
	list, _ := at(w, "jobs", job, "steps").([]any)
	var out []object
	for _, s := range list {
		out = append(out, s.(map[string]any))
	}
	return out
}

// publishing names the workflow files that set ARTIFACT_PUBLISH: the files whose run signs, so the
// files a keyless signature's identity can name.
func publishing(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(repo(".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if regexp.MustCompile(`(?m)^\s*ARTIFACT_PUBLISH:`).Match(b) {
			out = append(out, filepath.Base(f))
		}
	}
	return out
}

func TestPageIdentity(t *testing.T) {
	page := repo("docs", "operator", "deployment", "kubernetes.md")
	got, out, err := pageIdentity(page)
	if err != nil {
		t.Fatalf("page-identity.py: %v %s", err, out)
	}
	signer := publishing(t)
	if len(signer) != 1 {
		t.Fatalf("workflow files that publish the artifact: %q, want one", signer)
	}
	subject := repository + "/.github/workflows/" + signer[0] + "@refs/heads/main"

	// Anchored and quoted whole: the release's identity matches, and nothing that only looks like it.
	t.Run("exactly the release", func(t *testing.T) {
		want := identity{"^" + regexp.QuoteMeta(oidcIssuer) + "$", "^" + regexp.QuoteMeta(subject) + "$"}
		if got != want {
			t.Errorf("the page has %q, want %q", got, want)
		}
	})
	t.Run("the extractor reads what YAML reads", func(t *testing.T) {
		if all := identities(t, read(t, "docs", "operator", "deployment", "kubernetes.md")); !reflect.DeepEqual(all, []identity{got}) {
			t.Errorf("the page's YAML has %q, the extractor %q", all, got)
		}
	})
	// An operator copies the page's object: a verify section on its own would leave it unverified.
	t.Run("inside the page's OCIRepository", func(t *testing.T) {
		var found []any
		for _, block := range yamlBlocks(read(t, "docs", "operator", "deployment", "kubernetes.md")) {
			for _, d := range documents(t, []byte(block)) {
				if d["kind"] == "OCIRepository" {
					list, _ := at(d, "spec", "verify", "matchOIDCIdentity").([]any)
					found = append(found, list...)
				}
			}
		}
		if len(found) != 1 || at(found[0], "issuer") != got.issuer || at(found[0], "subject") != got.subject {
			t.Errorf("the page's OCIRepository verifies %v, want %q", found, got)
		}
	})
	t.Run("the specification's two blocks", func(t *testing.T) {
		if all := identities(t, read(t, "docs", "spec", "kubernetes-deployment.md")); !reflect.DeepEqual(all, []identity{got, got}) {
			t.Errorf("the specification has %q, the page %q", all, got)
		}
	})
	t.Run("the template", func(t *testing.T) {
		file, err := filled()
		if err != nil {
			t.Fatal(err)
		}
		objects, err := render(t, file, "bronzeward", nest(minimal()))
		if err != nil {
			t.Fatal(err)
		}
		list, _ := at(find(objects, "OCIRepository", "bronzeward-"+release), "spec", "verify", "matchOIDCIdentity").([]any)
		if len(list) != 1 || at(list[0], "issuer") != got.issuer || at(list[0], "subject") != got.subject {
			t.Errorf("the template renders %v, the page has %q", list, got)
		}
	})
}

func TestPageIdentityRefuses(t *testing.T) {
	block := func(kind, identities string) string {
		return "```yaml\nkind: " + kind + "\nspec:\n  verify:\n    matchOIDCIdentity:\n" + identities + "```\n"
	}
	one := "      - issuer: '^i$'\n        subject: '^s$'\n"
	good := block("OCIRepository", one)
	for name, text := range map[string]string{
		"no block":           "text\n",
		"another kind only":  block("GitRepository", one),
		"two blocks":         good + good,
		"two identities":     block("OCIRepository", one+one),
		"no identity":        block("OCIRepository", ""),
		"an empty issuer":    block("OCIRepository", "      - issuer: ''\n        subject: '^s$'\n"),
		"an empty subject":   block("OCIRepository", "      - issuer: '^i$'\n        subject: ''\n"),
		"an unquoted value":  block("OCIRepository", "      - issuer: ^i$\n        subject: '^s$'\n"),
		"a subject left out": block("OCIRepository", "      - issuer: '^i$'\n"),
	} {
		t.Run(name, func(t *testing.T) {
			page := filepath.Join(t.TempDir(), "page.md")
			if err := os.WriteFile(page, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			got, out, err := pageIdentity(page)
			if err == nil || !strings.Contains(out, "page-identity: ") {
				t.Errorf("want a refusal, got %q %v %s", got, err, out)
			}
		})
	}
	t.Run("the good one is read", func(t *testing.T) {
		page := filepath.Join(t.TempDir(), "page.md")
		if err := os.WriteFile(page, []byte("text\n"+good), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, out, err := pageIdentity(page); err != nil || got != (identity{"^i$", "^s$"}) {
			t.Errorf("%q %v %s", got, err, out)
		}
	})
}

// The signing job is in release.yml itself: a job of a called workflow would sign as that workflow.
func TestArtifactJob(t *testing.T) {
	w := workflow(t, "release.yml")
	if on, _ := w["on"].(map[string]any); len(on) != 1 || on["workflow_dispatch"] == nil {
		t.Errorf("release.yml triggers on %v, want workflow_dispatch only", w["on"])
	}
	if got := publishing(t); !reflect.DeepEqual(got, []string{"release.yml"}) {
		t.Errorf("ARTIFACT_PUBLISH is set in %q, want release.yml only", got)
	}
	if uses := at(w, "jobs", "artifact", "uses"); uses != nil {
		t.Errorf("job artifact calls %v", uses)
	}
	want := map[string]any{"contents": "read", "packages": "write", "id-token": "write"}
	if got := at(w, "jobs", "artifact", "permissions"); !reflect.DeepEqual(got, want) {
		t.Errorf("job artifact has permissions %v, want %v", got, want)
	}
	if got := at(w, "jobs", "artifact", "needs"); !reflect.DeepEqual(got, []any{"release", "sbom", "images"}) {
		t.Errorf("job artifact needs %v", got)
	}
	if got := at(w, "jobs", "publish", "needs"); !reflect.DeepEqual(got, []any{"release", "build", "sbom", "images", "artifact"}) {
		t.Errorf("job publish needs %v", got)
	}
	cond := "${{ !cancelled() && needs.build.result == 'success' && needs.sbom.result == 'success' && needs.images.result == 'success' && needs.artifact.result == 'success' }}"
	if got := at(w, "jobs", "publish", "if"); got != cond {
		t.Errorf("job publish runs if %v, want %s", got, cond)
	}

	var runs, signIns, checkouts int
	for _, s := range jobSteps(w, "artifact") {
		run, _ := s["run"].(string)
		uses, _ := s["uses"].(string)
		switch {
		case strings.HasPrefix(uses, "actions/checkout@"):
			checkouts++
			if at(s, "with", "ref") != "${{ needs.release.outputs.sha }}" {
				t.Errorf("the checkout is of %v, want the released commit", at(s, "with", "ref"))
			}
		case strings.Contains(run, "docker login"):
			signIns++
			if s["if"] != notDryRun {
				t.Errorf("the registry sign-in runs if %v, want %s", s["if"], notDryRun)
			}
		case strings.Contains(run, "scripts/release/artifact.sh"):
			runs++
			if got := at(s, "env", "ARTIFACT_PUBLISH"); got != "${{ !inputs.dry_run && '1' || '' }}" {
				t.Errorf("ARTIFACT_PUBLISH is %v", got)
			}
			if s["if"] != nil {
				t.Errorf("the artifact step runs if %v, want always", s["if"])
			}
		}
	}
	if runs != 1 || signIns != 1 || checkouts != 1 {
		t.Errorf("job artifact has %d artifact.sh steps, %d sign-ins and %d checkouts, want one of each", runs, signIns, checkouts)
	}
}

// The dry run on a pull request rehearses the same script with no grant that could publish.
func TestArtifactDryRun(t *testing.T) {
	w := workflow(t, "release-dry-run.yml")
	want := map[string]any{"contents": "read", "packages": "read"}
	if got := at(w, "jobs", "artifact", "permissions"); !reflect.DeepEqual(got, want) {
		t.Errorf("the dry run's artifact job has permissions %v, want %v", got, want)
	}
	// A job that never runs rehearses nothing: skipped only when there is no tag to rehearse with.
	if got := at(w, "jobs", "artifact", "if"); got != "${{ needs.release.outputs.tag != '' }}" {
		t.Errorf("the dry run's artifact job runs if %v", got)
	}
	var runs int
	for _, s := range jobSteps(w, "artifact") {
		// The script with no argument is the rehearsal; `lookup` alone would push and sign nothing.
		if run, _ := s["run"].(string); strings.TrimSpace(run) == "scripts/release/artifact.sh" {
			runs++
			if s["if"] != nil {
				t.Errorf("the rehearsal runs if %v, want always", s["if"])
			}
		}
	}
	if runs != 1 {
		t.Errorf("the dry run rehearses scripts/release/artifact.sh %d times, want once", runs)
	}
	paths, _ := at(w, "on", "pull_request", "paths").([]any)
	for _, p := range []string{"deploy/**", "packaging/**", "scripts/release/**", "mise.toml", ".github/workflows/release.yml"} {
		found := false
		for _, q := range paths {
			found = found || q == p
		}
		if !found {
			t.Errorf("the dry run does not run on a change to %s", p)
		}
	}
}

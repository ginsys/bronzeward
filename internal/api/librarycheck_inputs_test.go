package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// refusedInputs is one machine's configuration of each kind that a v1.15.0 library refuses and a
// v1.14 library accepted (experiments/talos-115-release/inputs), with the two controls, and one that
// sets a key twice, which a v1.14 node merges otherwise (compilation.md §10.2). Each value is what
// the check's line for that machine holds; empty, the machine passes.
var refusedInputs = map[string][]string{
	"control-clean":                     nil,
	"control-volume-readonly-ro":        nil,
	"tight-apiserver-token-webhook-arg": {`"rule":"invalid"`},
	"tight-authorizer-kubeconfigfile":   {`"rule":"invalid"`},
	"tight-authorizer-name":             {`"rule":"invalid"`},
	"tight-authorizer-no-connection":    {`"rule":"invalid"`},
	"tight-bgp-holdtime":                {`"rule":"invalid"`},
	"tight-container-depends-twice":     {`"rule":"invalid"`, "ContainerConfig/side"},
	"tight-container-volume-readonly":   {`"rule":"invalid"`, "ContainerConfig: "},
	"tight-container-volume-undeclared": {`"rule":"invalid"`, "ContainerConfig: "},
	"tight-kubelet-reserved-root":       {`"rule":"invalid"`, "KubeletConfig or machine.kubelet: "},
	"tight-service-mount-nested":        {`"rule":"invalid"`},
	"tight-service-mount-relative":      {`"rule":"invalid"`},
	"tight-service-name":                {`"rule":"invalid"`},
	"tight-volume-name-twice":           {`"rule":"rejected"`},
	"tight-volume-percentage-nan":       {`"rule":`},
	"a key set twice":                   {`"rule":"contract-merge"`, "ContainerConfig web at "},
}

// The check before the update names every configuration the new library refuses, each with its
// machine and rule, and no control. The inputs that do not load are named, never skipped.
func TestCheckLibraryNamesTheRefusedInputs(t *testing.T) {
	b := newBuildEnv(t)
	machines := map[string]string{}
	i := 0
	for name := range refusedInputs {
		var text string
		if name == "a key set twice" {
			web := "apiVersion: v1alpha1\nkind: ContainerConfig\nname: web\nimage: docker.io/library/nginx:1.27\nargs: [--%s]\n"
			text = fmt.Sprintf(web, "a") + "---\n" + fmt.Sprintf(web, "b")
		} else {
			raw, err := os.ReadFile(filepath.Join("..", "..", "experiments", "talos-115-release", "inputs", name+".yaml"))
			if err != nil {
				t.Fatal(err)
			}
			text = string(raw)
		}
		i++
		c := machineCall(b.human("h-importer"), fmt.Sprintf("k-machine-library-%04d", i), b.cluster,
			fmt.Sprintf("1c6b7d2f-3e4a-4f60-9b0c-%012d", i))
		c.body = strings.Replace(c.body, `"container"`, `"metal"`, 1) // the kubelet rule is not asked of a container
		m := decode[machineBody](t, b.do(b.api, c), http.StatusCreated).ID
		machines[name] = m
		b.importBase(m, generatedConfig(t, "1.37.1"))
		fragment := fmt.Sprintf("input-%d", i)
		if name == "tight-volume-percentage-nan" {
			// Ingestion cannot save it with this library: a row an older library saved.
			b.fragmentOf(fragment, "site", sanitizedSource{document: text, embedded: []byte("[]")})
		} else {
			b.fragment(fragment, "site", text)
		}
		mustExec(t, b.db, `INSERT INTO draft_source_entry (draft, cluster, kind, machine, assignment_revision, base)
			VALUES ($1, $2, 'assignment', $3, $4, NULL)`, b.draft, b.cluster, m, b.assignmentRevision(m, "site", fragment))
	}
	n, out := b.checkLibrary()
	t.Log(out)
	refused := len(refusedInputs) - 2
	if n != (LibraryCheck{Checked: len(refusedInputs) + 1, Refused: refused, Noted: 1}) {
		t.Fatalf("%+v, want %d refused:\n%s", n, refused, out)
	}
	for name, want := range refusedInputs {
		if want == nil {
			if strings.Contains(out, "machine "+machines[name]) {
				t.Errorf("%s: the control is named:\n%s", name, out)
			}
			continue
		}
		lineWith(t, out, append([]string{"refused: ", "machine " + machines[name]}, want...)...)
	}
}

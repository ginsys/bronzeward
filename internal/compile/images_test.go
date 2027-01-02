package compile_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
)

// sharedAliases anchors n mappings, each holding the one before it twice.
func sharedAliases(n int) string {
	text := "x:\n- &p0 {a: null}\n"
	for i := 1; i <= n; i++ {
		text += "- &p" + strconv.Itoa(i) + " {a: *p" + strconv.Itoa(i-1) + ", b: *p" + strconv.Itoa(i-1) + "}\n"
	}
	return text
}

// A configuration names an image in the v1alpha1 document or in the component's own document; a
// component that a worker does not run, or that the configuration switches off, needs no name.
func TestImageNaming(t *testing.T) {
	docs := func(d ...string) string { return strings.Join(d, "---\n") }
	doc := func(kind, rest string) string { return "apiVersion: v1alpha1\nkind: " + kind + "\n" + rest }
	const kubelet, api, cm, sched, proxy = "kubelet", "API server", "controller manager", "scheduler", "proxy"
	all := []string{kubelet, api, cm, sched, proxy}
	oldNamed := `machine:
  type: controlplane
  kubelet: {image: "r/kubelet:v1.37.1"}
cluster:
  apiServer: {image: "r/api:v1.37.1"}
  controllerManager: {image: "r/cm:v1.37.1"}
  scheduler: {image: "r/sched:v1.37.1"}
  proxy: {image: "r/proxy:v1.37.1"}
`
	const cp, worker = "machine: {type: controlplane}\n", "machine: {type: worker}\n"
	newNamed := docs(cp,
		doc("KubeletConfig", "image: r/kubelet:v1.37.1\n"),
		doc("KubeAPIServerConfig", "image: r/api:v1.37.1\n"),
		doc("KubeControllerManagerConfig", "image: r/cm:v1.37.1\n"),
		doc("KubeSchedulerConfig", "image: r/sched:v1.37.1\n"),
		doc("KubeProxyConfig", "image: r/proxy:v1.37.1\n"))
	for _, c := range []struct {
		name, text     string
		named, unnamed []string
	}{
		{"old form, all named", oldNamed, all, nil},
		{"new documents, all named", newNamed, all, nil},
		{"control plane naming nothing", cp, nil, all},
		{"a quoted << is a key, not a merge key", "machine: {type: worker, kubelet: {\"<<\": {image: r}}}\n", nil, []string{kubelet}},
		{"an alias is read", "x: &k {image: r}\nmachine: {type: worker, kubelet: *k}\n", []string{kubelet}, nil},
		{"aliases that share mappings are not walked once per use", sharedAliases(60) + "machine: {type: worker, kubelet: *p60}\n",
			nil, []string{kubelet}},
		{"a collection is no image name", "machine: {type: worker, kubelet: {image: {}}}\n", nil, []string{kubelet}},
		{"a list is no image name", "machine: {type: worker, kubelet: {image: [r]}}\n", nil, []string{kubelet}},
		{"an empty image is no name", "machine: {type: controlplane, kubelet: {image: \"\"}}\n", nil, all},
		{"worker naming nothing", worker, nil, []string{kubelet}},
		{"worker naming its kubelet", docs(worker, doc("KubeletConfig", "image: r/kubelet:v1.37.1\n")), []string{kubelet}, nil},
		{"init is a control plane", "machine: {type: init}\n", nil, all},
		{"join is a worker", "machine: {type: join}\n", nil, []string{kubelet}},
		{"two keys redacted to one", "machine:\n  type: worker\n  nodeAnnotations:\n    <redacted:value>: a\n    <redacted:value>: b\n" +
			"  kubelet: {image: \"r/kubelet:v1.37.1\"}\n", []string{kubelet}, nil},
		{"a hidden switch counts as on", "machine: {type: controlplane}\ncluster:\n  proxy: {disabled: <redacted:bao/off>}\n",
			nil, all},
		{"old form, switched off", "machine:\n  type: controlplane\n  controlPlane:\n    controllerManager: {disabled: true}\n    scheduler: {disabled: true}\ncluster:\n  proxy: {disabled: true}\n",
			nil, []string{kubelet, api}},
		{"new documents, switched off", docs(cp,
			doc("KubeControllerManagerConfig", "enabled: false\n"),
			doc("KubeSchedulerConfig", "enabled: false\n"),
			doc("KubeProxyConfig", "enabled: false\n")), nil, []string{kubelet, api}},
		{"switched on in words", docs(cp, doc("KubeProxyConfig", "enabled: true\n")), nil, all},
		{"switched off, naming all the same", docs(cp, doc("KubeProxyConfig", "enabled: false\nimage: r/proxy:v1.37.1\n")),
			nil, []string{kubelet, api, cm, sched}},
		{"the API server has no switch", docs(cp, doc("KubeAPIServerConfig", "enabled: false\n")), nil, all},
		{"a hidden value is a name", "machine:\n  type: controlplane\n  kubelet: {image: <redacted:registry/pass>}\n",
			[]string{kubelet}, []string{api, cm, sched, proxy}},
		{"a hidden section shows no name", "machine: {type: controlplane}\ncluster: <redacted:x>\n", nil, all},
		{"no text", "", nil, all},
		{"a null image names none", "machine:\n  type: controlplane\n  kubelet: {image: ~}\ncluster:\n  apiServer: {image: null}\n  controllerManager: {image: }\n", nil, all},
		{"a null switch switches nothing off", docs(cp,
			doc("KubeControllerManagerConfig", "enabled: null\n"),
			doc("KubeSchedulerConfig", "enabled:\n"),
			doc("KubeProxyConfig", "enabled: ~\n")), nil, all},
	} {
		t.Run(c.name, func(t *testing.T) {
			n, err := compile.ImageNaming(c.text)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(n.Named, c.named) || !slices.Equal(n.Unnamed, c.unnamed) {
				t.Fatalf("named %v unnamed %v; want %v and %v", n.Named, n.Unnamed, c.named, c.unnamed)
			}
		})
	}
	// Ingest refuses a mapping that refers to itself, and reading a stored one must end all the same. A
	// merge key is not read, as the reader of places refuses one.
	for _, text := range []string{"a: [\n", "machine: {kubelet: &k {a: *k}}\n", "machine: {kubelet: &k {<<: *k}}\n",
		"machine: {type: worker, kubelet: {<<: {image: r}}}\n", "machine: {type: worker, kubelet: {!!merge a: {image: r}}}\n",
		"apiVersion: v1alpha1\n<<: {kind: KubeletConfig, image: r}\n"} {
		if _, err := compile.ImageNaming(text); err == nil {
			t.Errorf("unreadable text %q names nothing and says nothing", text)
		}
	}
}

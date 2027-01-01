package compile

import (
	"bytes"
	"errors"
	"io"

	"go.yaml.in/yaml/v3"
)

// Naming is which Kubernetes images of the components a machine runs its configuration names, and
// which it leaves to the default of the machine's Talos (compilation.md §10.2). It holds component
// names only, never an image.
type Naming struct{ Named, Unnamed []string }

// component is where a configuration says one component's image, in the v1alpha1 document (the one
// without a kind) and in the component's own document, and how each switches the component off.
type component struct {
	name, kind string
	image, off []string // in v1alpha1; no off, no way to switch it off
}

var components = []component{
	{name: "kubelet", kind: "KubeletConfig", image: []string{"machine", "kubelet", "image"}},
	{name: "API server", kind: "KubeAPIServerConfig", image: []string{"cluster", "apiServer", "image"}},
	{name: "controller manager", kind: "KubeControllerManagerConfig", image: []string{"cluster", "controllerManager", "image"},
		off: []string{"machine", "controlPlane", "controllerManager", "disabled"}},
	{name: "scheduler", kind: "KubeSchedulerConfig", image: []string{"cluster", "scheduler", "image"},
		off: []string{"machine", "controlPlane", "scheduler", "disabled"}},
	{name: "proxy", kind: "KubeProxyConfig", image: []string{"cluster", "proxy", "image"},
		off: []string{"cluster", "proxy", "disabled"}},
}

// ImageNaming reads a configuration text, which publication and apply take redacted. A worker runs
// the kubelet alone; a role that does not read counts as a control plane. A value redaction hid is a
// name; a section it hid shows none, and a switch it hid counts as on.
// It walks the nodes, not a decoded map: redaction can turn two keys anywhere in the text into one.
func ImageNaming(text string) (Naming, error) {
	var v1alpha1 *yaml.Node
	own := map[string]*yaml.Node{}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// The error of the decoder quotes the text.
			return Naming{}, errors.New("compile: the configuration does not read")
		}
		if len(doc.Content) == 0 {
			continue
		}
		if kind := scalarMember(doc.Content[0], "kind"); kind != "" {
			own[kind] = doc.Content[0]
		} else if v1alpha1 == nil {
			v1alpha1 = doc.Content[0]
		}
	}
	role := at(v1alpha1, "machine", "type")
	worker := role != nil && (role.Value == "worker" || role.Value == "join") // Talos's old word for a worker
	var n Naming
	for i, c := range components {
		if worker && i > 0 {
			break
		}
		// KubeletConfig and KubeAPIServerConfig hold no enabled key that Talos reads.
		if c.off != nil && (says(at(v1alpha1, c.off...), true) || says(at(own[c.kind], "enabled"), false)) {
			continue
		}
		set := func(v *yaml.Node) bool { return v != nil && (v.Kind != yaml.ScalarNode || v.Value != "") }
		if set(at(v1alpha1, c.image...)) || set(at(own[c.kind], "image")) {
			n.Named = append(n.Named, c.name)
		} else {
			n.Unnamed = append(n.Unnamed, c.name)
		}
	}
	return n, nil
}

// at is the node at path in a document, nil where it says nothing.
func at(n *yaml.Node, path ...string) *yaml.Node {
	for _, key := range path {
		if n == nil {
			return nil
		}
		n = memberOf(n, key)
	}
	return n
}

// says reports whether n is the boolean want.
func says(n *yaml.Node, want bool) bool {
	var v bool
	return n != nil && n.Decode(&v) == nil && v == want
}

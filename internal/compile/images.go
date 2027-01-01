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

// ImageNaming reads a configuration text, composed or redacted. A worker runs the kubelet alone; a
// role that does not read counts as a control plane. A value redaction hid is a name; a section it
// hid shows none.
func ImageNaming(text string) (Naming, error) {
	var v1alpha1 map[string]any
	own := map[string]map[string]any{}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	for {
		var doc map[string]any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// The error of the decoder quotes the text.
			return Naming{}, errors.New("compile: the configuration does not read")
		}
		if kind, ok := doc["kind"].(string); ok {
			own[kind] = doc
		} else if v1alpha1 == nil {
			v1alpha1 = doc
		}
	}
	worker := at(v1alpha1, "machine", "type") == "worker"
	var n Naming
	for i, c := range components {
		if worker && i > 0 {
			break
		}
		// KubeletConfig and KubeAPIServerConfig hold no enabled key that Talos reads.
		if c.off != nil && (at(v1alpha1, c.off...) == true || at(own[c.kind], "enabled") == false) {
			continue
		}
		set := func(v any) bool { return v != nil && v != "" }
		if set(at(v1alpha1, c.image...)) || set(at(own[c.kind], "image")) {
			n.Named = append(n.Named, c.name)
		} else {
			n.Unnamed = append(n.Unnamed, c.name)
		}
	}
	return n, nil
}

// ImageNaming is ImageNaming of the composed configuration.
func (c Compiled) ImageNaming() (Naming, error) {
	if c.m.s == nil {
		return Naming{}, errors.New("compile: no compiled configuration")
	}
	return ImageNaming(string(c.m.bytes()))
}

// at is the value at path in a decoded document, nil where there is none.
func at(doc map[string]any, path ...string) any {
	var v any = doc
	for _, key := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[key]
	}
	return v
}

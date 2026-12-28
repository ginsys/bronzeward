package compile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/configpatcher"
	configcontainer "github.com/siderolabs/talos/pkg/machinery/config/container"
	"github.com/siderolabs/talos/pkg/machinery/config/types/block"
	"github.com/siderolabs/talos/pkg/machinery/config/types/container"
	"github.com/siderolabs/talos/pkg/machinery/config/types/storage"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/contract"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// A library a minor above a cluster's Talos contract also combines some keys of two layers otherwise
// than a node of the contract does (compilation.md §10.2). Where the composition would differ, it is
// refused: the node's way is not copied here.

// RuleMerge refuses a key set more than once, by layers or by documents of one, which a node of the
// cluster's contract merges otherwise than the library.
const RuleMerge Rule = "contract-merge"

// mergeContract is the one contract whose nodes merge a key otherwise than a newer library: v1.14,
// where a container's entrypoint and args are appended and a volume's byte size wins over a later
// percentage. Measured in experiments/talos-115-release (evidence/merge-pairs.txt).
const mergeContract = "v1.14"

// mergedKeys are the keys, as paths in their document, that such a node merges otherwise.
var mergedKeys = []string{"entrypoint", "args", "provisioning/maxSize"}

type mergeKey struct{ kind, name, key string }

// setting is one layer's value of one of those keys, as far as the two ways of merging tell it
// apart: keeps if the contract's node still has it under a later layer's value, replaces if the
// library puts it in place of an earlier one while such a node does not.
type setting struct {
	layer           int
	keeps, replaces bool
}

// conflict is a key the composition's layers set with another result for the node.
type conflict struct {
	kind, name string
	at         ingest.Path
	layers     []int // every layer that sets it, 0 the base
}

// mergeRefusal refuses a composition of real, whose output is composed, that a node of contract c
// would have merged otherwise: nothing while the library is of the contract's own minor.
func mergeRefusal(c string, sources []Source, real []ingest.Resolved, composed []byte) error {
	found, err := nodeConflicts(c, real, composed)
	if err != nil || len(found) == 0 {
		return err
	}
	return mergeError(c, found, sources, newRedactor(sources))
}

// nodeConflicts is conflicts for a node of contract c, and none where the library merges as that node
// does. Publication and the equivalence check (§6.2) both ask it.
func nodeConflicts(c string, real []ingest.Resolved, composed []byte) ([]conflict, error) {
	if c != mergeContract {
		return nil, nil
	}
	version, err := LibraryVersion()
	if err != nil || !contract.Newer(version, c) {
		return nil, err
	}
	return conflicts(real, composed)
}

// mergeSettings is what d sets of the merged keys.
func mergeSettings(d config.Document) map[mergeKey]setting {
	var name string
	if n, ok := d.(config.NamedDocument); ok {
		name = n.Name()
	}
	out := map[mergeKey]setting{}
	list := func(key string, v []string) {
		if v != nil {
			out[mergeKey{d.Kind(), name, key}] = setting{keeps: len(v) > 0, replaces: true}
		}
	}
	size := func(v block.Size) {
		if v.ByteSize != nil || v.PercentageSize != nil {
			out[mergeKey{d.Kind(), name, "provisioning/maxSize"}] = setting{keeps: v.ByteSize != nil, replaces: v.PercentageSize != nil}
		}
	}
	switch d := d.(type) {
	case *container.ContainerConfigV1Alpha1:
		list("entrypoint", d.ContainerEntrypoint)
		list("args", d.ContainerArgs)
	case *block.VolumeConfigV1Alpha1:
		size(d.ProvisioningSpec.ProvisioningMaxSize)
	case *block.UserVolumeConfigV1Alpha1:
		size(d.ProvisioningSpec.ProvisioningMaxSize)
	case *block.RawVolumeConfigV1Alpha1:
		size(d.ProvisioningSpec.ProvisioningMaxSize)
	case *block.SwapVolumeConfigV1Alpha1:
		size(d.ProvisioningSpec.ProvisioningMaxSize)
	case *storage.LVMLogicalVolumeConfigV1Alpha1:
		size(d.Provisioning.ProvisioningMaxSize)
	}
	return out
}

// oneDocument is a strategic merge patch of one document of a fragment.
type oneDocument struct{ d config.Document }

func (p oneDocument) Documents() []config.Document { return []config.Document{p.d} }
func (p oneDocument) Bytes() ([]byte, error) {
	return nil, errors.New("compile: one document of a patch is not encoded")
}

// documentID tells two documents apart as the library's strategic merge does.
func documentID(d config.Document) string {
	id := d.APIVersion() + "/" + d.Kind()
	if n, ok := d.(config.NamedDocument); ok {
		id += "/" + n.Name()
	}
	return id
}

// conflicts lists, in the composed stream's order, the keys real's layers set with another result
// for the node than for the library. It merges document by document, with the library's own
// function, so that what a layer deletes no later layer merges with. Each document is merged only
// with the earlier ones of its identity: halfway through a layer the documents together need not
// hold as one configuration.
func conflicts(real []ingest.Resolved, composed []byte) ([]conflict, error) {
	cfg, err := real[0].Input().Config()
	if err != nil {
		return nil, fidelity()
	}
	history := map[mergeKey][]setting{}
	record := func(layer int, d config.Document) {
		for k, s := range mergeSettings(d) {
			s.layer = layer
			history[k] = append(history[k], s)
		}
	}
	merging := map[string]config.Document{}
	for _, d := range cfg.Documents() {
		merging[documentID(d)] = d
		record(0, d)
	}
	for i, r := range real[1:] {
		p, err := r.Patch()
		if err != nil {
			return nil, fidelity()
		}
		merged, ok := p.(configpatcher.StrategicMergePatch)
		if !ok {
			return nil, fidelity()
		}
		for _, d := range merged.Documents() {
			id := documentID(d)
			_, deletes := d.(configloader.Selector)
			var earlier []config.Document
			if e, ok := merging[id]; ok {
				earlier = []config.Document{e}
			} else if deletes {
				continue // the library passes over a delete of a document that is not there
			}
			one, err := configcontainer.New(earlier...)
			if err != nil {
				return nil, fidelity()
			}
			merged, err := configpatcher.StrategicMerge(one, oneDocument{d})
			if err != nil {
				return nil, fidelity()
			}
			left := map[mergeKey]setting{}
			delete(merging, id)
			for _, kept := range merged.Documents() {
				merging[id] = kept
				maps.Copy(left, mergeSettings(kept))
			}
			if !deletes {
				record(i+1, d)
				continue
			}
			var name string
			if n, ok := d.(config.NamedDocument); ok {
				name = n.Name()
			}
			for _, key := range mergedKeys {
				k := mergeKey{d.Kind(), name, key}
				if _, still := left[k]; !still {
					delete(history, k)
				}
			}
		}
	}
	dec := yaml.NewDecoder(bytes.NewReader(composed))
	var out []conflict
	for i := 0; ; i++ {
		var d struct{ Kind, Name string }
		if err := dec.Decode(&d); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil && d.Kind != "" {
			return nil, fidelity()
		}
		for _, key := range mergedKeys {
			h := history[mergeKey{d.Kind, d.Name, key}]
			if len(h) < 2 || !h[len(h)-1].replaces || !slices.ContainsFunc(h[:len(h)-1], func(s setting) bool { return s.keeps }) {
				continue
			}
			c := conflict{kind: d.Kind, name: d.Name, at: ingest.Path{Doc: i, Pointer: strings.Split(key, "/")}}
			for _, s := range h {
				c.layers = append(c.layers, s.layer)
			}
			out = append(out, c)
		}
	}
}

// mergeError is the refusal of found for contract c: each named by its document, its path and the
// layers that set it, never a value. A name that holds or spells a resolved value is left out, as
// decodeError leaves a kind out (§8.3).
func mergeError(c string, found []conflict, sources []Source, red redactor) *Error {
	last := found[0].layers[len(found[0].layers)-1]
	e := &Error{Rule: RuleMerge, Input: inputName(last)}
	var said []string
	for _, f := range found {
		path := red.path(f.at.String())
		e.Paths = append(e.Paths, path)
		var layers []string
		// A layer with two documents of one identity is in the history twice, and is named once.
		each := slices.Compact(slices.Clone(f.layers))
		for _, i := range each {
			layers = append(layers, layerName(i, sources, red))
		}
		how := "is set by %s: set it in one layer"
		if len(each) == 1 {
			how = "is set more than once by %s: set it once"
		}
		said = append(said, fmt.Sprintf("%s %s at %s "+how, f.kind, saidName(f.name, red), path, strings.Join(layers, ", ")))
	}
	e.say(fmt.Sprintf("a Talos %s node merges a key of this configuration differently", c), said, red)
	return e
}

// saidName is a name as a refusal gives it: left out where it holds or spells a resolved value (§8.3).
func saidName(n string, red redactor) string {
	if red.opaque || red.renders(n) {
		return redactedToken
	}
	return n
}

// SaidName is n, a name of in's composition, as a refusal of in gives it beside its message (§8.3).
func SaidName(in Input, n string) string {
	return saidName(n, newRedactor(append([]Source{in.Base}, in.Fragments...)))
}

// layerName names a layer of a composition in a refusal.
func layerName(i int, sources []Source, red redactor) string {
	switch {
	case i == 0:
		return "the import base"
	case sources[i].Name == "":
		return inputName(i)
	}
	return saidName(sources[i].Name, red)
}

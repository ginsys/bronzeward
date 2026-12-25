package talos

import (
	"regexp"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
)

// The two ways a Talos node names the document it refuses, as recorded on v1.14.9
// (experiments/talos-115-release/evidence/refusal-shapes.txt), whitespace collapsed. Both are
// anchored at the start: before the kind stand only the library's own words, while anything later
// can quote a value of the configuration, shaped like another list line or not, and is never read.
// Both are read only as a whole prefix, up to its delimiter. A name is the configuration's own and
// can hold anything: where a space stands before the first delimiter, the document is left unnamed.
var (
	// invalidShape is the validation's multi-error; its first entry is prefixed `<Kind>: ` or
	// `<Kind>/<name>: `, the main document's `v1alpha1.Config: `.
	invalidShape = regexp.MustCompile(`^\d+ errors? occurred: \* (?:(v1alpha1\.Config): |([A-Za-z0-9]{1,64})(?:/[^ ]*)?: )`)
	// undecodableShape is the decoder's error, `<apiVersion>/<kind>/<name> (line N): `; the main
	// document has neither apiVersion nor name and reads as `/v1alpha1/`. The decoder writes all three
	// unescaped, so a path with one slash more than these says nothing about its kind.
	undecodableShape = regexp.MustCompile(`^error decoding document (?:(/v1alpha1/)|v1alpha1/([A-Za-z0-9]{1,64})/[^ /]*) \(line \d+\): `)
	// pathEnd is the decoder's delimiter after a path. A supplied apiVersion, kind or name can hold one
	// too, but the decoder's own still follows: a message with two says nothing about its kind.
	pathEnd = regexp.MustCompile(` \(line \d+\): `)
)

// mainDocument is what a rejection of the v1alpha1 configuration says: its kind alone tells a person
// little.
const mainDocument = "the main document (v1alpha1.Config)"

// refusedDocument names the document that msg refuses: empty unless msg has one of the two shapes
// and the kind in it is one this build registers. A kind it does not register is left unnamed,
// whatever the node knows of it.
func refusedDocument(msg string) string {
	var kind string
	if m := invalidShape.FindStringSubmatch(msg); m != nil {
		if m[1] != "" {
			return mainDocument
		}
		kind = m[2]
	} else if m := undecodableShape.FindStringSubmatch(msg); m != nil && len(pathEnd.FindAllString(msg, 2)) == 1 {
		if m[1] != "" {
			return mainDocument
		}
		kind = m[2]
	}
	if kind == "" || !registered(kind) {
		return ""
	}
	return "the " + kind + " document"
}

// registered asks the build's decoder for an empty document of kind: the registry itself is internal
// to the machinery module. kind holds letters and digits alone, so it is one YAML word.
func registered(kind string) bool {
	_, err := configloader.NewFromBytes([]byte("apiVersion: v1alpha1\nkind: "+kind+"\n"), configloader.WithNoValidation())
	return err == nil
}

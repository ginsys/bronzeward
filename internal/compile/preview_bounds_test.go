package compile

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// The bounds of a stored text are not those of a finished one, which is as large as its texts are
// together (compilation.md §2.3): with and without an alias in an embedded document.
func TestPreviewLargerThanAStoredText(t *testing.T) {
	wide := func(prefix string) Part {
		var b strings.Builder
		b.WriteString("machine:\n  sysctls:\n")
		for i := range 60 {
			fmt.Fprintf(&b, "    %s.%d: %s\n", prefix, i, strings.Repeat("x", 6000))
		}
		return Part{Text: sanitized(t, b.String(), nil)}
	}
	for _, manifest := range []string{"a: x\n", "a: &a x\n        b: *a\n"} {
		inline := Part{Text: sanitized(t, "cluster:\n  inlineManifests:\n    - name: m\n      contents: |\n        "+manifest, nil,
			ingest.Embedded{Path: "doc[0]/cluster/inlineManifests/0/contents", Format: "yaml"})}
		var p Preview
		out, err := p.Compose([]Part{{Text: sanitized(t, string(generatedBase(t)), nil)}, inline, wide("one"), wide("two")})
		if err != nil {
			t.Fatalf("%q: %v", manifest, err)
		}
		if n := len(out.Text.Documents()); n <= ingest.MaxDocument {
			t.Fatalf("the finished text is %d bytes", n)
		}
	}
}

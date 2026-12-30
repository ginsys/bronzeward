package places

import (
	"bytes"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/ingest"
	"go.yaml.in/yaml/v3"
)

// TestPathsOfManyKeys: the paths come document by document, within a document in the order of the text,
// each once. The limit is far above what one walk over each document takes.
func TestPathsOfManyKeys(t *testing.T) {
	const docs, keys, limit = 2000, 4000, 4 * time.Second
	s, _ := body(t, strings.Repeat("machine:\n  env:\n    $patch: delete\n---\n", docs)+
		numbered("machine:\n  env:\n", "    k%05d: v\n", keys))
	var asked []Key
	var want []string
	for i := range docs {
		want = append(want, fmt.Sprintf("doc[%d]/machine/env", i))
	}
	for i := range keys {
		asked = append(asked, Key{Pointer: fmt.Sprintf("/machine/env/k%05d", i)})
		want = append(want, fmt.Sprintf("doc[%d]/machine/env/k%05d", docs, i))
	}
	slices.Reverse(asked) // the order of the text counts, not theirs
	start := time.Now()
	got := Paths(s, asked...)
	took := time.Since(start)
	t.Log(took.Round(10 * time.Millisecond))
	if !slices.Equal(got, want) {
		t.Errorf("%d paths, want %d", len(got), len(want))
	}
	if took > limit {
		t.Errorf("listed in %v, want %v at most", took, limit)
	}
}

// pathsBefore is Paths as it was for one key, looking it up in each document by itself: the reference of
// TestPathsAsBefore.
func pathsBefore(s ingest.Sanitized, k Key) []string {
	var out []string
	d := yaml.NewDecoder(bytes.NewReader(s.Documents()))
	for n := 0; ; n++ {
		var doc yaml.Node
		if d.Decode(&doc) != nil {
			return out
		}
		if len(doc.Content) == 1 && doc.Content[0].Kind == yaml.MappingNode && len(doc.Content[0].Content) > 0 &&
			documentID(doc.Content[0]) == k.Document {
			if at, ok := standsAtBefore(doc.Content[0], k.Pointer); ok {
				out = append(out, fmt.Sprintf("doc[%d]%s", n, at))
			}
		}
	}
}

func standsAtBefore(top *yaml.Node, pointer string) (at string, ok bool) {
	n := top
	for _, part := range strings.Split(pointer, "/")[1:] {
		var next *yaml.Node
		for i := 0; n.Kind == yaml.MappingNode && i+1 < len(n.Content); i += 2 {
			if escape.Replace(deref(n.Content[i]).Value) == part {
				next = deref(n.Content[i+1])
			}
		}
		if next == nil {
			return at, n.Kind == yaml.ScalarNode || field(n, "$patch") == "delete"
		}
		n, at = next, at+"/"+part
	}
	return at, n.ShortTag() != "!!null"
}

// TestPathsAsBefore: over random texts, and keys of them and of other texts, the paths are those of each
// key by itself, each once.
func TestPathsAsBefore(t *testing.T) {
	r := rand.New(rand.NewSource(1774))
	found := 0
	for i := range 4000 {
		x, y := keyedText(r, kinds[i%len(kinds)]), keyedText(r, kinds[i%len(kinds)])
		s, _ := body(t, x)
		other, _ := body(t, y)
		var asked []Key
		for _, b := range []ingest.Sanitized{s, other} {
			own, err := keys(Text{Body: b}, breaks{nullCounts: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range own {
				asked = append(asked, k, Key{Document: k.Document, Pointer: k.Pointer + "/a"})
				for up := range k.blocks() {
					asked = append(asked, up)
				}
			}
		}
		var want []string
		for _, k := range asked {
			want = append(want, pathsBefore(s, k)...)
		}
		slices.Sort(want)
		want = slices.Compact(want)
		got := Paths(s, asked...)
		if !slices.Equal(slices.Sorted(slices.Values(got)), want) {
			t.Fatalf("keys %v of\n%s\nnow %v\nwas %v", asked, x, got, want)
		}
		found += len(got)
	}
	if found < 10000 {
		t.Errorf("%d paths over all texts: the texts no longer try the lookup", found)
	}
}

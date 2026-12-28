package places

import (
	"slices"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// TestKeys: a null and a value have the same key, and what cannot be read as settings has none.
func TestKeys(t *testing.T) {
	const labels = "kind: KubeNodeConfig\nlabels: "
	for text, want := range map[string][]Key{
		labels + "{b: x, a: null}\n":                   {{"KubeNodeConfig", "/labels/a"}, {"KubeNodeConfig", "/labels/b"}},
		labels + "{a: y}\n---\n" + labels + "{a: z}\n": {{"KubeNodeConfig", "/labels/a"}},
		labels + "null\n":                              {{"KubeNodeConfig", "/labels"}},
		labels + "{}\n":                                {{"KubeNodeConfig", "/labels"}},
		labels + "{$patch: replace, a: y}\n":           nil,
		"apiVersion: a\n" + labels + "{a: y}\n---\napiVersion: b\n" + labels + "{a: y}\n": nil,
	} {
		body, err := ingest.Stored(text, ingest.Declarations{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := Keys(Text{Body: body})
		if want == nil && err == nil || want != nil && (err != nil || !slices.Equal(got, want)) {
			t.Errorf("%s: %v, %v, want %v", text, got, err, want)
		}
	}
}

// TestShown: a configuration whose aliases go round is read too, and nothing inside an alias is a key.
func TestShown(t *testing.T) {
	shown := Shown([]byte("machine: &m\n  a: 1\n  b: *m\n---\nkind: X\nname: y\nc: {d: null}\n"))
	var got []string
	for k := range shown {
		got = append(got, k.Document+k.Pointer)
	}
	slices.Sort(got)
	if want := []string{"", "/machine", "/machine/a", "/machine/b", "X/y", "X/y/c", "X/y/c/d", "X/y/kind", "X/y/name"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if Shown([]byte("a: [")) != nil {
		t.Error("a text that does not parse shows keys")
	}
}

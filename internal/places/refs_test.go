package places_test

import (
	"reflect"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/provider"
)

// persistence-api.md §3.7 "Secrets": where a stored text holds a reference, in a list and under an
// alias too.
func TestReferences(t *testing.T) {
	declare := func(names ...string) ingest.Declarations {
		d := ingest.Declarations{References: map[string]ingest.Reference{}}
		for _, name := range names {
			d.References[name] = ingest.Reference{Kind: provider.KindString, Version: 1}
		}
		return d
	}
	embedded := declare("one")
	embedded.Embedded = []ingest.Embedded{{Path: "doc[0]/holder", Format: "yaml"}}
	for name, tc := range map[string]struct {
		text string
		decl ingest.Declarations
		want []places.Key
	}{
		"a list, an alias and a second document": {
			"machine:\n  env:\n    A: &a !bwref one\n    B: *a\n    C: plain\n  list:\n    - !bwref two\n" +
				"---\napiVersion: v1alpha1\nkind: ExtensionServiceConfig\nname: a/b\nenvironment: !bwref three\n", declare("one", "two", "three"),
			[]places.Key{{Pointer: "/machine/env/A"}, {Pointer: "/machine/env/B"}, {Pointer: "/machine/list/0"},
				{Document: "ExtensionServiceConfig/a/b", Pointer: "/environment"}}},
		"an alias of an embedded document": {"holder: &h |\n  k: !bwref one\nother: *h\n", embedded,
			[]places.Key{{Pointer: "/holder"}, {Pointer: "/other"}}},
		"a list of merged blocks": {"a: &a {K: !bwref one}\nb: &b {L: !bwref two}\nenv:\n  <<: [*a, *b]\n", declare("one", "two"),
			[]places.Key{{Pointer: "/a/K"}, {Pointer: "/b/L"}, {Pointer: "/env/K"}, {Pointer: "/env/L"}}},
		"a merge of a merge": {"a: &a {K: !bwref one}\nb: &b {<<: *a}\nenv: {<<: *b}\n", declare("one"),
			[]places.Key{{Pointer: "/a/K"}, {Pointer: "/b/K"}, {Pointer: "/env/K"}}},
		"a tag written other ways": {"%TAG !x! !bw\n---\na: !bwref 'one'\nb: !bwref \"two\"\nc: !<!bwref> three\n" +
			"d: !x!ref four\ne: !%62wref five\nf: !bwref >-\n  six\n", declare("one", "two", "three", "four", "five", "six"),
			[]places.Key{{Pointer: "/a"}, {Pointer: "/b"}, {Pointer: "/c"}, {Pointer: "/d"}, {Pointer: "/e"}, {Pointer: "/f"}}},
		"another way in an embedded document": {"holder: |\n  k: !%62wref one\n", embedded,
			[]places.Key{{Pointer: "/holder"}}},
		"look-alikes": {"a: bwref\nb: !!str bwref\nc: !!binary YndyZWYgYQ==\nd: {<<: [{e: f}]}\ng: |\n  h: bwref\n",
			ingest.Declarations{}, nil},
	} {
		body, err := ingest.Stored(tc.text, tc.decl)
		if err != nil {
			t.Fatal(name, err)
		}
		got, err := places.References(body)
		if err != nil {
			t.Fatal(name, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v; want %v", name, got, tc.want)
		}
	}
}

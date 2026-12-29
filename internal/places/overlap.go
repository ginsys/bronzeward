package places

import (
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Overlap is a setting that more than one text speaks of. Texts are their positions, in order.
type Overlap struct {
	Key   Key
	Texts []int
}

// Overlaps are the settings that two of the texts both speak of, the places of the texts aside: the
// rule of a library profile (persistence-api.md §3.1.3). Two texts speak of a setting where each says
// something at its key, or one says a value, a list or a delete at a block the other says something
// inside. An empty block says nothing of what is inside it, and the empty v1alpha1 document, which is
// all a version document holds, is no setting.
//
// It reads each text as Decide does and compares no values: it sorts the keys once and looks inside a
// key only where a text says a value, a list or a delete there, never at the blocks above a setting.
// unreadable are the texts that cannot be read alone, or that hold one document twice; else the two
// that name one document in two versions. Where it names a text, over is nil.
func Overlaps(texts []Text) (over []Overlap, unreadable []int) {
	type said struct {
		text  int
		empty bool // an empty block
	}
	held := map[Key][]said{}
	var heads []head
	for i, t := range texts {
		r, err := read(i, t, breaks{})
		if err != nil || len(r.twice) > 0 {
			unreadable = append(unreadable, i)
			continue
		}
		heads = append(heads, r.heads...)
		for _, s := range r.sides {
			empty := s.Node.Kind == yaml.MappingNode && !s.absent
			if empty && s.Key == (Key{}) {
				continue
			}
			held[s.Key] = append(held[s.Key], said{text: i, empty: empty})
		}
	}
	if unreadable != nil {
		return nil, unreadable
	}
	if err := oneName(heads); err != nil {
		v := err.(*VersionError) // oneName returns no other
		return nil, []int{v.first, v.second}
	}

	keys := slices.SortedFunc(maps.Keys(held), Key.compare)
	for i, k := range keys {
		met := map[int]bool{}
		meet := func(a, b int) {
			if a != b {
				met[a], met[b] = true, true
			}
		}
		here := held[k]
		var outer []int // the texts that say a value, a list or a delete at k
		for _, s := range here {
			meet(here[0].text, s.text)
			if !s.empty {
				outer = append(outer, s.text)
			}
		}
		if outer != nil {
			// The keys that begin with k's pointer follow k: those that go on with a byte before a slash,
			// then those inside k.
			for _, in := range keys[i+1:] {
				rest, begins := strings.CutPrefix(in.Pointer, k.Pointer)
				if in.Document != k.Document || !begins || rest[0] > '/' {
					break
				}
				if rest[0] != '/' {
					continue
				}
				for _, s := range held[in] {
					for _, o := range outer {
						meet(o, s.text)
					}
				}
			}
		}
		if len(met) > 0 {
			over = append(over, Overlap{Key: k, Texts: slices.Sorted(maps.Keys(met))})
		}
	}
	return over, nil
}

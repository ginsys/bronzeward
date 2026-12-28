package places

import (
	"maps"
	"slices"
)

// Take is r with what other says at k: the setting k, what is inside it and the values it is inside of.
// Where other says nothing there, the setting is left out. A refusal of r at such a key is lifted. It is
// for a setting that the rules do not decide, or decide otherwise than wanted; Beats and Same are other's.
func (r Result) Take(k Key, other Result) Result {
	out := Result{texts: slices.Concat(r.texts, other.texts), heads: slices.Concat(r.heads, other.heads), embedded: maps.Clone(r.embedded)}
	maps.Copy(out.embedded, other.embedded)
	for _, s := range r.Settings {
		if !k.meets(s.Key) {
			out.Settings = append(out.Settings, s)
		}
	}
	for _, f := range r.Refusals {
		if !k.meets(f.Key) {
			out.Refusals = append(out.Refusals, f)
		}
	}
	for _, s := range other.Settings {
		if k.meets(s.Key) {
			s.Winner.Text += len(r.texts)
			for _, sides := range []*[]Side{&s.Beats, &s.Same} {
				*sides = slices.Clone(*sides)
				for i := range *sides {
					(*sides)[i].Text += len(r.texts)
				}
			}
			out.Settings = append(out.Settings, s)
		}
	}
	slices.SortFunc(out.Settings, func(a, b Setting) int { return a.Key.compare(b.Key) })
	return out
}

// Differ is the keys at which two results do not give the same.
func Differ(a, b Result) []Key {
	said := map[Key]string{}
	for _, s := range a.Settings {
		said[s.Key] = s.Winner.value
	}
	var out []Key
	for _, s := range b.Settings {
		if v, ok := said[s.Key]; !ok || v != s.Winner.value {
			out = append(out, s.Key)
		}
		delete(said, s.Key)
	}
	for k := range said {
		out = append(out, k)
	}
	slices.SortFunc(out, Key.compare)
	return out
}

// Speaks reports whether r says something at k, inside it, or about a block or a value that k is inside of,
// and whether it refuses that. A document that stands twice is no refusal of each setting in it.
func (r Result) Speaks(k Key) (says, refused bool) {
	refused = slices.ContainsFunc(r.Refusals, func(f Refusal) bool { return f.Rule != RuleDocumentTwice && k.meets(f.Key) })
	return refused || slices.ContainsFunc(r.Settings, func(s Setting) bool { return k.meets(s.Key) }), refused
}

func (k Key) meets(o Key) bool { return o == k || o.inside(k) || k.inside(o) }

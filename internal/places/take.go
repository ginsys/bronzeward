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

// Lift is r without the refusals of documents that stand twice in one text. What such a document gives
// twice and differently stays refused, setting by setting.
func (r Result) Lift() Result {
	r.Refusals = slices.DeleteFunc(slices.Clone(r.Refusals), func(f Refusal) bool { return f.Rule == RuleDocumentTwice })
	r.Refusals = append(r.Refusals, r.split...)
	r.Settings = slices.Concat(r.Settings, r.empty)
	r.empty, r.split = nil, nil
	slices.SortFunc(r.Settings, func(a, b Setting) int { return a.Key.compare(b.Key) })
	return r
}

// Gives reports whether everything that whole holds at k is what a text of r gives there too, so that no
// other text is needed for it.
func (r Result) Gives(k Key, whole Result) bool {
	var given []Side
	for _, s := range r.Settings {
		given = append(given, s.Winner)
	}
	for _, f := range r.Refusals {
		given = append(given, f.Sides...)
	}
	return !slices.ContainsFunc(whole.Settings, func(s Setting) bool {
		return k.meets(s.Key) && !slices.ContainsFunc(given, func(g Side) bool { return g.Key == s.Key && g.value == s.Winner.value })
	})
}

// Differ is the keys at which two results do not give the same. Where they do and their documents stand in
// another order, it is the documents that stand elsewhere.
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
	if was, is := a.documents(), b.documents(); len(out) == 0 && len(was) == len(is) {
		for i := range was {
			if was[i] != is[i] {
				out = append(out, Key{Document: is[i]})
			}
		}
	}
	slices.SortFunc(out, Key.compare)
	return out
}

// documents is the documents that hold a setting of r, in the order of the texts.
func (r Result) documents() (out []string) {
	for _, h := range r.heads {
		if !slices.Contains(out, h.document) && slices.ContainsFunc(r.Settings, func(s Setting) bool { return s.Key.Document == h.document }) {
			out = append(out, h.document)
		}
	}
	return out
}

// Speaks reports whether r says something at k, inside it, or about a block or a value that k is inside of,
// and whether it refuses that.
func (r Result) Speaks(k Key) (says, refused bool) {
	refused = slices.ContainsFunc(r.Refusals, func(f Refusal) bool { return k.meets(f.Key) })
	return refused || slices.ContainsFunc(r.Settings, func(s Setting) bool { return k.meets(s.Key) }), refused
}

// Sets reports whether r gives something at k, inside it, or for what k is inside of, and Clears whether it
// only deletes k, or what k is inside of.
func (r Result) Sets(k Key) bool {
	_, refused := r.Speaks(k)
	return refused || slices.ContainsFunc(r.Settings, func(s Setting) bool { return k.meets(s.Key) && !s.Winner.absent })
}

func (r Result) Clears(k Key) bool {
	return !r.Sets(k) && slices.ContainsFunc(r.Settings, func(s Setting) bool { return s.Key == k || k.inside(s.Key) })
}

func (k Key) meets(o Key) bool { return o == k || o.inside(k) || k.inside(o) }

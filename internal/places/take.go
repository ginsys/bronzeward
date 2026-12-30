package places

import (
	"iter"
	"maps"
	"slices"

	"go.yaml.in/yaml/v3"
)

// Take is r with what other says at k: the setting k, what is inside it and the values it is inside of.
// Where other says nothing there, the setting is left out. A refusal of r at such a key is lifted. It is
// for a setting that the rules do not decide, or decide otherwise than wanted; Beats and Same are other's.
func (r Result) Take(k Key, other Result) Result { return r.TakeAll([]Key{k}, other) }

// TakeAll is Take at each of keys, in one pass: a comparison takes as many as a cluster has changes.
func (r Result) TakeAll(keys []Key, other Result) Result {
	takes := make([]Taking, len(keys))
	for i, k := range keys {
		takes[i] = Taking{k, &other}
	}
	out := r.TakeEach(takes)
	if len(keys) == 0 { // other's headers stand all the same: the writer fills a header from them
		out.texts = append(out.texts, other.texts...)
		out.heads = append(out.heads, other.heads...)
		maps.Copy(out.embedded, other.embedded)
	}
	return out
}

// Taking is one Take.
type Taking struct {
	Key  Key
	From *Result
}

// TakeEach is Take after Take, in one pass: the last one that meets a setting decides it. The texts of
// one From stand once, so Sides of the outcome gives what two takes gave from it in the order of the keys.
func (r Result) TakeEach(takes []Taking) Result {
	// For each key, the number of the last take at it and of the last one inside it, counted from 1.
	at, around := map[Key]int{}, map[Key]int{}
	for i, t := range takes {
		at[t.Key] = i + 1
		for b := range t.Key.blocks() {
			around[b] = i + 1
		}
	}
	last := func(k Key) int {
		n := max(at[k], around[k])
		for b := range k.blocks() {
			n = max(n, at[b])
		}
		return n
	}
	out := Result{texts: slices.Clone(r.texts), heads: slices.Clone(r.heads), embedded: maps.Clone(r.embedded)}
	for _, s := range r.Settings {
		if last(s.Key) == 0 {
			out.Settings = append(out.Settings, s)
		}
	}
	for _, f := range r.Refusals {
		if last(f.Key) == 0 {
			out.Refusals = append(out.Refusals, f)
		}
	}
	added := map[*Result]bool{}
	for _, t := range takes {
		from := t.From
		if added[from] {
			continue
		}
		added[from] = true
		offset := len(out.texts)
		out.texts = append(out.texts, from.texts...)
		out.heads = append(out.heads, from.heads...)
		maps.Copy(out.embedded, from.embedded)
		for _, s := range from.Settings {
			if n := last(s.Key); n == 0 || takes[n-1].From != from {
				continue
			}
			s.Winner.Text += offset
			for _, sides := range []*[]Side{&s.Beats, &s.Same} {
				*sides = slices.Clone(*sides)
				for i := range *sides {
					(*sides)[i].Text += offset
				}
			}
			out.Settings = append(out.Settings, s)
		}
	}
	slices.SortFunc(out.Settings, func(a, b Setting) int { return a.Key.compare(b.Key) })
	return out
}

// Only is r with those settings alone and nothing refused.
func (r Result) Only(keys map[Key]bool) Result {
	r.Settings = slices.DeleteFunc(slices.Clone(r.Settings), func(s Setting) bool { return !keys[s.Key] })
	r.Refusals = nil
	return r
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

// Gives is a test of a key: everything that whole holds at it is what a text of r gives there too, so
// that no other text is needed for it.
func (r Result) Gives(whole Result) func(Key) bool {
	type value struct {
		key   Key
		value string
	}
	given := map[value]bool{}
	for _, s := range r.Settings {
		given[value{s.Winner.Key, s.Winner.value}] = true
	}
	for _, f := range r.Refusals {
		for _, g := range f.Sides {
			given[value{g.Key, g.value}] = true
		}
	}
	var other []Key // what whole holds and no text of r gives
	for _, s := range whole.Settings {
		if !given[value{s.Key, s.Winner.value}] {
			other = append(other, s.Key)
		}
	}
	missing := SetOf(slices.Values(other))
	return func(k Key) bool { return !missing.Meets(k) }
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

// Speaks is a test of a key: r says something at it, inside it, or about a block or a value that it is
// inside of, and whether r refuses that.
func (r Result) Speaks() func(Key) (says, refused bool) {
	refusals := Set{map[Key]bool{}, map[Key]bool{}}
	for _, f := range r.Refusals {
		refusals.add(f.Key)
	}
	// covers is the keys whose side speaks of what is inside too: all but an empty block.
	said, covers := Set{map[Key]bool{}, map[Key]bool{}}, map[Key]bool{}
	for _, s := range r.Settings {
		w := s.Winner
		said.add(w.Key)
		covers[w.Key] = covers[w.Key] || w.absent || w.Node.Kind != yaml.MappingNode
	}
	return func(k Key) (says, refused bool) {
		refused = refusals.Meets(k)
		says = refused || said.at[k] || said.around[k]
		for b := range k.blocks() {
			says = says || covers[b]
		}
		return says, refused
	}
}

// Blocks is every key that k is inside of, the nearest first.
func (k Key) Blocks() iter.Seq[Key] { return k.blocks() }

func (k Key) meets(o Key) bool { return o == k || o.inside(k) || k.inside(o) }

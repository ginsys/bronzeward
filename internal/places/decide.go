// Package places decides, for one machine, which text gives each setting (compilation.md §6.4). A
// text stands at a place: all machines, a role, a group or one machine. The order of the texts
// decides nothing. It is pure: it reads sanitized text, opens no key and reads no node.
package places

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// Kind is a kind of place, from the weakest to the strongest.
type Kind int

const (
	Base    Kind = iota // the generated configuration, under every place
	All                 // all machines
	Role                // the control planes, or the workers
	InGroup             // an own group
	One                 // one machine
)

// Place is where a text stands. Name is the role, the group or the machine; "" for Base and All.
type Place struct {
	Kind Kind
	Name string
}

// Machine is the machine that is decided for.
type Machine struct{ Name, Role string }

// Group is an own group and the names of its machines.
type Group struct {
	Name     string
	Machines []string
}

// Text is one fragment at one place. Own is the fragment that belongs to the place itself; any other
// is attached from the library.
type Text struct {
	At   Place
	Own  bool
	Body ingest.Sanitized
	// Keys is the secret behind each reference of Body, by its name: the same name can stand for
	// another secret in another text, so equal names are not equal values.
	Keys map[string]string
}

// Key names a setting: its document (Kind, Kind/name, or "" for the v1alpha1 document) and the RFC
// 6901 pointer in it. The pointer "" is the document itself. A "/" in a kind is written "~1".
type Key struct{ Document, Pointer string }

// inside reports whether k is a setting inside the block or document b.
func (k Key) inside(b Key) bool {
	return k.Document == b.Document && strings.HasPrefix(k.Pointer, b.Pointer+"/")
}

func (k Key) compare(o Key) int {
	return cmp.Or(cmp.Compare(k.Document, o.Document), cmp.Compare(k.Pointer, o.Pointer))
}

// insideOf is the keys of sorted, in the order of compare, that are inside b. They stand together there:
// all that begin with b's pointer and a "/", up to the first that would begin with the byte after it.
func insideOf(sorted []Key, b Key) []Key {
	from, _ := slices.BinarySearchFunc(sorted, Key{b.Document, b.Pointer + "/"}, Key.compare)
	to, _ := slices.BinarySearchFunc(sorted, Key{b.Document, b.Pointer + string('/'+1)}, Key.compare)
	return sorted[from:to]
}

// Side is what one text says: its position in the texts, and the key and the node it says it with. The
// key is not the setting's own where a delete of a whole block or document is meant.
type Side struct {
	Text int
	Key  Key
	Node *yaml.Node

	at     ingest.Path // where the node stands in its text
	value  string      // equal for equal content
	absent bool        // a "$patch: delete"
	hidden bool        // own text at a block around it hides it
}

// Setting is one decided setting. Same holds the texts that say what the winner says, Beats the others.
// Of equally strong texts that say the same, the winner is the one that was given first.
// Where the winner deletes a block and nothing stays inside it, Beats names what it took away, each
// side with its own key.
type Setting struct {
	Key    Key
	Winner Side
	Beats  []Side
	Same   []Side
}

// Rule is why a setting is refused.
type Rule string

const (
	RuleDiffers       Rule = "equally-strong-differ" // two equally strong texts give two values
	RuleListsDiffer   Rule = "lists-differ"          // two places give two lists
	RuleDeletedAndSet Rule = "deleted-and-set"       // of two equally strong texts one deletes, one sets
	RuleValueAndBlock Rule = "value-and-block"       // one text gives a value or a list where another gives a block
	RuleDocumentTwice Rule = "document-twice"        // one text holds two documents of one kind and name
)

// Refusal is a setting that the rules do not decide. Sides are every side of the disagreement, Beside
// the other texts that speak of it. Of a value against a block, that is also what is inside the block.
type Refusal struct {
	Rule   Rule
	Key    Key
	Sides  []Side
	Beside []Side
}

// Result is what the rules give one machine, both lists in the order of the keys.
type Result struct {
	Settings []Setting
	Refusals []Refusal

	texts    []Text
	empty    []Setting             // the documents that a text holds twice with nothing in them
	split    []Refusal             // the documents that a text holds twice, once deleted
	heads    []head                // the documents of the texts that stand, in the order of the texts
	embedded map[*yaml.Node]string // the embedded documents of the texts, with their formats
}

// breaks switches off single rules, for the tests' controls. Production passes the zero value, but for Keys.
type breaks struct{ widestWins, refusalsOff, libraryFirst, deleteUnseen, nullCounts bool }

// Decide applies the rules to the texts that stand at a place of m. It refuses no more than a setting:
// an error is a text that cannot be read as settings, and names it by position.
func Decide(m Machine, groups []Group, texts []Text) (Result, error) {
	return decide(m, groups, texts, breaks{})
}

// VersionError is two versions of one document; Key is where each states its own.
type VersionError struct {
	Key           Key
	first, second int // the texts
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("places: texts %d and %d name one document with another %s", e.first, e.second, e.Key.Pointer[1:])
}

// oneName refuses two versions of one document: a version is no setting, so no rule says which counts.
func oneName(heads []head) error {
	first := map[Key]head{}
	for _, h := range heads {
		for i := 0; i < len(h.names); i += 2 {
			k := Key{Document: h.document, Pointer: h.names[i].Value}
			if o, ok := first[k]; !ok {
				first[k] = head{text: h.text, names: h.names[i : i+2]}
			} else if o.names[1].Value != h.names[i+1].Value {
				return &VersionError{Key: Key{Document: h.document, Pointer: "/" + k.Pointer}, first: o.text, second: h.text}
			}
		}
	}
	return nil
}

func decide(m Machine, groups []Group, texts []Text, brk breaks) (Result, error) {
	res := Result{texts: slices.Clone(texts), embedded: map[*yaml.Node]string{}}
	for i, t := range texts {
		res.texts[i].Keys = maps.Clone(t.Keys) // WriteOut names the secrets of this decision
	}
	held := map[Key][]Side{}
	twice := map[Key]int{} // where in res.Refusals a document that stands twice is
	for i, t := range texts {
		if !stands(t.At, m, groups) {
			continue
		}
		r, err := read(i, t, brk)
		if err != nil {
			return Result{}, err
		}
		if !brk.refusalsOff {
			for _, r := range r.twice {
				if i, ok := twice[r.Key]; ok {
					res.Refusals[i].Sides = append(res.Refusals[i].Sides, r.Sides...)
				} else {
					twice[r.Key] = len(res.Refusals)
					res.Refusals = append(res.Refusals, r)
				}
			}
		}
		res.heads = append(res.heads, r.heads...)
		maps.Copy(res.embedded, r.embedded)
		deleted := map[Key]bool{} // each delete once: what a text's documents delete again is no other side
		for _, s := range r.sides {
			if s.absent {
				if deleted[s.Key] {
					continue
				}
				deleted[s.Key] = true
			}
			held[s.Key] = append(held[s.Key], s)
		}
	}
	if err := oneName(res.heads); err != nil {
		return Result{}, err
	}
	taken := hide(held, texts, brk)
	keys := slices.SortedFunc(maps.Keys(held), Key.compare)
	said := map[Key]spoken{}
	deletes := map[Key][]Side{} // by key, its own
	for _, k := range keys {
		for _, s := range held[k] {
			if s.absent {
				deletes[k] = append(deletes[k], s)
			}
		}
	}
	for _, k := range keys {
		sides := slices.Clone(held[k])
		// A delete of a block or document speaks of everything inside it; the widest first.
		for _, b := range slices.Backward(slices.Collect(k.blocks())) {
			sides = append(sides, deletes[b]...)
		}
		slices.SortStableFunc(sides, func(a, b Side) int { return cmp.Compare(a.Text, b.Text) })
		said[k] = weigh(sides, taken[k], texts, brk)
	}
	for i, r := range res.Refusals { // a document that stands there twice
		if w, ok := said[r.Key]; ok {
			res.Refusals[i].beside(w)
			if s, refused := w.settle(r.Key, brk); refused == nil {
				res.empty = append(res.empty, s)
			} else {
				res.split = append(res.split, *refused)
			}
			delete(said, r.Key)
		}
	}
	if !brk.refusalsOff {
		res.Refusals = append(res.Refusals, blocks(keys, said)...)
	}
	decided := map[Key]Setting{}
	for _, k := range keys {
		w, ok := said[k]
		if !ok {
			continue
		}
		if s, refused := w.settle(k, brk); refused != nil {
			res.Refusals = append(res.Refusals, *refused)
		} else {
			decided[k] = s
		}
	}
	fold(keys, decided)
	for _, k := range keys {
		if s, ok := decided[k]; ok {
			res.Settings = append(res.Settings, s)
		}
	}
	slices.SortStableFunc(res.Refusals, func(a, b Refusal) int { return a.Key.compare(b.Key) })
	return res, nil
}

func stands(at Place, m Machine, groups []Group) bool {
	switch at.Kind {
	case Base, All:
		return true
	case Role:
		return at.Name == m.Role
	case InGroup:
		return slices.ContainsFunc(groups, func(g Group) bool { return g.Name == at.Name && slices.Contains(g.Machines, m.Name) })
	case One:
		return at.Name == m.Name
	}
	return false
}

// hides reports whether a hides b: at one place what is typed there wins over what is attached.
func hides(a, b Text, brk breaks) bool {
	return a.At == b.At && a.Own != b.Own && a.Own != brk.libraryFirst
}

// clash reports whether s is a value or a list where o has a block with a setting in it.
func clash(s, o Side) bool {
	return o.Key.inside(s.Key) && !s.absent && !o.absent && s.Node.Kind != yaml.MappingNode
}

// hide takes out of held each side that clashes with one that hides it, and gives what each key took.
// A side stays, marked, where its text says something else of that setting too: that is refused. The
// sides of each key are in the order of the texts, and one text's are judged together: they speak with one
// key, so one answer holds for all of them.
func hide(held map[Key][]Side, texts []Text, brk breaks) map[Key][]Side {
	taken := map[Key][]Side{}
	// Only a side of a text that another one hides can be taken.
	hidden := make([]bool, len(texts))
	for i, a := range texts {
		hidden[i] = slices.ContainsFunc(texts, func(b Text) bool { return hides(b, a, brk) })
	}
	if !slices.Contains(hidden, true) {
		return taken
	}
	// Where a text that hides others at its place has a value, and one that is no block, and which text
	// deletes at which key.
	type there struct {
		key Key
		at  Place
	}
	type deletion struct {
		key  Key
		text int
	}
	values, scalars, deletes := map[there]bool{}, map[there]bool{}, map[deletion]bool{}
	for k, sides := range held {
		for _, o := range sides {
			switch t := texts[o.Text]; {
			case o.absent:
				deletes[deletion{k, o.Text}] = true
			case t.Own != brk.libraryFirst:
				values[there{k, t.At}] = true
				if o.Node.Kind != yaml.MappingNode {
					scalars[there{k, t.At}] = true
				}
			}
		}
	}
	keys := slices.SortedFunc(maps.Keys(held), Key.compare)
	gone := map[Key][]int{} // the texts that lose a key, taken out once every side is judged
	for _, k := range keys {
		for run := range byText(held[k]) {
			i := run[0].Text
			value := slices.IndexFunc(run, func(s Side) bool { return !s.absent })
			if !hidden[i] || value < 0 {
				continue
			}
			// What takes a value: a value at a block around it, or, where it is no block, what is inside it.
			took := false
			for b := range k.blocks() {
				if scalars[there{b, texts[i].At}] {
					taken[b], took = append(taken[b], run[value]), true
				}
			}
			if v := slices.IndexFunc(run, func(s Side) bool { return !s.absent && s.Node.Kind != yaml.MappingNode }); v >= 0 {
				for _, in := range insideOf(keys, k) {
					if values[there{in, texts[i].At}] {
						taken[in], took = append(taken[in], run[v]), true
					}
				}
			}
			if !took {
				continue
			}
			disputed := twoThings(run)
			for b := range k.blocks() {
				disputed = disputed || deletes[deletion{b, i}]
			}
			if !disputed {
				gone[k] = append(gone[k], i)
				continue
			}
			for j := range run {
				run[j].hidden = run[j].hidden || !run[j].absent // a delete is no value: it stays
			}
		}
	}
	for _, sides := range taken {
		slices.SortStableFunc(sides, func(a, b Side) int { return cmp.Compare(a.Text, b.Text) })
	}
	for k, from := range gone {
		left := slices.DeleteFunc(held[k], func(x Side) bool {
			_, out := slices.BinarySearch(from, x.Text)
			return out
		})
		if held[k] = left; len(left) == 0 {
			delete(held, k)
		}
	}
	return taken
}

// byText is the sides of each text among sides, which are in the order of the texts.
func byText(sides []Side) iter.Seq[[]Side] {
	return func(yield func([]Side) bool) {
		for from := 0; from < len(sides); {
			to := from + 1
			for to < len(sides) && sides[to].Text == sides[from].Text {
				to++
			}
			if !yield(sides[from:to]) {
				return
			}
			from = to
		}
	}
}

// twoThings tells whether the sides of one text at one setting, in documents of one name, say two things:
// a delete and a value, or two values. Each of them then disputes another.
func twoThings(run []Side) bool {
	return slices.ContainsFunc(run, func(s Side) bool {
		return s.absent != run[0].absent || !s.absent && s.value != run[0].value
	})
}

// spoken is what the texts say of one setting.
type spoken struct {
	sides  []Side // all that speak of it, in the order of the texts
	taken  []Side // what a text took away with a setting at another path: only to be shown
	stand  []Side // what sets it, less what own text hides and what a stronger delete takes away
	absent []Side // what deletes it, less what own text hides
	delete Side   // the strongest of absent, Text -1 for none
	top    int    // the strength of the strongest
	rank   func(Side) int
	at     func(Side) Place
}

func weigh(sides, taken []Side, texts []Text, brk breaks) spoken {
	w := spoken{sides: sides, taken: taken, delete: Side{Text: -1}}
	w.at = func(s Side) Place { return texts[s.Text].At }
	w.rank = func(s Side) int {
		if brk.widestWins {
			return -int(texts[s.Text].At.Kind)
		}
		return int(texts[s.Text].At.Kind)
	}
	// At one place what is typed there hides what is attached.
	typed := map[Place]Text{}
	for _, o := range sides {
		if t := texts[o.Text]; t.Own != brk.libraryFirst {
			typed[t.At] = t
		}
	}
	live := slices.DeleteFunc(slices.Clone(sides), func(s Side) bool {
		t, ok := typed[texts[s.Text].At]
		return s.hidden || ok && hides(t, texts[s.Text], brk)
	})
	for i, s := range live {
		if w.top = max(w.top, w.rank(s)); i == 0 {
			w.top = w.rank(s)
		}
		if !s.absent {
			continue
		}
		w.absent = append(w.absent, s)
		if w.delete.Text < 0 || w.rank(s) > w.rank(w.delete) || w.rank(s) == w.rank(w.delete) && len(s.Key.Pointer) < len(w.delete.Key.Pointer) {
			w.delete = s
		}
	}
	// The delete counts before any disagreement among what it takes away.
	w.stand = slices.DeleteFunc(live, func(s Side) bool { return s.absent || w.delete.Text >= 0 && w.rank(s) < w.rank(w.delete) })
	return w
}

// blocks refuses each value and list that stands where a setting inside a block stands too, and takes
// what it refuses out of all.
func blocks(keys []Key, all map[Key]spoken) []Refusal {
	var out []Refusal
	for _, k := range keys {
		r := Refusal{Rule: RuleValueAndBlock, Key: k}
		for _, s := range all[k].stand {
			if s.Node.Kind != yaml.MappingNode {
				r.Sides = append(r.Sides, s)
			}
		}
		values := len(r.Sides)
		if values == 0 {
			continue
		}
		var refused []spoken
		for _, in := range insideOf(keys, k) {
			if w, ok := all[in]; ok && len(w.stand) > 0 { // what is deleted there is no side
				refused = append(refused, w)
				delete(all, in)
				r.Sides = append(r.Sides, w.stand...)
			}
		}
		if len(r.Sides) == values {
			continue
		}
		r.beside(append([]spoken{all[k]}, refused...)...)
		delete(all, k)
		out = append(out, r)
	}
	return out
}

// named tells one side from another: its text and the key it speaks with.
type named struct {
	text int
	key  Key
}

func (s Side) named() named { return named{s.Text, s.Key} }

// namesOf is the sides of sides, to look one up without going through them.
func namesOf(sides []Side) map[named]bool {
	out := make(map[named]bool, len(sides))
	for _, s := range sides {
		out[s.named()] = true
	}
	return out
}

// add appends each of more that have, the names of sides, does not hold, and notes it there.
func add(sides []Side, have map[named]bool, more ...Side) []Side {
	for _, s := range more {
		if !have[s.named()] {
			have[s.named()] = true
			sides = append(sides, s)
		}
	}
	return sides
}

// beside adds what speaks of a refused setting and is no side of the refusal.
func (r *Refusal) beside(ws ...spoken) {
	have := namesOf(r.Sides)
	for _, s := range r.Beside {
		have[s.named()] = true
	}
	for _, w := range ws {
		r.Beside = add(add(r.Beside, have, w.sides...), have, w.taken...)
	}
}

// settle decides one setting between the sides that speak of it.
func (w spoken) settle(k Key, brk breaks) (Setting, *Refusal) {
	var strongest, lists, twice []Side
	for _, s := range w.stand {
		if w.rank(s) == w.top {
			strongest = append(strongest, s)
		}
		if s.Node.Kind == yaml.SequenceNode && w.at(s).Kind != Base {
			lists = append(lists, s)
		}
	}
	for run := range byText(w.sides) { // one text can give it twice, in two documents of one name
		if twoThings(run) {
			twice = append(twice, run...)
		}
	}
	refuse := func(rule Rule, sides []Side) (Setting, *Refusal) {
		r := &Refusal{Rule: rule, Key: k, Sides: sides}
		r.beside(w)
		return Setting{}, r
	}
	switch {
	case brk.refusalsOff:
	case len(w.stand) > 0 && w.delete.Text >= 0 && w.rank(w.delete) == w.top:
		for _, s := range w.absent {
			if w.rank(s) == w.top {
				strongest = append(strongest, s)
			}
		}
		return refuse(RuleDeletedAndSet, strongest)
	case differ(lists) && slices.ContainsFunc(lists, func(s Side) bool { return w.at(s) != w.at(lists[0]) }):
		return refuse(RuleListsDiffer, lists)
	case differ(strongest):
		return refuse(RuleDiffers, strongest)
	case slices.ContainsFunc(twice, func(s Side) bool { return s.absent }):
		return refuse(RuleDeletedAndSet, twice)
	case len(twice) > 0:
		return refuse(RuleDiffers, twice)
	}
	if len(w.stand) == 0 {
		return w.against(k, w.delete), nil
	}
	return w.against(k, strongest[0]), nil
}

func differ(sides []Side) bool {
	return slices.ContainsFunc(sides, func(s Side) bool { return s.value != sides[0].value })
}

// against is the setting k with v as its winner over the other sides.
func (w spoken) against(k Key, v Side) Setting {
	out := Setting{Key: k, Winner: v}
	for _, s := range w.sides {
		switch {
		case s.Text == v.Text && s.Key == v.Key:
		case s.absent && v.absent, s.absent == v.absent && s.value == v.value:
			out.Same = append(out.Same, s)
		default:
			out.Beats = append(out.Beats, s)
		}
	}
	out.Beats = append(out.Beats, w.taken...)
	return out
}

// fold shows a delete of a block or document once where nothing stays inside: its setting takes over
// what is beaten there, and what says the same. Where something stays, each setting inside speaks for
// itself, and the block only for what the delete beat at the block itself.
func fold(keys []Key, decided map[Key]Setting) {
	for _, b := range keys {
		block, ok := decided[b]
		if !ok || !block.Winner.absent {
			continue
		}
		inside, stays := insideOf(keys, b), false
		for _, k := range inside {
			s, ok := decided[k]
			stays = stays || !ok || !s.Winner.absent // not decided is refused: it is still there
		}
		if block.Winner.Key != b || stays { // a wider delete covers it, or something stays
			if len(block.Beats) == 0 && len(inside) > 0 {
				delete(decided, b)
			}
			continue
		}
		beaten, same := namesOf(block.Beats), namesOf(block.Same)
		same[block.Winner.named()] = true
		for _, k := range inside {
			s := decided[k]
			if s.Winner.Key != b {
				continue // a narrower delete, or own over library: what it beats is its own
			}
			block.Beats = add(block.Beats, beaten, s.Beats...)
			block.Same = add(add(block.Same, same, s.Same...), same, s.Winner)
			delete(decided, k)
		}
		decided[b] = block
	}
}

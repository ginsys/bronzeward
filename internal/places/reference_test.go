package places

import (
	"cmp"
	"fmt"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The functions below are the rules as they were before they were made to take less time, comparing each
// setting with every other one. They are the reference of TestDecideAsBefore. When a rule changes on
// purpose, the reference changes with it. What they call is not copied, so read is the same for both: it
// names documents that stand twice in the order of their keys, and gives a delete one value, whatever
// else its mapping holds.

// every keeps each delete that a text states again, as the rules did before they counted it once.
func decideBefore(m Machine, groups []Group, texts []Text, brk breaks, every bool) (Result, error) {
	res := Result{texts: slices.Clone(texts), embedded: map[*yaml.Node]string{}}
	for i, t := range texts {
		res.texts[i].Keys = maps.Clone(t.Keys) // WriteOut names the secrets of this decision
	}
	held := map[Key][]Side{}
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
				if i := slices.IndexFunc(res.Refusals, func(o Refusal) bool { return o.Key == r.Key }); i >= 0 {
					res.Refusals[i].Sides = append(res.Refusals[i].Sides, r.Sides...)
				} else {
					res.Refusals = append(res.Refusals, r)
				}
			}
		}
		res.heads = append(res.heads, r.heads...)
		maps.Copy(res.embedded, r.embedded)
		deleted := map[Key]bool{}
		for _, s := range r.sides {
			if s.absent && !every {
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
	taken := hideBefore(held, texts, brk)
	keys := slices.SortedFunc(maps.Keys(held), Key.compare)
	said := map[Key]spoken{}
	for _, k := range keys {
		sides := slices.Clone(held[k])
		for _, b := range keys { // a delete of a block or document speaks of everything inside it
			if k.inside(b) {
				for _, s := range held[b] {
					if s.absent {
						sides = append(sides, s)
					}
				}
			}
		}
		slices.SortStableFunc(sides, func(a, b Side) int { return cmp.Compare(a.Text, b.Text) })
		said[k] = weighBefore(sides, taken[k], texts, brk)
	}
	for i, r := range res.Refusals { // a document that stands there twice
		if w, ok := said[r.Key]; ok {
			res.Refusals[i].besideBefore(w)
			if s, refused := w.settleBefore(r.Key, brk); refused == nil {
				res.empty = append(res.empty, s)
			} else {
				res.split = append(res.split, *refused)
			}
			delete(said, r.Key)
		}
	}
	if !brk.refusalsOff {
		res.Refusals = append(res.Refusals, blocksBefore(keys, said)...)
	}
	decided := map[Key]Setting{}
	for _, k := range keys {
		w, ok := said[k]
		if !ok {
			continue
		}
		if s, refused := w.settleBefore(k, brk); refused != nil {
			res.Refusals = append(res.Refusals, *refused)
		} else {
			decided[k] = s
		}
	}
	foldBefore(keys, decided)
	for _, k := range keys {
		if s, ok := decided[k]; ok {
			res.Settings = append(res.Settings, s)
		}
	}
	slices.SortStableFunc(res.Refusals, func(a, b Refusal) int { return a.Key.compare(b.Key) })
	return res, nil
}

// hideBefore takes out of held each side that clashes with one that hides it, and gives what each key took.
// A side stays, marked, where its text says something else of that setting too: that is refused.
func hideBefore(held map[Key][]Side, texts []Text, brk breaks) map[Key][]Side {
	taken := map[Key][]Side{}
	all := slices.Concat(slices.Collect(maps.Values(held))...)
	slices.SortStableFunc(all, func(a, b Side) int {
		return cmp.Or(cmp.Compare(a.Text, b.Text), cmp.Compare(a.Key.Pointer, b.Key.Pointer))
	})
	for _, s := range all {
		for _, o := range all {
			if hides(texts[o.Text], texts[s.Text], brk) && (clash(s, o) || clash(o, s)) {
				taken[o.Key] = addBefore(taken[o.Key], s)
				if slices.ContainsFunc(all, func(x Side) bool { return s.disputes(x) }) {
					for i, x := range held[s.Key] {
						held[s.Key][i].hidden = x.hidden || x.Text == s.Text && !x.absent // a delete is no value: it stays
					}
					continue
				}
				held[s.Key] = slices.DeleteFunc(held[s.Key], func(x Side) bool { return x.Text == s.Text })
			}
		}
		if len(held[s.Key]) == 0 {
			delete(held, s.Key)
		}
	}
	return taken
}

// disputes tells whether o is what the same text says of the same setting, in another document of the
// same name, and is something else.
func (s Side) disputes(o Side) bool {
	speaks := o.Key == s.Key || o.absent && s.Key.inside(o.Key) || s.absent && o.Key.inside(s.Key)
	return o.Text == s.Text && speaks && (o.absent != s.absent || !s.absent && o.value != s.value)
}

func weighBefore(sides, taken []Side, texts []Text, brk breaks) spoken {
	w := spoken{sides: sides, taken: taken, delete: Side{Text: -1}}
	w.at = func(s Side) Place { return texts[s.Text].At }
	w.rank = func(s Side) int {
		if brk.widestWins {
			return -int(texts[s.Text].At.Kind)
		}
		return int(texts[s.Text].At.Kind)
	}
	// At one place what is typed there hides what is attached.
	live := slices.DeleteFunc(slices.Clone(sides), func(s Side) bool {
		return s.hidden || slices.ContainsFunc(sides, func(o Side) bool { return hides(texts[o.Text], texts[s.Text], brk) })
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

// blocksBefore refuses each value and list that stands where a setting inside a block stands too, and takes
// what it refuses out of all.
func blocksBefore(keys []Key, all map[Key]spoken) []Refusal {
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
		at := []Key{k}
		for _, in := range keys {
			if w, ok := all[in]; ok && in.inside(k) && len(w.stand) > 0 { // what is deleted there is no side
				at = append(at, in)
				r.Sides = append(r.Sides, w.stand...)
			}
		}
		if len(r.Sides) == values {
			continue
		}
		for _, in := range at {
			r.besideBefore(all[in])
			delete(all, in)
		}
		out = append(out, r)
	}
	return out
}

// besideBefore adds what speaks of a refused setting and is no side of the refusal.
func (r *Refusal) besideBefore(w spoken) {
	for _, s := range slices.Concat(w.sides, w.taken) {
		if !holdsBefore(r.Sides, s) {
			r.Beside = addBefore(r.Beside, s)
		}
	}
}

// addBefore appends each of more that sides does not hold.
func addBefore(sides []Side, more ...Side) []Side {
	for _, s := range more {
		if !holdsBefore(sides, s) {
			sides = append(sides, s)
		}
	}
	return sides
}

func holdsBefore(sides []Side, s Side) bool {
	return slices.ContainsFunc(sides, func(o Side) bool { return o.Text == s.Text && o.Key == s.Key })
}

// settleBefore decides one setting between the sides that speak of it.
func (w spoken) settleBefore(k Key, brk breaks) (Setting, *Refusal) {
	var strongest, lists, twice []Side
	for _, s := range w.stand {
		if w.rank(s) == w.top {
			strongest = append(strongest, s)
		}
		if s.Node.Kind == yaml.SequenceNode && w.at(s).Kind != Base {
			lists = append(lists, s)
		}
	}
	for _, s := range w.sides { // one text can give it twice, in two documents of one name
		if slices.ContainsFunc(w.sides, s.disputes) {
			twice = append(twice, s)
		}
	}
	refuse := func(rule Rule, sides []Side) (Setting, *Refusal) {
		r := &Refusal{Rule: rule, Key: k, Sides: sides}
		r.besideBefore(w)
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

// foldBefore shows a delete of a block or document once where nothing stays inside: its setting takes over
// what is beaten there, and what says the same. Where something stays, each setting inside speaks for
// itself, and the block only for what the delete beat at the block itself.
func foldBefore(keys []Key, decided map[Key]Setting) {
	for _, b := range keys {
		block, ok := decided[b]
		if !ok || !block.Winner.absent {
			continue
		}
		var inside []Key
		stays := false
		for _, k := range keys {
			if k.inside(b) {
				s, ok := decided[k]
				stays = stays || !ok || !s.Winner.absent // not decided is refused: it is still there
				inside = append(inside, k)
			}
		}
		if block.Winner.Key != b || stays { // a wider delete covers it, or something stays
			if len(block.Beats) == 0 && len(inside) > 0 {
				delete(decided, b)
			}
			continue
		}
		for _, k := range inside {
			s := decided[k]
			if s.Winner.Key != b {
				continue // a narrower delete, or own over library: what it beats is its own
			}
			block.Beats = addBefore(block.Beats, s.Beats...)
			for _, o := range append(s.Same, s.Winner) {
				if !holdsBefore([]Side{block.Winner}, o) {
					block.Same = addBefore(block.Same, o)
				}
			}
			delete(decided, k)
		}
		decided[b] = block
	}
}

// eachDeleteOnce is r with a text's delete of one key once in each list of sides, the first of them.
func eachDeleteOnce(r Result) Result {
	once := func(sides []Side) []Side {
		have := map[named]bool{}
		return slices.DeleteFunc(slices.Clone(sides), func(s Side) bool {
			if !s.absent {
				return false
			}
			again := have[s.named()]
			have[s.named()] = true
			return again
		})
	}
	r.Settings, r.empty = slices.Clone(r.Settings), slices.Clone(r.empty)
	for _, settings := range [][]Setting{r.Settings, r.empty} {
		for i := range settings {
			settings[i].Beats, settings[i].Same = once(settings[i].Beats), once(settings[i].Same)
		}
	}
	r.Refusals, r.split = slices.Clone(r.Refusals), slices.Clone(r.split)
	for _, refusals := range [][]Refusal{r.Refusals, r.split} {
		for i := range refusals {
			refusals[i].Sides, refusals[i].Beside = once(refusals[i].Sides), once(refusals[i].Beside)
		}
	}
	return r
}

// keyedBlock is a value, or a block whose keys sort between a block and what is inside it (in the order of
// bytes: "a", then "a-b", then "a.b", then "a/…"), one of them empty.
func keyedBlock(r *rand.Rand, depth int, keys, leaves []string) string {
	if depth > 0 && r.Intn(5) < 3 {
		var parts []string
		for _, k := range keys {
			if r.Intn(3) == 0 {
				parts = append(parts, k+": "+keyedBlock(r, depth-1, keys, leaves))
			}
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return leaves[r.Intn(len(leaves))]
}

// kindred weighs the texts of one run towards one kind of refusal; without it some kinds are rare.
type kindred struct {
	keys, leaves []string
	depth, docs  int // docs: one more document in one of docs cases, none where 0
	places       int // how many of the places the texts stand at: the fewer, the more are equally strong
}

var kinds = []kindred{
	{[]string{"a", "a-b", "a.b", `""`, "b", "a/b"}, []string{"v", "w", "[v]", "[w]", "{}", "null", gone, gone}, 3, 3, 4},
	{nil, []string{"[v]", "[w]"}, 0, 0, 4},
	{nil, []string{"v", "w"}, 0, 0, 2},
	{[]string{"a", "b"}, []string{"v", "w", "{}", gone}, 2, 2, 2}, // one name many times in a text
}

func keyedText(r *rand.Rand, k kindred) string {
	doc := func() string {
		name := []string{"A", "B"}[r.Intn(2)]
		if k.docs > 0 {
			switch r.Intn(12) {
			case 0:
				return "kind: " + name + "\n$patch: delete\n"
			case 1:
				return "kind: " + name + "\nx: null\n"
			}
		}
		return "kind: " + name + "\nx: " + keyedBlock(r, k.depth, k.keys, k.leaves) + "\n"
	}
	docs := []string{doc()}
	for k.docs > 0 && r.Intn(k.docs) == 0 {
		docs = append(docs, doc())
	}
	return strings.Join(docs, "---\n")
}

// withMembers reports whether a delete among the sides of r holds more in its mapping than the delete.
func withMembers(r Result) bool {
	more := func(s Side) bool { return s.absent && len(deref(s.Node).Content) > 2 }
	return slices.ContainsFunc(r.Settings, func(s Setting) bool {
		return more(s.Winner) || slices.ContainsFunc(s.Same, more) || slices.ContainsFunc(s.Beats, more)
	}) || slices.ContainsFunc(r.Refusals, func(f Refusal) bool {
		return slices.ContainsFunc(f.Sides, more) || slices.ContainsFunc(f.Beside, more)
	})
}

// TestDecideAsBefore runs random texts through the rules and through the reference: the whole results are
// equal, settings, refusals, sides and their order, also lifted and with a control of breaks, and Gives and
// Differ answer as they do with no other member beside a delete. The texts hold deeper blocks, the keys
// "a", "a-b", "a.b", "a/b" and the empty one, own text beside library text at one place, a document twice
// in a text, deletes at several depths, some with other members, and lists.
func TestDecideAsBefore(t *testing.T) {
	r := rand.New(rand.NewSource(1774))
	at := []Place{{Kind: Base}, {Kind: All}, {Kind: Role, Name: "controlplane"}, {Kind: One, Name: "m"}}
	m := Machine{Name: "m", Role: "controlplane"}
	const runs, floor = 20000, 1000
	met := map[Rule]int{}
	stated := 0  // runs in which a text states a delete again
	members := 0 // runs in which a delete holds other members
	var last, lastEvery Result
	for i := range runs {
		texts := make([]Text, 1+r.Intn(5))
		bare := make([]Text, len(texts)) // texts with no other member beside a delete
		var given []string
		for n := range texts {
			x := keyedText(r, kinds[i%len(kinds)])
			plain := x
			for {
				more := strings.Replace(x, gone, fmt.Sprintf("{$patch: delete, y: %d}", r.Intn(2)), 1)
				if more == x || r.Intn(2) == 0 {
					break
				}
				x = more
			}
			texts[n] = Text{At: at[r.Intn(kinds[i%len(kinds)].places)], Own: r.Intn(2) == 0}
			texts[n].Body, _ = body(t, x)
			bare[n] = texts[n]
			bare[n].Body, _ = body(t, plain)
			given = append(given, fmt.Sprintf("%v own=%v:\n%s", texts[n].At, texts[n].Own, x))
		}
		brk := breaks{}
		if i%10 == 9 {
			brk = []breaks{{widestWins: true}, {refusalsOff: true}, {libraryFirst: true}, {deleteUnseen: true}, {nullCounts: true}}[r.Intn(5)]
		}
		same := func(what string, got, want any) {
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s differs\n%s\nbrk %+v\nnow  %+v\nwas  %+v", what, strings.Join(given, "---- text\n"), brk, got, want)
			}
		}
		now, err := decide(m, nil, texts, brk)
		was, wasErr := decideBefore(m, nil, texts, brk, false)
		same("the error", fmt.Sprint(err), fmt.Sprint(wasErr))
		same("the result", now, was)
		same("the result lifted", now.Lift(), was.Lift())
		every, _ := decideBefore(m, nil, texts, brk, true)
		same("the result but for a delete stated again", now, eachDeleteOnce(every))
		if !reflect.DeepEqual(now, every) {
			stated++
		}
		if withMembers(now) {
			members++
		}
		same("what differs from another result", Differ(now, last), Differ(every, lastEvery))
		last, lastEvery = now, every
		without, _ := decide(m, nil, bare, brk)
		same("what differs with the other members gone", len(Differ(now, without)), 0)
		for _, s := range without.Settings {
			same("what is given with the other members gone", now.Gives(without)(s.Key), without.Gives(without)(s.Key))
		}
		for _, f := range now.Refusals {
			met[f.Rule]++
		}
	}
	t.Log(runs, "runs, refusals", met, "with a delete stated again", stated, "with other members", members)
	if stated < floor/10 || members < floor/10 {
		t.Errorf("%d runs state a delete again and %d hold one with other members, want %d at least of each", stated, members, floor/10)
	}
	for _, rule := range []Rule{RuleDiffers, RuleListsDiffer, RuleDeletedAndSet, RuleValueAndBlock, RuleDocumentTwice} {
		if met[rule] < floor {
			t.Errorf("%d refusals %s, want %d at least: the texts no longer try that rule", met[rule], rule, floor)
		}
	}
}

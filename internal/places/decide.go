// Package places decides, for one machine, which text gives each setting (compilation.md §6.4). A
// text stands at a place: all machines, a role, a group or one machine. The order of the texts
// decides nothing. It is pure: it reads sanitized text, opens no key and reads no node.
package places

import (
	"cmp"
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
// 6901 pointer in it. The pointer "" is the document itself.
type Key struct{ Document, Pointer string }

// inside reports whether k is a setting inside the block or document b.
func (k Key) inside(b Key) bool {
	return k.Document == b.Document && strings.HasPrefix(k.Pointer, b.Pointer+"/")
}

// Side is what one text says: its position in the texts, and the key and the node it says it with. The
// key is not the setting's own where a delete of a whole block or document is meant.
type Side struct {
	Text int
	Key  Key
	Node *yaml.Node

	value  string // equal for equal content
	absent bool   // a "$patch: delete"
}

// Setting is one decided setting. Same holds the texts that say what the winner says, Beats the others.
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

// Refusal is a setting that the rules do not decide, with every side of the disagreement.
type Refusal struct {
	Rule  Rule
	Key   Key
	Sides []Side
}

// Result is what the rules give one machine, in the order of the keys.
type Result struct {
	Settings []Setting
	Refusals []Refusal
}

// breaks switches off single rules, for the tests' controls. Production passes the zero value.
type breaks struct{ widestWins, refusalsOff, libraryFirst, deleteUnseen, nullCounts bool }

// Decide applies the rules to the texts that stand at a place of m. It refuses no more than a setting:
// an error is a text that cannot be read as settings, and names it by position.
func Decide(m Machine, groups []Group, texts []Text) (Result, error) {
	return decide(m, groups, texts, breaks{})
}

func decide(m Machine, groups []Group, texts []Text, brk breaks) (Result, error) {
	var res Result
	held := map[Key][]Side{}
	for i, t := range texts {
		if !stands(t.At, m, groups) {
			continue
		}
		sides, twice, err := read(i, t, brk)
		if err != nil {
			return Result{}, err
		}
		if !brk.refusalsOff {
			res.Refusals = append(res.Refusals, twice...)
		}
		for _, s := range sides {
			held[s.Key] = append(held[s.Key], s)
		}
	}
	taken := hide(held, texts, brk)
	keys := slices.SortedFunc(maps.Keys(held), func(a, b Key) int {
		return cmp.Or(cmp.Compare(a.Document, b.Document), cmp.Compare(a.Pointer, b.Pointer))
	})
	decided := map[Key]Setting{}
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
		s, refused := settle(k, sides, texts, brk)
		if refused != nil {
			res.Refusals = append(res.Refusals, *refused)
			continue
		}
		s.Beats = append(s.Beats, taken[k]...)
		decided[k] = s
	}
	if !brk.refusalsOff {
		res.Refusals = append(res.Refusals, clashes(keys, decided)...)
	}
	fold(keys, decided)
	for _, k := range keys {
		if s, ok := decided[k]; ok {
			res.Settings = append(res.Settings, s)
		}
	}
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
func hide(held map[Key][]Side, texts []Text, brk breaks) map[Key][]Side {
	taken := map[Key][]Side{}
	all := slices.Concat(slices.Collect(maps.Values(held))...)
	slices.SortStableFunc(all, func(a, b Side) int {
		return cmp.Or(cmp.Compare(a.Text, b.Text), cmp.Compare(a.Key.Pointer, b.Key.Pointer))
	})
	for _, s := range all {
		for _, o := range all {
			if hides(texts[o.Text], texts[s.Text], brk) && (clash(s, o) || clash(o, s)) {
				taken[o.Key] = append(taken[o.Key], s)
				held[s.Key] = slices.DeleteFunc(held[s.Key], func(x Side) bool { return x.Text == s.Text })
			}
		}
		if len(held[s.Key]) == 0 {
			delete(held, s.Key)
		}
	}
	return taken
}

// clashes refuses the values and lists that won where settings inside a block won too.
func clashes(keys []Key, decided map[Key]Setting) []Refusal {
	var out []Refusal
	for _, k := range keys {
		s, ok := decided[k]
		if !ok {
			continue
		}
		r := Refusal{Rule: RuleValueAndBlock, Key: k, Sides: []Side{s.Winner}}
		for _, in := range keys {
			if o, ok := decided[in]; ok && clash(s.Winner, o.Winner) {
				r.Sides = append(r.Sides, o.Winner)
				delete(decided, in)
			}
		}
		if len(r.Sides) > 1 {
			delete(decided, k)
			out = append(out, r)
		}
	}
	return out
}

// settle decides one setting between the sides that speak of it, given in the order of the texts.
func settle(k Key, sides []Side, texts []Text, brk breaks) (Setting, *Refusal) {
	rank := func(s Side) int {
		if brk.widestWins {
			return -int(texts[s.Text].At.Kind)
		}
		return int(texts[s.Text].At.Kind)
	}
	// At one place what is typed there hides what is attached.
	live := slices.DeleteFunc(slices.Clone(sides), func(s Side) bool {
		return slices.ContainsFunc(sides, func(o Side) bool { return hides(texts[o.Text], texts[s.Text], brk) })
	})
	// The strongest delete takes away what is weaker, before any disagreement there counts.
	top, del := rank(live[0]), Side{Text: -1}
	for _, s := range live {
		top = max(top, rank(s))
		if s.absent && (del.Text < 0 || rank(s) > rank(del) || rank(s) == rank(del) && len(s.Key.Pointer) < len(del.Key.Pointer)) {
			del = s
		}
	}
	values := slices.DeleteFunc(slices.Clone(live), func(s Side) bool { return s.absent || del.Text >= 0 && rank(s) < rank(del) })
	if len(values) == 0 {
		return against(k, del, sides), nil
	}
	list := slices.ContainsFunc(values, func(s Side) bool { return s.Node.Kind == yaml.SequenceNode })
	contend := slices.DeleteFunc(slices.Clone(values), func(s Side) bool {
		// Two places may not differ in a list, but the generated base's gives way.
		return rank(s) != top && (!list || texts[s.Text].At.Kind == Base)
	})
	if !brk.refusalsOff {
		if del.Text >= 0 && rank(del) == top {
			at := slices.DeleteFunc(slices.Clone(live), func(s Side) bool { return rank(s) != top })
			return Setting{}, &Refusal{Rule: RuleDeletedAndSet, Key: k, Sides: at}
		}
		if slices.ContainsFunc(contend, func(s Side) bool { return s.value != contend[0].value }) {
			rule := RuleDiffers
			if list {
				rule = RuleListsDiffer
			}
			return Setting{}, &Refusal{Rule: rule, Key: k, Sides: contend}
		}
	}
	return against(k, contend[slices.IndexFunc(contend, func(s Side) bool { return rank(s) == top })], sides), nil
}

// against is the setting k with w as its winner over the other sides.
func against(k Key, w Side, sides []Side) Setting {
	out := Setting{Key: k, Winner: w}
	for _, s := range sides {
		switch {
		case s.Text == w.Text && s.Key == w.Key:
		case s.absent && w.absent, s.absent == w.absent && s.value == w.value:
			out.Same = append(out.Same, s)
		default:
			out.Beats = append(out.Beats, s)
		}
	}
	return out
}

// fold shows a delete of a block or document once where nothing stays inside: its setting takes over
// what it beat there. Where something stays, each setting inside speaks for itself,
// and the block only for what the delete beat at the block itself, as an empty one.
func fold(keys []Key, decided map[Key]Setting) {
	for _, b := range keys {
		block, ok := decided[b]
		if !ok || !block.Winner.absent {
			continue
		}
		if block.Winner.Key != b { // a wider delete covers it
			if len(block.Beats) == 0 {
				delete(decided, b)
			}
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
		if stays {
			if len(block.Beats) == 0 {
				delete(decided, b)
			}
			continue
		}
		for _, k := range inside {
			if s := decided[k]; s.Winner.Text == block.Winner.Text && s.Winner.Key == b {
				block.Beats = append(block.Beats, s.Beats...)
				delete(decided, k)
			}
		}
		decided[b] = block
	}
}

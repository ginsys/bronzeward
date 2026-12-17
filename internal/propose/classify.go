// Package propose finds the settings the machines of a cluster repeat and the fragments that would
// carry them (compilation.md §6.3). It is pure: it reads the stored text of import bases and nothing
// else, opens no key and reads no node.
package propose

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// The layers a proposal's fragment is written in, and the default names.
const (
	LayerCluster = "cluster"
	LayerRole    = "role"

	ClusterName = "shared-settings"

	// MaxFragmentBytes is the most an ordinary fragment entry's request body holds (client contracts §8.1).
	MaxFragmentBytes = 1 << 20
)

// Why a group has no proposal, besides none-covered, which the projection decides.
const (
	WhyOneMachine    = "one-machine"
	WhyNothingCommon = "nothing-common"
	WhyTooLarge      = "too-large"
)

// bodyBytes is the size of the ordinary request body that writes the fragment: JSON, so the document is
// escaped as a string.
func bodyBytes(layer, document string) int {
	b, _ := json.Marshal(struct {
		Layer    string   `json:"layer"`
		Document string   `json:"document"`
		Marks    []string `json:"marks"`
	}{layer, document, []string{}})
	return len(b)
}

// Machine is one included machine: its root, as stored, and the role its import bases record.
type Machine struct {
	ID, Name, Role string
	Base           ingest.Sanitized
}

// Group is the machines one fragment would serve. Role is "" for the cluster's group.
type Group struct {
	Name, Layer, Role string
	Machines          []string // identifiers, by machine name
}

// Plan is a group and its fragment: Why is "" where the group has one.
type Plan struct {
	Group
	Why      string
	Fragment ingest.Sanitized
	// Moves is, for each machine of the group, the paths in its own stream of the leaves its thinned base
	// loses.
	Moves map[string][]string
}

type class int

const (
	own class = iota
	common
	roleCommon
	fixed
)

// Classify classes every leaf of every machine and makes the group of all machines and one group for
// each role, each with the fragment of the leaves it would carry. A machine whose base cannot be read as
// leaves is returned in failed and is in no group. The order of the machines given does not matter.
func Classify(machines []Machine) (plans []Plan, failed []string, err error) {
	sorted := slices.SortedFunc(slices.Values(machines), func(a, b Machine) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	var ms []Machine
	var leaves [][]ingest.Leaf
	for _, m := range sorted {
		ls, err := ingest.Leaves(m.Base)
		if err != nil {
			failed = append(failed, m.ID)
			continue
		}
		ms = append(ms, m)
		leaves = append(leaves, ls)
	}
	classes := classify(ms, leaves)
	groups := []Group{{Name: ClusterName, Layer: LayerCluster, Machines: ids(ms, func(Machine) bool { return true })}}
	for _, role := range roles(ms) {
		groups = append(groups, Group{Name: role + "-settings", Layer: LayerRole, Role: role,
			Machines: ids(ms, func(m Machine) bool { return m.Role == role })})
	}
	for _, g := range groups {
		p := Plan{Group: g, Moves: map[string][]string{}}
		want := common
		if g.Layer == LayerRole {
			want = roleCommon
		}
		first := -1
		for i, m := range ms {
			if !slices.Contains(g.Machines, m.ID) {
				continue
			}
			if first < 0 {
				first = i
			}
			for j, l := range leaves[i] {
				if classes[i][j] == want {
					p.Moves[m.ID] = append(p.Moves[m.ID], l.Path)
				}
			}
		}
		switch {
		case len(g.Machines) < 2:
			p.Why = WhyOneMachine
		case len(p.Moves[ms[first].ID]) == 0:
			p.Why = WhyNothingCommon
		default:
			if p.Fragment, err = ingest.Carve(ms[first].Base, p.Moves[ms[first].ID]); err != nil {
				return nil, nil, err
			}
			if bodyBytes(p.Layer, string(p.Fragment.Documents())) > MaxFragmentBytes {
				p.Why, p.Fragment = WhyTooLarge, ingest.Sanitized{}
			}
		}
		if p.Why != "" {
			p.Moves = nil
		}
		plans = append(plans, p)
	}
	return plans, failed, nil
}

func ids(ms []Machine, in func(Machine) bool) []string {
	var out []string
	for _, m := range ms {
		if in(m) {
			out = append(out, m.ID)
		}
	}
	return out
}

func roles(ms []Machine) []string {
	var out []string
	for _, m := range ms {
		if m.Role != "" && !slices.Contains(out, m.Role) {
			out = append(out, m.Role)
		}
	}
	slices.Sort(out)
	return out
}

// classify is the class of each leaf of each machine (§6.3, "Leaves and classes", then "What never
// moves"): common to all, common to a role, or its own, or fixed. Rule R2 then fixes every direct leaf of
// a mapping, on every machine, where on any machine the mapping's direct leaves hold more than one class.
func classify(ms []Machine, leaves [][]ingest.Leaf) [][]class {
	key := func(l ingest.Leaf) string { return l.Kind + "\x00" + l.Name + "\x00" + l.Pointer }
	byValue := map[string]map[string]int{}     // leaf key -> value -> machines holding it
	byRoleValue := map[string]map[string]int{} // leaf key + role -> value -> machines of the role holding it
	roleSize := map[string]int{}
	for _, m := range ms {
		roleSize[m.Role]++
	}
	for i, ls := range leaves {
		for _, l := range ls {
			if l.Fixed {
				continue
			}
			for _, k := range []struct {
				into map[string]map[string]int
				at   string
			}{{byValue, key(l)}, {byRoleValue, key(l) + "\x00" + ms[i].Role}} {
				if k.into[k.at] == nil {
					k.into[k.at] = map[string]int{}
				}
				k.into[k.at][l.Value]++
			}
		}
	}
	out := make([][]class, len(ms))
	mixed := map[string]bool{}
	for i, ls := range leaves {
		out[i] = make([]class, len(ls))
		seen := map[string]map[class]bool{} // mapping -> the classes of its direct leaves on this machine
		for j, l := range ls {
			c := own
			switch {
			case l.Fixed:
				c = fixed
			case len(ms) >= 2 && byValue[key(l)][l.Value] == len(ms):
				c = common
			case ms[i].Role != "" && roleSize[ms[i].Role] >= 2 &&
				byRoleValue[key(l)+"\x00"+ms[i].Role][l.Value] == roleSize[ms[i].Role]:
				c = roleCommon
			}
			out[i][j] = c
			if l.Identity {
				continue
			}
			mk := l.Kind + "\x00" + l.Name + "\x00" + l.Parent
			if seen[mk] == nil {
				seen[mk] = map[class]bool{}
			}
			seen[mk][c] = true
		}
		for mk, set := range seen {
			if len(set) > 1 {
				mixed[mk] = true
			}
		}
	}
	for i, ls := range leaves {
		for j, l := range ls {
			if !l.Identity && mixed[l.Kind+"\x00"+l.Name+"\x00"+l.Parent] {
				out[i][j] = fixed
			}
		}
	}
	return out
}

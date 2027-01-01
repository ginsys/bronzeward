package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// configurationPlaces are the places that a cluster has today: all its machines, or those of one role.
var configurationPlaces = []string{"all", "controlplane", "worker"}

// configurationPlaceBody is what stands at one place of a cluster (persistence-api.md §3.1.2). Nothing is
// composed, and no machine's own text is read.
type configurationPlaceBody struct {
	Place          string                      `json:"place"`
	Machines       []configurationMachine      `json:"machines"`
	WithoutRole    []configurationMachine      `json:"withoutRole"`
	OwnTextNotRead bool                        `json:"ownTextNotRead"`
	Readable       bool                        `json:"readable"`
	Reason         *string                     `json:"reason"`
	NotRead        []configurationNotRead      `json:"notRead"`
	Compared       bool                        `json:"compared"`
	Settings       []configurationPlaceSetting `json:"settings"`
	Refused        []configurationPlaceFault   `json:"refused"`
	Profiles       []configurationProfile      `json:"profiles"`
	Attached       []configurationAttached     `json:"attached"`
}

// configurationNotRead is one fragment that cannot be read as settings, or two that cannot be read together.
type configurationNotRead struct {
	Fragments []configurationFragment `json:"fragments"`
	Machines  []string                `json:"machines"`
}

type configurationFragment struct {
	Fragment string `json:"fragment"`
	Layer    string `json:"layer"`
	Revision string `json:"revision"`
}

type configurationPlaceSetting struct {
	configurationSetting
	Machines     []string                `json:"machines"`
	OverriddenBy []configurationOverride `json:"overriddenBy"`
}

// configurationOverride is what a fragment of a narrower place says, and at which machines.
type configurationOverride struct {
	configurationSide
	Machines []string `json:"machines"`
}

type configurationPlaceFault struct {
	configurationFault
	Machines []string `json:"machines"`
}

// configurationAt decides among the fragments that stand at the place and at wider ones, once for the
// machines that get the same.
func configurationAt(ctx context.Context, tx *sql.Tx, cluster, place string) (configurationPlaceBody, error) {
	body := configurationPlaceBody{Place: place, Machines: []configurationMachine{}, WithoutRole: []configurationMachine{},
		OwnTextNotRead: true, Readable: true, NotRead: []configurationNotRead{}, Settings: []configurationPlaceSetting{},
		Refused: []configurationPlaceFault{}}
	kind := places.Role
	if place == "all" {
		kind = places.All
	}
	machines, err := standings(ctx, tx, cluster, false, func(m snapshotMachine) bool {
		shown := configurationMachine{ID: m.machine, Name: optional(m.name), Role: optional(m.role)}
		stands := kind == places.All || m.role == place
		if stands {
			body.Machines = append(body.Machines, shown)
		} else if m.role == "" {
			body.WithoutRole = append(body.WithoutRole, shown)
		}
		return stands
	})
	if err != nil {
		return body, err
	}
	if body.Profiles, err = profilesOf(ctx, tx, machines); err != nil {
		return body, err
	}
	if body.Attached, err = attachedOf(ctx, tx, machines); err != nil {
		return body, err
	}
	var faults told[configurationFault]
	for _, m := range machines {
		for _, f := range m.faults {
			if err := faults.add(configurationFault{f.cause, f.profile, f.fragment, f.layer, f.revision, f.sources}, m.machine); err != nil {
				return body, err
			}
		}
	}
	for _, f := range faults.all {
		body.Refused = append(body.Refused, configurationPlaceFault{f.what, f.machines})
	}
	p := placeReader{map[string]placedText{}, map[string][]ingest.Path{}, map[string]bool{}, map[string]bool{}, map[string]*placeDecision{}}
	var lines told[configurationSetting]
	var notRead told[[]configurationFragment]
	narrower := map[string]*placeDecision{} // by machine
	for _, m := range machines {
		whole, err := p.decide(m, func(places.Kind) bool { return true })
		if err != nil {
			return body, err
		}
		for _, fragments := range whole.notRead {
			if err := notRead.add(fragments, m.machine); err != nil {
				return body, err
			}
		}
		if len(notRead.all) > 0 {
			continue // no setting is shown, and the rest is looked at for what else cannot be read
		}
		here, err := p.decide(m, func(k places.Kind) bool { return k <= kind })
		if err != nil {
			return body, err
		}
		if narrower[m.machine], err = p.decide(m, func(k places.Kind) bool { return k > kind }); err != nil {
			return body, err
		}
		if here.lines == nil {
			if here.lines, err = here.at(kind); err != nil {
				return body, err
			}
		}
		for _, l := range here.lines {
			if err := lines.add(l, m.machine); err != nil {
				return body, err
			}
		}
	}
	if len(notRead.all) > 0 {
		reason := unreadText
		body.Readable, body.Reason = false, &reason
		for _, n := range notRead.all {
			body.NotRead = append(body.NotRead, configurationNotRead{n.what, n.machines})
		}
		return body, nil
	}
	for _, l := range lines.all {
		out := configurationPlaceSetting{l.what, l.machines, []configurationOverride{}}
		var over told[configurationSide]
		for _, m := range l.machines {
			d := narrower[m]
			said := d.said(places.Key(l.what.configurationKey))
			sides, err := d.answer.sides(d.result, said)
			if err != nil {
				return body, err
			}
			for i, s := range sides {
				// Of two secrets nobody can tell whether they are the same. A delete says absent for all inside it.
				if l.what.From != nil && (s.configurationKey == l.what.configurationKey || s.Deleted) &&
					!s.Secret && !l.what.Secret && said[i].Says(l.what.winner) {
					continue
				}
				if err := over.add(s, m); err != nil {
					return body, err
				}
			}
		}
		for _, o := range over.all {
			out.OverriddenBy = append(out.OverriddenBy, configurationOverride{o.what, o.machines})
		}
		body.Settings = append(body.Settings, out)
	}
	slices.SortFunc(body.Settings, func(x, y configurationPlaceSetting) int {
		return cmp.Or(places.Key(x.configurationKey).Compare(places.Key(y.configurationKey)), cmp.Compare(x.Machines[0], y.Machines[0]))
	})
	return body, nil
}

// told is what is told of machines, one machine after the other: each thing once with its machines, in the
// order it was first told.
type told[T any] struct {
	all []toldOf[T]
	at  map[string]int
}

type toldOf[T any] struct {
	what     T
	machines []string
}

func (t *told[T]) add(what T, machine string) error {
	b, err := json.Marshal(what)
	if err != nil {
		return err
	}
	if t.at == nil {
		t.at = map[string]int{}
	}
	i, ok := t.at[string(b)]
	if !ok {
		i = len(t.all)
		t.at[string(b)] = i
		t.all = append(t.all, toldOf[T]{what: what})
	}
	if ms := t.all[i].machines; len(ms) == 0 || ms[len(ms)-1] != machine {
		t.all[i].machines = append(ms, machine)
	}
	return nil
}

// placeReader reads each fragment once, and decides once for machines that get the same fragments.
type placeReader struct {
	texts   map[string]placedText
	marked  map[string][]ingest.Path
	odd     map[string]bool // the fragments whose secrets cannot be found
	over    map[string]bool // the fragments over the size or nesting bound
	decided map[string]*placeDecision
}

type placeDecision struct {
	answer  placedAnswer
	result  places.Result
	lines   []configurationSetting
	notRead [][]configurationFragment      // then there is no result
	sides   func(places.Key) []places.Side // of result, made when asked for
}

func (d *placeDecision) said(k places.Key) []places.Side {
	if d.sides == nil {
		d.sides = d.result.Sides()
	}
	return d.sides(k)
}

// decide decides among the fragments of m whose place wanted accepts, in the order of their layers and then of
// their names: the rules use no order, so the order at a machine must not show in the answer.
func (p placeReader) decide(m standingMachine, wanted func(places.Kind) bool) (*placeDecision, error) {
	at := places.Machine{Name: m.machine, Role: m.role}
	d := &placeDecision{answer: placedAnswer{marked: map[int][]ingest.Path{}}}
	var texts []places.Text
	same, odd := []string{m.role}, false
	var over [][]configurationFragment // the texts over the size or nesting bound
	fragments := slices.SortedFunc(slices.Values(m.fragments), func(x, y string) int {
		a, b := m.sources[x], m.sources[y]
		return cmp.Or(cmp.Compare(slices.Index(fragmentLayers, a.layer), slices.Index(fragmentLayers, b.layer)),
			cmp.Compare(a.name, b.name), cmp.Compare(x, y))
	})
	for _, revision := range fragments {
		place := placeOf(m.sources[revision].layer, at)
		if !wanted(place.Kind) {
			continue
		}
		t, ok := p.texts[revision]
		if !ok && !p.over[revision] {
			var err error
			t, err = revisionText(revision, m.sources[revision])
			if isOverBounds(err) {
				p.over[revision] = true
			} else if err != nil {
				return nil, err
			} else {
				marked, err := ingest.SecretPaths(t.Body)
				p.texts[revision], p.marked[revision], p.odd[revision] = t, marked, err != nil
			}
		}
		if p.over[revision] {
			s := m.sources[revision]
			over = append(over, []configurationFragment{{s.name, s.layer, revision}})
			continue
		}
		odd = odd || p.odd[revision]
		t.At, t.profile = place, m.profiles[revision]
		d.answer.marked[len(texts)] = p.marked[revision]
		d.answer.texts = append(d.answer.texts, t)
		texts = append(texts, t.Text)
		same = append(same, fmt.Sprint(place.Kind), revision, t.profile)
	}
	if len(over) > 0 {
		d.notRead = over
		if _, err := places.Decide(at, nil, texts); odd || err != nil {
			d.notRead = append(over, p.notRead(at, d.answer.texts)...)
		}
		return d, nil
	}
	key := strings.Join(same, " ")
	if was, ok := p.decided[key]; ok {
		return was, nil
	}
	r, err := places.Decide(at, nil, texts)
	if odd || err != nil {
		d.notRead = p.notRead(at, d.answer.texts)
	} else {
		d.result = r.Lift()
	}
	p.decided[key] = d
	return d, nil
}

// notRead names each text that cannot be read by itself, and each two that only together cannot be decided:
// two texts can name one document with two versions.
func (p placeReader) notRead(at places.Machine, texts []placedText) [][]configurationFragment {
	fails := func(ts ...places.Text) bool {
		_, err := places.Decide(at, nil, ts)
		return err != nil
	}
	out := [][]configurationFragment{}
	name := func(ts ...placedText) {
		var fragments []configurationFragment
		for _, t := range ts {
			fragments = append(fragments, configurationFragment{t.name, t.layer, t.revision})
		}
		out = append(out, fragments)
	}
	var whole []placedText
	for _, t := range texts {
		alone := fails(t.Text)
		if alone || p.odd[t.revision] {
			name(t)
		}
		if alone {
			continue
		}
		for _, o := range whole {
			if fails(o.Text, t.Text) {
				name(o, t)
			}
		}
		whole = append(whole, t)
	}
	if len(out) == 0 { // the whole is refused, and no two of them are
		name(texts...)
	}
	return out
}

// at is each setting that a text at a place of the kind speaks of.
func (d *placeDecision) at(kind places.Kind) ([]configurationSetting, error) {
	out := []configurationSetting{}
	stands := func(sides []places.Side) bool {
		return slices.ContainsFunc(sides, func(s places.Side) bool { return d.answer.texts[s.Text].At.Kind == kind })
	}
	for _, s := range d.result.Settings {
		others := slices.Concat(s.Beats, s.Same)
		if !stands(append([]places.Side{s.Winner}, others...)) {
			continue
		}
		o, err := d.answer.decided(d.result, s.Key, byPlace, s.Winner, others)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	for _, f := range d.result.Refusals {
		sides := d.said(f.Key)
		if !stands(sides) {
			continue
		}
		o := configurationSetting{configurationKey: configurationKey(f.Key), DecidedBy: byUndecided}
		var err error
		if o.Sides, err = d.answer.sides(d.result, sides); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

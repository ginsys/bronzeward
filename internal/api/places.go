package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// placedText is one stored text at its place: a source revision, and for a fragment its name, its layer and
// the profile that brings it, "" for none.
type placedText struct {
	revision, name, layer, profile string
	places.Text
}

// together stands for the winning text where Talos put a setting together from more than one.
const together = -1

// readPlaces is what one machine gets, read as places (compilation.md §6.4).
type readPlaces struct {
	texts   []placedText  // in today's composition order, the import base first
	decided places.Result // by the rules of places alone, refusals and all
	result  places.Result // what the machine gets
	// by is each setting that today's order decides and places do not, or decide otherwise: the position
	// of the text that wins, or together. A key can be a block that is not in result: it covers what is
	// inside it.
	by map[places.Key]int
	// unread says why the machine cannot be read as places yet, "" where it can. It holds no value.
	unread string
	at     []places.Key // the settings unread is about
	// twoForms are the settings that a publication refuses: an old field and its newer document.
	twoForms []compile.TwoForms
	composed compile.Composed // today's composition
	today    places.Result    // composed, read as places
}

const (
	unreadSecret    = "secret-not-text" // a secret that is no plain text: what it does is not known without its value
	unreadToday     = "not-composed"    // today's texts do not compose, or not with made-up text in a field that Talos parses
	unreadDifferent = "differs"         // read as places the configuration is another one
	unreadText      = "not-settings"    // a text cannot be read as settings
)

// placeOf is where a fragment of a layer stands for a machine. No group of machines is stored yet, so a
// workload's fragment stands at each machine that its assignment gives it to.
func placeOf(layer string, m places.Machine) places.Place {
	switch layer {
	case "global", "site", "cluster":
		return places.Place{Kind: places.All}
	case "role":
		return places.Place{Kind: places.Role, Name: m.Role}
	}
	return places.Place{Kind: places.One, Name: m.Name}
}

// readTexts reads stored texts, the machine's own first, as places. Beside readAsPlaces it wants what
// the stored side of an answer wants: the own text read as settings, with its secrets found, and the
// others too, by themselves. The answer holds the secrets' places, also where the read fails.
func readTexts(at places.Machine, texts []placedText) (placedAnswer, readPlaces, error) {
	a := placedAnswer{texts: texts}
	if _, ok := a.fragments(at); !ok || !a.mark(0) {
		return a, readPlaces{unread: unreadText}, nil
	}
	read, err := readAsPlaces(at, texts)
	return a, read, err
}

// readAsPlaces decides each setting of machine by the places of its texts, which come in today's
// composition order, and compares the outcome with what today's order composes. Where the two differ,
// today's value stands and by says so.
func readAsPlaces(machine places.Machine, texts []placedText) (readPlaces, error) {
	out := readPlaces{texts: texts, by: map[places.Key]int{}}
	var preview compile.Preview
	parts := make([]compile.Part, len(texts))
	plain := make([]places.Text, len(texts))
	for i, t := range texts {
		parts[i], plain[i] = compile.Part{Text: t.Body, Keys: t.Keys}, t.Text
	}
	composed, err := preview.Compose(parts)
	if errors.Is(err, compile.ErrNotText) {
		out.unread = unreadSecret
		return out, nil
	}
	if err != nil {
		out.unread = unreadToday
		return out, nil
	}
	alone := func(t places.Text) (places.Result, error) {
		t.At = places.Place{}
		r, err := places.Decide(machine, nil, []places.Text{t})
		return r.Lift(), err
	}
	out.twoForms, out.composed = composed.TwoForms, composed
	if out.decided, err = places.Decide(machine, nil, plain); err != nil {
		out.unread = unreadText
		return out, nil
	}
	// A document that one text holds twice is refused beside each setting that it gives differently. Only
	// those are open: today's order decides nothing about the document itself.
	out.result = out.decided.Lift()
	today, err := alone(places.Text{Body: composed.Text, Keys: composed.Keys})
	if err != nil {
		return out, fmt.Errorf("today's composition: %w", err)
	}
	out.today = today
	singles := make([]*places.Result, len(texts)) // read when asked for
	speaks := make([]func(places.Key) (bool, bool), len(texts))
	gives := make([]func(places.Key) bool, len(texts)) // made when asked for
	single := func(i int) (*places.Result, error) {
		if singles[i] == nil {
			r, err := alone(plain[i])
			if err != nil {
				return nil, err
			}
			singles[i], speaks[i] = &r, r.Speaks()
		}
		return singles[i], nil
	}
	// last is what the last text in today's order that speaks of k says there. Where that text says two
	// things, today's composition holds what counts: one of the two, or what Talos put together.
	last := func(k places.Key) (*places.Result, int, error) {
		for i := len(texts) - 1; i >= 0; i-- {
			r, err := single(i)
			if err != nil {
				return nil, i, err
			}
			says, refused := speaks[i](k)
			if !says {
				continue
			} else if !refused {
				return r, i, nil
			}
			if gives[i] == nil {
				gives[i] = r.Gives(today)
			}
			if gives[i](k) {
				return &today, i, nil
			}
			return &today, together, nil
		}
		return &today, together, nil
	}
	open := []places.Key{}
	for _, r := range out.result.Refusals {
		open = append(open, r.Key)
	}
	for {
		takes := []places.Taking{}
		for _, k := range open {
			from, i := &today, together
			if was, ok := out.by[k]; !ok {
				if from, i, err = last(k); err != nil {
					return out, err
				}
			} else if was == together {
				continue
			}
			out.by[k] = i
			takes = append(takes, places.Taking{Key: k, From: from})
		}
		moved := len(open) == 0 || len(takes) > 0
		out.result = out.result.TakeEach(takes)
		if !moved {
			out.unread, out.at = unreadDifferent, open
			return out, nil
		}
		text, keys, err := out.result.WriteOut()
		if err != nil {
			out.unread, out.at = unreadDifferent, open
			return out, nil
		}
		placed, err := preview.Compose([]compile.Part{{Text: text, Keys: keys}})
		if err != nil {
			out.unread, out.at = unreadDifferent, open
			return out, nil
		}
		if placed.Digest == composed.Digest {
			return out, nil
		}
		now, err := alone(places.Text{Body: placed.Text, Keys: placed.Keys})
		if err != nil {
			return out, err
		}
		if open = places.Differ(today, now); len(open) == 0 {
			out.unread = unreadDifferent
			return out, nil
		}
	}
}

// standingMachine is what one machine composes as its cluster stands, with no draft, and the texts behind it.
type standingMachine struct {
	snapshotMachine
	sources  map[string]storedSource
	profiles map[string]string // by fragment revision, the profile that brings it, none where a name selects it
	faults   []selectionFault  // what a publication refuses in its selections

	// What fragments was composed from, to compose it again without what a waiting row takes away.
	sel  selections
	view *snapshotReader

	// at is where each fragment revision stands, for a machine read from a saved version's places, which
	// also holds the order of fragments; nil where the layers say both.
	at map[string][]places.Place
	// via is where each route to a revision stands, beside at: by the revision and the profile's
	// name, "" where it stands by itself.
	via map[[2]string][]places.Place
}

// routeAt is the places at which the profile, or no profile, brings the machine's fragment revision.
func (m standingMachine) routeAt(frv, profile string, on places.Machine) []places.Place {
	if m.via != nil {
		return m.via[[2]string{frv, profile}]
	}
	return m.standsAt(frv, on)
}

// standsAt is the places at which the machine's fragment revision stands.
func (m standingMachine) standsAt(frv string, on places.Machine) []places.Place {
	if m.at != nil {
		return m.at[frv]
	}
	return []places.Place{placeOf(m.sources[frv].layer, on)}
}

// standing reads a machine of the cluster, sql.ErrNoRows for one that is not there. It stops at no fault, so
// it answers a state that a publication refuses too. A machine without an import base has no texts
// and no faults: with no draft, a publication leaves it out.
func standing(ctx context.Context, tx *sql.Tx, cluster, machine string) (standingMachine, error) {
	all, err := standings(ctx, tx, cluster, true, func(m snapshotMachine) bool { return m.machine == machine })
	if err == nil && len(all) == 0 {
		err = sql.ErrNoRows
	}
	if err != nil {
		return standingMachine{}, err
	}
	return all[0], nil
}

// standings is standing for each machine of the cluster that wanted accepts, in the order of their identifiers.
// Without own no machine's own text is read.
func standings(ctx context.Context, tx *sql.Tx, cluster string, own bool, wanted func(snapshotMachine) bool) ([]standingMachine, error) {
	r := &snapshotReader{ctx: ctx, tx: tx, j: publishJob{cluster: cluster}}
	if err := r.readStates(); err != nil {
		return nil, err
	}
	machines, err := r.clusterMachines()
	if err != nil {
		return nil, err
	}
	var out []standingMachine
	var based []snapshotMachine
	for _, m := range machines {
		if wanted(m) {
			m.assignment = r.states["assignment"][m.machine].revision
			out = append(out, standingMachine{snapshotMachine: m, profiles: map[string]string{}, view: r})
			if m.importBase != "" {
				based = append(based, m)
			}
		}
	}
	sel, _, err := r.loadSelections(based)
	if err != nil {
		return nil, err
	}
	var revisions []string
	for i := range out {
		s := &out[i]
		s.sel = sel
		if s.importBase == "" {
			continue
		}
		s.faults = r.faults(sel, s.snapshotMachine)
		sel.walk(r, s.assignment, func(frv, profile, _ string) {
			if _, ok := s.profiles[frv]; !ok && profile != "" {
				s.profiles[frv] = profile
			}
		})
		s.fragments = slices.DeleteFunc(sel.compose(r, s.assignment), func(frv string) bool { return frv == "" })
		revisions = append(revisions, s.fragments...)
		if own {
			revisions = append(revisions, s.importBase)
		}
	}
	sources, err := r.readRevisions(revisions)
	if err != nil {
		return nil, err
	}
	if _, _, err = r.pinCAKey(sources); err != nil { // a cluster with no first key keeps the key without a version
		return nil, err
	}
	for i := range out {
		out[i].sources = sources
	}
	return out, nil
}

// storedTexts is the texts that a machine composes, each at its place.
func storedTexts(m standingMachine) (places.Machine, []placedText, error) {
	machine := places.Machine{Name: m.machine, Role: m.role}
	if m.importBase == "" {
		return machine, nil, nil
	}
	var out []placedText
	for i, revision := range slices.Concat([]string{m.importBase}, m.fragments) {
		t, err := revisionText(revision, m.sources[revision])
		if err != nil {
			return machine, nil, err
		}
		t.Own, t.At, t.profile = i == 0, placeOf(t.layer, machine), m.profiles[revision]
		out = append(out, t)
	}
	return machine, out, nil
}

// revisionText is the text of a stored revision, at no place yet.
func revisionText(revision string, s storedSource) (placedText, error) {
	body, err := ingest.Stored(s.document, s.declarations)
	if err != nil {
		return placedText{}, fmt.Errorf("source %s: %w", revision, err)
	}
	t := placedText{revision: revision, name: s.name, layer: s.layer, Text: places.Text{Body: body, Keys: map[string]string{}}}
	for name, r := range s.declarations.References {
		t.Keys[name] = fmt.Sprintf("%s@%d", s.generations[name], r.PinnedVersion())
	}
	return t, nil
}

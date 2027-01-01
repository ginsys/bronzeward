package api

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// configurationBody is what one machine gets, setting by setting, and from where (persistence-api.md
// §3.1.2). A null is something that nobody looked at.
type configurationBody struct {
	Machine        configurationMachine    `json:"machine"`
	OwnText        *string                 `json:"ownText"`
	OwnTextNotRead bool                    `json:"ownTextNotRead"`
	Readable       *bool                   `json:"readable"`
	Reason         *string                 `json:"reason"`
	At             []configurationKey      `json:"at"`
	Compared       bool                    `json:"compared"`
	Settings       []configurationSetting  `json:"settings"`
	TwoForms       []configurationForms    `json:"twoForms"`
	Refused        []configurationFault    `json:"refused"`
	Release        *configurationRelease   `json:"release"`
	Hostname       *string                 `json:"hostname"`
	Profiles       []configurationProfile  `json:"profiles"`
	Attached       []configurationAttached `json:"attached"`
	// Both are absent but for a caller who reads the own text, over texts that compose.
	Cards      []configurationCard      `json:"cards,omitempty"`
	OtherCards *configurationOtherCards `json:"otherCards,omitempty"`
}

type configurationMachine struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
	Role *string `json:"role"`
}

type configurationKey struct {
	Document string `json:"document"`
	Pointer  string `json:"pointer"`
}

type configurationSetting struct {
	configurationKey
	configurationValue
	DecidedBy string              `json:"decidedBy"`
	From      *configurationSide  `json:"from,omitempty"`
	Beats     []configurationSide `json:"beats,omitempty"`
	Same      []configurationSide `json:"same,omitempty"`
	Sides     []configurationSide `json:"sides,omitempty"`
	winner    places.Side         // what From shows
}

// configurationValue is one of its members, or none where the answer names no outcome.
type configurationValue struct {
	Value   *string `json:"value,omitempty"`
	Deleted bool    `json:"deleted,omitempty"`
	Secret  bool    `json:"secret,omitempty"`
}

type configurationText struct {
	Place    string `json:"place"`
	Own      bool   `json:"own"`
	Fragment string `json:"fragment,omitempty"`
	Revision string `json:"revision,omitempty"` // none for what a waiting change wrote
	Layer    string `json:"layer,omitempty"`
	Profile  string `json:"profile,omitempty"`
}

type configurationSide struct {
	configurationText
	configurationKey // where the side says it: a delete can stand at a block around the setting
	configurationValue
	Withheld bool `json:"withheld,omitempty"`
	Waiting  bool `json:"waiting,omitempty"` // a waiting change wrote it (§3.7)
}

type configurationForms struct {
	Old     string              `json:"old"`
	Kind    string              `json:"kind"`
	OldIn   []configurationText `json:"oldIn"`
	NewerIn []configurationText `json:"newerIn"`
}

type configurationFault struct {
	Cause    string           `json:"cause"`
	Profile  string           `json:"profile,omitempty"`
	Fragment string           `json:"fragment,omitempty"`
	Layer    string           `json:"layer,omitempty"`
	Revision string           `json:"revision,omitempty"`
	Sources  []map[string]any `json:"sources,omitempty"`
}

type configurationRelease struct {
	ID        string `json:"id"`
	SameTexts bool   `json:"sameTexts"`
}

const (
	byPlace     = "place"
	byOrder     = "order"
	byTogether  = "together"
	byUndecided = "undecided"
	byWithheld  = "withheld"

	ownRead     = "read"
	ownKeys     = "keys"
	ownHidden   = "hidden"
	ownNotShown = "not-shown"

	noBase = "no-import-base"
)

// getConfiguration is GET /clusters/{id}/configuration with machine= or place= (§3.1.2); cards=true adds the
// machine's network cards, which costs a composition for each. It opens no secret and writes nothing. A
// caller who may not read the machine's own text gets an answer in which no value of it changes anything
// beyond what the release shows.
func getConfiguration(a *API, w http.ResponseWriter, q *request) {
	readInOn(readSnapshot, a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		query, err := url.ParseQuery(q.r.URL.RawQuery)
		if place := query["place"]; err == nil && len(query) == 1 && len(place) == 1 && slices.Contains(configurationPlaces, place[0]) {
			body, err := configurationAt(ctx, tx, q.cluster, place[0])
			return "", body, err
		}
		cards := slices.Equal(query["cards"], []string{"true"})
		if cards {
			delete(query, "cards")
		}
		if err != nil || len(query) != 1 || len(query["machine"]) != 1 || query["machine"][0] == "" {
			return "", nil, refuse(http.StatusBadRequest, "invalid-request",
				"the query is either machine, a machine of the cluster, or place: all, controlplane or worker; once; "+
					"cards=true stands with machine alone")
		}
		machine := query["machine"][0]
		if id.MustHave(machine, id.Machine) != nil {
			return "", nil, refuse(http.StatusNotFound, "not-found", "no such machine in this cluster")
		}
		m, err := standing(ctx, tx, q.cluster, machine)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, refuse(http.StatusNotFound, "not-found", "no such machine in this cluster")
		}
		if err != nil {
			return "", nil, err
		}
		body, err := configurationOf(ctx, tx, q, m, cards, a.o.cardsRead)
		return "", body, err
	})
}

func configurationOf(ctx context.Context, tx *sql.Tx, q *request, m standingMachine, cards bool,
	counted func(int)) (configurationBody, error) {
	body := configurationBody{Machine: configurationMachine{ID: m.machine, Name: optional(m.name), Role: optional(m.role)},
		Settings: []configurationSetting{}, Refused: []configurationFault{}}
	for _, f := range m.faults {
		body.Refused = append(body.Refused, configurationFault{f.cause, f.profile, f.fragment, f.layer, f.revision, f.sources})
	}
	var err error
	if body.Profiles, err = profilesOf(ctx, tx, []standingMachine{m}); err != nil {
		return body, err
	}
	if body.Attached, err = attachedOf(ctx, tx, []standingMachine{m}); err != nil {
		return body, err
	}
	if m.importBase == "" {
		body.unread(noBase, nil)
		return body, nil
	}
	if body.Release, err = appliedOf(ctx, tx, m); err != nil {
		return body, err
	}
	reads, err := readsOwnText(ctx, tx, q, m.importBase)
	if err != nil {
		return body, err
	}
	at, texts, err := storedTexts(m)
	// A text over the size or nesting bound cannot be read as settings: there are no texts then. For a
	// caller who does not read it, the own text counts for its keys alone, and over a bound it gives
	// none, as a text that holds no setting: the fragments are still read (persistence-api §3.1.2).
	if !reads && isOverBounds(err) {
		m.sources = maps.Clone(m.sources)
		m.sources[m.importBase] = storedSource{document: "{}\n"}
		at, texts, err = storedTexts(m)
	}
	over := isOverBounds(err)
	if err != nil && !over {
		return body, err
	}
	a := placedAnswer{texts: texts}
	if !reads {
		own, shown, err := shownKeys(ctx, tx, q, m)
		if err != nil {
			return body, err
		}
		body.OwnText, body.OwnTextNotRead = &own, true
		if !over {
			if fragments, ok := a.fragments(at); ok {
				body.Settings, err = a.withheld(fragments, ownKeysOf(texts[0], shown))
				return body, err
			}
		}
		body.unread(unreadText, nil)
		return body, nil
	}
	own := ownRead
	body.OwnText = &own
	if over {
		body.unread(unreadText, nil)
		return body, nil
	}
	if _, ok := a.fragments(at); !ok || !a.mark(0) {
		body.unread(unreadText, nil)
		return body, nil
	}
	read, err := readAsPlaces(at, texts)
	if err != nil {
		return body, err
	}
	if cards {
		contract, err := clusterContract(ctx, tx, q.cluster)
		if err != nil {
			return body, err
		}
		brought, broughtOver, err := broughtCardTexts(ctx, tx, q.cluster, m.machine)
		if err != nil {
			return body, err
		}
		k := &cardCheck{at: at, texts: texts}
		held, err := cardListHeldAt(ctx, tx, q.cluster, m.machine)
		if err != nil {
			return body, err
		}
		body.Cards, body.OtherCards = cardsOf(k, contract, brought, broughtOver, held)
		if counted != nil {
			counted(k.kept)
		}
	}
	if read.unread != unreadSecret && read.unread != unreadToday { // else the texts were not composed
		body.TwoForms = a.forms(read)
	}
	if read.unread != "" {
		body.unread(read.unread, read.at)
		return body, nil
	}
	readable := true
	body.Readable, body.Compared, body.At = &readable, true, []configurationKey{}
	h, err := read.composed.Hostname(m.name)
	if err != nil {
		return body, err
	}
	if h.Source == compile.HostnameMachineName { // else the texts name it themselves
		body.Hostname = &h.Name
	}
	body.Settings, err = a.settings(read)
	return body, err
}

func (b *configurationBody) unread(reason string, at []places.Key) {
	readable := false
	b.Readable, b.Reason, b.At = &readable, &reason, []configurationKey{}
	for _, k := range at {
		b.At = append(b.At, configurationKey(k))
	}
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// readsOwnText reports whether the caller may read the text of the import base rev: a person with author on
// the cluster whom the read of its document does not refuse. Only a refusal is a no.
func readsOwnText(ctx context.Context, tx *sql.Tx, q *request, rev string) (bool, error) {
	if q.principal.Kind != auth.Human || !slices.Contains(q.principal.RolesOn(q.cluster), auth.Author) {
		return false, nil
	}
	err := checkImportBaseRead(ctx, tx, q, rev)
	var ref *refusal
	if errors.As(err, &ref) {
		return false, nil
	}
	return err == nil, err
}

// appliedOf is the Applied release of m, nil for none, and whether what the machine runs was made from the
// revisions of m. After an adoption the machine holds its import base as it was (execution-recovery.md §6.3).
func appliedOf(ctx context.Context, tx *sql.Tx, m standingMachine) (*configurationRelease, error) {
	var release string
	var adopted bool
	err := tx.QueryRowContext(ctx, `SELECT applied_release, applied_source = 'adoption' FROM machine_state
		WHERE machine = $1 AND applied_release IS NOT NULL`, m.machine).Scan(&release, &adopted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r, err := recordOf(ctx, tx, release, m.machine)
	if err != nil {
		return nil, err
	}
	var fragments []string
	if !adopted {
		if fragments, err = releaseFragments(ctx, tx, r, m.machine); err != nil {
			return nil, err
		}
	}
	return &configurationRelease{release, r.importBase == m.importBase && slices.Equal(fragments, m.fragments)}, nil
}

// shownKeys is what an answer takes from the own text of m for a caller who may not read it, and the keys
// that the configuration of the release that holds its import base shows to any role.
func shownKeys(ctx context.Context, tx *sql.Tx, q *request, m standingMachine) (string, map[places.Key]bool, error) {
	var hidden bool
	var redacted sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT w.hidden, CASE WHEN NOT w.hidden THEN r.redacted END
		FROM machine_state s JOIN release_machine r ON r.machine = s.machine AND r.release IN (s.applied_release, s.desired),
			LATERAL (SELECT NOT $3::boolean AND import_base_hidden(r.import_base_revision) AS hidden) w
		WHERE s.machine = $1 AND r.import_base_revision = $2
		ORDER BY r.release = s.applied_release DESC NULLS LAST LIMIT 1`,
		m.machine, m.importBase, permittedReader(q, q.cluster)).Scan(&hidden, &redacted)
	switch {
	case err != nil:
		return "", nil, err
	case hidden:
		return ownHidden, nil, nil
	case !redacted.Valid:
		return ownNotShown, nil, nil
	}
	return ownKeys, places.Shown([]byte(redacted.String)), nil
}

// ownKeysOf is the keys of the settings of own that shown holds, none where own cannot be read as settings.
func ownKeysOf(own placedText, shown map[places.Key]bool) []places.Key {
	if len(shown) == 0 {
		return nil
	}
	out, err := places.Keys(own.Text)
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(out, func(k places.Key) bool { return !shown[k] })
}

// placedAnswer turns decisions about texts into settings.
type placedAnswer struct {
	texts  []placedText
	first  int                   // the position in texts of a decision's first text
	marked map[int][]ingest.Path // by text, the places that the pinned machinery calls secret
	// waiting reports whether a waiting change wrote what text i says at k; nil where no text holds one.
	waiting func(i int, k places.Key) bool
	// hidden is the settings that are secret in the own text as stored. Written out with a change in it,
	// that text names no alias, so what was secret by one is marked here.
	hidden []places.Key
}

// mark notes the secret places of text i, and is false where it cannot be read.
func (a *placedAnswer) mark(i int) bool { return a.markBy(i, ingest.SecretPaths) }

// markBy is mark with the search that finds the places.
func (a *placedAnswer) markBy(i int, search func(ingest.Sanitized) ([]ingest.Path, error)) bool {
	p, err := search(a.texts[i].Body)
	if a.marked == nil {
		a.marked = map[int][]ingest.Path{}
	}
	a.marked[i] = p
	return err == nil
}

// fragments decides among the fragments alone, and is false where they cannot be read as settings.
func (a *placedAnswer) fragments(at places.Machine) (places.Result, bool) {
	var texts []places.Text
	for i, t := range a.texts[1:] {
		texts = append(texts, t.Text)
		if !a.mark(i + 1) {
			return places.Result{}, false
		}
	}
	r, err := places.Decide(at, nil, texts)
	return r.Lift(), err == nil
}

func (a placedAnswer) text(i int) configurationText {
	t, place := a.texts[i], "machine"
	switch t.At.Kind {
	case places.All:
		place = "all"
	case places.Role:
		place = "role"
	}
	return configurationText{Place: place, Own: t.Own,
		Fragment: t.name, Revision: t.revision, Layer: t.layer, Profile: t.profile}
}

// said is what s says, a value only where it is no secret.
func (a placedAnswer) said(r places.Result, s places.Side, text int) (v configurationValue, err error) {
	switch {
	case s.Deletes():
		v.Deleted = true
	case r.Secret(s) || slices.ContainsFunc(a.marked[text], s.Stands),
		(text == 0 || text == together) && slices.ContainsFunc(a.hidden, s.Key.Meets):
		v.Secret = true
	default:
		var value string
		value, err = s.YAML()
		v.Value = &value
	}
	return v, err
}

func (a placedAnswer) side(r places.Result, s places.Side) (configurationSide, error) {
	i := a.first + s.Text
	v, err := a.said(r, s, i)
	out := configurationSide{configurationText: a.text(i), configurationKey: configurationKey(s.Key), configurationValue: v}
	if a.waiting != nil && a.waiting(i, s.Key) {
		out.Waiting = true
		if out.Own { // an attached text is a revision, an own text with a change in it is none
			out.Revision = ""
		}
	}
	return out, err
}

func (a placedAnswer) sides(r places.Result, sides []places.Side) (out []configurationSide, err error) {
	for _, s := range sides {
		o, err := a.side(r, s)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// decided is the setting k that from gives over the other sides.
func (a placedAnswer) decided(r places.Result, k places.Key, by string, from places.Side, others []places.Side) (configurationSetting, error) {
	out := configurationSetting{configurationKey: configurationKey(k), DecidedBy: by}
	side, err := a.side(r, from)
	if err != nil {
		return out, err
	}
	out.From, out.configurationValue, out.winner = &side, side.configurationValue, from
	var beats, same []places.Side
	for _, s := range others {
		if s.Says(from) {
			same = append(same, s)
		} else {
			beats = append(beats, s)
		}
	}
	if out.Beats, err = a.sides(r, beats); err != nil {
		return out, err
	}
	out.Same, err = a.sides(r, same)
	return out, err
}

// settings is what the machine gets. What today's order decides shows the text that it takes, and what
// Talos put together shows every text that speaks of it.
func (a placedAnswer) settings(read readPlaces) ([]configurationSetting, error) {
	out := []configurationSetting{}
	texts := read.decided.Lift()
	composed, err := ingest.SecretPaths(read.composed.Text)
	if err != nil {
		return nil, err
	}
	a.marked[together] = composed
	said, openAt := texts.Sides(), read.opened()
	for _, s := range read.result.Settings {
		i, open := openAt(s.Key)
		if !open {
			o, err := a.decided(texts, s.Key, byPlace, s.Winner, slices.Concat(s.Beats, s.Same))
			if err != nil {
				return nil, err
			}
			out = append(out, o)
			continue
		}
		o, err := a.today(texts, said(s.Key), read.result, s.Key, i, &s.Winner)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	held := places.SetOf(func(yield func(places.Key) bool) {
		for _, s := range read.result.Settings {
			if !yield(s.Key) {
				return
			}
		}
	})
	for k, i := range read.by { // what today's composition leaves out has no setting
		if !held.Meets(k) {
			o, err := a.today(texts, said(k), read.result, k, i, nil)
			if err != nil {
				return nil, err
			}
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(x, y configurationSetting) int {
		return places.Key(x.configurationKey).Compare(places.Key(y.configurationKey))
	})
	return out, nil
}

// opened is a lookup of the text that wins where today's order decides about a key, and whether it does.
// Of several keys of by around or inside the key the nearest counts, the one with the longest pointer.
func (r readPlaces) opened() func(places.Key) (int, bool) {
	deepest := map[places.Key]places.Key{} // by a block, the key of by inside it that counts
	for o := range r.by {
		for b := range o.Blocks() {
			if d, ok := deepest[b]; !ok || len(o.Pointer) > len(d.Pointer) || len(o.Pointer) == len(d.Pointer) && o.Compare(d) < 0 {
				deepest[b] = o
			}
		}
	}
	return func(k places.Key) (int, bool) {
		if d, ok := deepest[k]; ok {
			return r.by[d], true
		}
		if i, ok := r.by[k]; ok {
			return i, true
		}
		for b := range k.Blocks() {
			if i, ok := r.by[b]; ok {
				return i, true
			}
		}
		return 0, false
	}
}

// today is the setting k as today's composition gives it, nil for a setting that it leaves out. Text i
// wins, or none.
func (a placedAnswer) today(texts places.Result, sides []places.Side, result places.Result, k places.Key, i int, gets *places.Side) (configurationSetting, error) {
	if at := slices.IndexFunc(sides, func(s places.Side) bool {
		return s.Text == i && (gets == nil && s.Deletes() || gets != nil && s.Says(*gets))
	}); at >= 0 {
		return a.decided(texts, k, byOrder, sides[at], slices.Delete(slices.Clone(sides), at, at+1))
	}
	out := configurationSetting{configurationKey: configurationKey(k), DecidedBy: byTogether,
		configurationValue: configurationValue{Deleted: gets == nil}}
	var err error
	if gets != nil {
		if out.configurationValue, err = a.said(result, *gets, together); err != nil {
			return out, err
		}
	}
	out.Sides, err = a.sides(texts, sides)
	if slices.ContainsFunc(out.Sides, func(s configurationSide) bool { return s.Secret }) && gets != nil {
		out.configurationValue = configurationValue{Secret: true} // the composed text names no alias
	}
	return out, err
}

// withheld is what the fragments give, and the keys of the machine's own text, whose winner is not told.
func (a placedAnswer) withheld(fragments places.Result, own []places.Key) ([]configurationSetting, error) {
	a.first = 1
	out := []configurationSetting{}
	said := fragments.Sides()
	add := func(k places.Key, by string) error {
		sides, err := a.sides(fragments, said(k))
		if by == byWithheld {
			mine := []configurationSide{}
			for _, o := range places.Meeting(own, k) {
				mine = append(mine, configurationSide{configurationText: a.text(0), configurationKey: configurationKey(o), Withheld: true})
			}
			sides = append(mine, sides...)
		}
		out = append(out, configurationSetting{configurationKey: configurationKey(k), DecidedBy: by, Sides: sides})
		return err
	}
	owned := places.SetOf(slices.Values(own))
	isOwn := func(k places.Key) bool {
		_, ok := slices.BinarySearchFunc(own, k, places.Key.Compare)
		return ok
	}
	for _, k := range own {
		if err := add(k, byWithheld); err != nil {
			return nil, err
		}
	}
	for _, s := range fragments.Settings {
		switch {
		case isOwn(s.Key):
		case owned.Meets(s.Key):
			if err := add(s.Key, byWithheld); err != nil {
				return nil, err
			}
		default:
			o, err := a.decided(fragments, s.Key, byPlace, s.Winner, slices.Concat(s.Beats, s.Same))
			if err != nil {
				return nil, err
			}
			out = append(out, o)
		}
	}
	for _, f := range fragments.Refusals {
		by := byUndecided
		if isOwn(f.Key) {
			continue
		} else if owned.Meets(f.Key) {
			by = byWithheld
		}
		if err := add(f.Key, by); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(x, y configurationSetting) int {
		return places.Key(x.configurationKey).Compare(places.Key(y.configurationKey))
	})
	return out, nil
}

// forms is the settings of read that stand in an old field and in its newer document.
func (a placedAnswer) forms(read readPlaces) []configurationForms {
	out := []configurationForms{}
	of := func(texts []int) (all []configurationText) {
		for _, i := range texts {
			all = append(all, a.text(i))
		}
		return all
	}
	for _, f := range read.twoForms {
		out = append(out, configurationForms{f.Old, f.Kind, of(f.OldIn), of(f.NewerIn)})
	}
	return out
}

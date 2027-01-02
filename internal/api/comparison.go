package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// comparisonBody is what one machine gets as the cluster is stored and what it would get with the
// waiting changes (persistence-api.md §3.7). A caller who may not read the machine's own text gets
// the machine, the rows, the release and the settings that the rows touch, and no other member.
type comparisonBody struct {
	Machine    configurationMachine  `json:"machine"`
	Changes    []comparisonChange    `json:"changes"`
	Release    *configurationRelease `json:"release"`
	Withheld   bool                  `json:"withheld,omitempty"`
	Compared   *bool                 `json:"compared,omitempty"`
	Reason     string                `json:"reason,omitempty"`
	Unreadable string                `json:"unreadable,omitempty"`
	Settings   []comparisonSetting   `json:"settings"`
	Blocked    []comparisonBlocked   `json:"blocked,omitzero"`
	Refused    []configurationFault  `json:"refused,omitzero"`
	Warnings   []comparisonWarning   `json:"warnings,omitzero"`
}

type comparisonChange struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Reaches  bool   `json:"reaches"`
}

type comparisonSetting struct {
	configurationKey
	Stored  *comparedValue `json:"stored,omitempty"`
	Would   *comparedValue `json:"would,omitempty"`
	Changed *bool          `json:"changed,omitempty"`
	Changes []string       `json:"changes"`
}

// comparedValue is a configurationSetting without its key.
type comparedValue struct {
	configurationValue
	DecidedBy string              `json:"decidedBy"`
	From      *configurationSide  `json:"from,omitempty"`
	Beats     []configurationSide `json:"beats,omitempty"`
	Same      []configurationSide `json:"same,omitempty"`
	Sides     []configurationSide `json:"sides,omitempty"`
}

func compared(s configurationSetting) *comparedValue {
	return &comparedValue{s.configurationValue, s.DecidedBy, s.From, s.Beats, s.Same, s.Sides}
}

// comparisonBlocked is one reason for "Cannot be saved". Its message names settings and never a value.
type comparisonBlocked struct {
	Kind     string             `json:"kind"`
	Message  string             `json:"message"`
	Settings []configurationKey `json:"settings,omitempty"`
	Change   string             `json:"change,omitempty"`
}

const (
	blockedDoesNotFit = "does-not-fit"
	blockedPlace      = "place"

	unreadableStored  = "stored"
	unreadableChanges = "changes"

	// Above this the waiting texts that reach a machine are not compared: reading and writing them
	// as settings costs seconds and hundreds of MiB.
	maxComparedText = 2 << 20
	unreadLarge     = "too-large"

	unreadTodaysOrder = "todays-order" // a value against a block where today's order decides: clashes
)

// waitingRow is a row of a place that a machine is in.
type waitingRow struct {
	id, place, act, text string
	key                  places.Key   // of a card's row, the list of network cards
	card                 string       // the network card that the row types an address for, "" for a setting
	keys                 []places.Key // the settings that state the card in the texts, or that an item touches
	revision             int64
	size                 int   // bytes of the stored text, which is read only where it is compared
	in                   []int // the positions of the texts that hold it, once it is in them

	fragment, profile, itemRevision string      // what a row about an item of the library names
	set                             *places.Set // of an item's row, over its keys: they are many
	author                          string      // who wrote the row last
}

func (r waitingRow) isItem() bool { return r.fragment != "" || r.profile != "" }

// getComparison is GET /clusters/{id}/changes/comparison?machine= (§3.7). It opens no secret and
// writes nothing. A caller who may not read the machine's own text has none of it read.
func getComparison(a *API, w http.ResponseWriter, q *request) {
	readInOn(readSnapshot, a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		query, err := url.ParseQuery(q.r.URL.RawQuery)
		if err != nil || len(query) != 1 || len(query["machine"]) != 1 || query["machine"][0] == "" {
			return "", nil, refuse(http.StatusBadRequest, "invalid-request", "the query is machine, a machine of the cluster, once")
		}
		machine, unknown := query["machine"][0], refuse(http.StatusNotFound, "not-found", "no such machine in this cluster")
		if id.MustHave(machine, id.Machine) != nil {
			return "", nil, unknown
		}
		base, err := importBaseOf(ctx, tx, q.cluster, machine)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, unknown
		}
		if err != nil {
			return "", nil, err
		}
		// Who may read comes first: what follows reads the machine's own text for that caller alone.
		may, err := passes(ctx, tx, q, q.cluster, base)
		if err != nil {
			return "", nil, err
		}
		all, err := standings(ctx, tx, q.cluster, may, func(m snapshotMachine) bool { return m.machine == machine })
		if err == nil && len(all) == 0 {
			err = unknown
		}
		if err != nil {
			return "", nil, err
		}
		body, err := comparisonOf(ctx, tx, q, q.cluster, all[0], may)
		return "", body, err
	})
}

func comparisonOf(ctx context.Context, tx *sql.Tx, q *request, cluster string, m standingMachine, may bool) (comparisonBody, error) {
	body := comparisonBody{Machine: configurationMachine{ID: m.machine, Name: optional(m.name), Role: optional(m.role)},
		Changes: []comparisonChange{}, Settings: []comparisonSetting{}}
	rows, err := waitingRows(ctx, tx, cluster, m.machine)
	if err != nil {
		return body, err
	}
	// A machine with no recorded role is in neither of the two roles; their rows are listed, so that
	// the answer never reads as "no change" without them.
	reaching := rows[:0]
	for _, r := range rows {
		reaches := r.place == "all" || r.place == "machine" || r.place == m.role
		if !reaches && m.role != "" {
			continue
		}
		body.Changes = append(body.Changes, comparisonChange{r.id, r.revision, reaches})
		if reaches {
			reaching = append(reaching, r)
		}
	}
	if m.importBase != "" {
		if body.Release, err = appliedOf(ctx, tx, m); err != nil {
			return body, err
		}
	}
	// The texts that rows bring are counted before one of them is read.
	total := 0
	for _, r := range reaching {
		total += r.size
	}
	over := total > maxComparedText
	if !may {
		body.Withheld = true
		if !over {
			if _, err := itemsOf(ctx, tx, cluster, m, reaching); err != nil {
				return body, err
			}
		}
		return body, body.touched(m, reaching)
	}
	body.Compared, body.Blocked, body.Refused = new(bool), []comparisonBlocked{}, []configurationFault{}
	for _, f := range m.faults {
		body.Refused = append(body.Refused, configurationFault{f.cause, f.profile, f.fragment, f.layer, f.revision, f.sources})
	}
	if m.importBase == "" {
		return body, body.unread(noBase, unreadableStored)
	}
	if over {
		return body, body.unread(unreadLarge, unreadableChanges)
	}
	items, err := itemsOf(ctx, tx, cluster, m, reaching)
	if err != nil {
		return body, err
	}
	if err := waitingTexts(ctx, tx, reaching); err != nil {
		return body, err
	}
	var contract string
	if err := tx.QueryRowContext(ctx, `SELECT contract FROM cluster WHERE id = $1`, cluster).Scan(&contract); err != nil {
		return body, err
	}
	// The references of a place are read once, over the machines and the callers that the write reads.
	// The keys can come with a refusal: both are kept, so that every row of a place is judged alike.
	type references struct {
		keys []places.Key
		err  error
	}
	held := map[string]references{}
	return body, body.compare(m, contract, reaching, items, func(place string) ([]places.Key, error) {
		if r, ok := held[place]; ok {
			return r.keys, r.err
		}
		machine := ""
		if place == "machine" {
			machine = m.machine
		}
		keys, err := referencesAt(ctx, tx, q, cluster, place, machine)
		held[place] = references{keys, err}
		return keys, err
	})
}

func waitingRows(ctx context.Context, tx *sql.Tx, cluster, machine string) ([]waitingRow, error) {
	// By place and setting, not by time: the answer is the same in whatever order the rows were written.
	rows, err := tx.QueryContext(ctx, `SELECT id, place, act, coalesce(document, ''), coalesce(pointer, ''), coalesce(card, ''),
			octet_length(text) + coalesce((SELECT octet_length(document) FROM fragment_revision WHERE id = item_revision), 0)
				+ coalesce((SELECT sum(octet_length(f.document)) FROM profile_revision_fragment p
					JOIN fragment_revision f ON f.id = p.fragment_revision WHERE p.revision = item_revision), 0),
			revision, coalesce(fragment, ''), coalesce(profile, ''), coalesce(item_revision, ''), author
		FROM waiting_change WHERE cluster = $1 AND (place <> 'machine' OR machine = $2)
		ORDER BY place, document, pointer, card, fragment, profile, id`, cluster, machine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []waitingRow
	for rows.Next() {
		var r waitingRow
		if err := rows.Scan(&r.id, &r.place, &r.act, &r.key.Document, &r.key.Pointer, &r.card, &r.size, &r.revision, &r.fragment, &r.profile,
			&r.itemRevision, &r.author); err != nil {
			return nil, err
		}
		if r.card != "" {
			r.key = places.CardList
		}
		if r.isItem() {
			r.keys = []places.Key{} // none until its texts are read: an item types no setting of its own
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// waitingTexts reads the text of each row, in the snapshot that listed them.
func waitingTexts(ctx context.Context, tx *sql.Tx, rows []waitingRow) error {
	for i := range rows {
		if err := tx.QueryRowContext(ctx, `SELECT text FROM waiting_change WHERE id = $1`, rows[i].id).Scan(&rows[i].text); err != nil {
			return err
		}
	}
	return nil
}

// settingsOf is what a row types: its setting, or the settings that state its card.
func (r waitingRow) settingsOf() []places.Key {
	if r.keys != nil {
		return r.keys
	}
	return []places.Key{r.key}
}

func (r waitingRow) meets(k places.Key) bool {
	if r.set != nil {
		return r.set.Meets(k)
	}
	return slices.ContainsFunc(r.settingsOf(), k.Meets)
}

// covers reports whether k is a setting of the row or inside one.
func (r waitingRow) covers(k places.Key) bool {
	if r.set == nil {
		return slices.ContainsFunc(r.settingsOf(), func(o places.Key) bool { return within(k, o) })
	}
	has := func(o places.Key) bool {
		_, ok := slices.BinarySearchFunc(r.keys, o, places.Key.Compare)
		return ok
	}
	if has(k) {
		return true
	}
	for b := range k.Blocks() {
		if has(b) {
			return true
		}
	}
	return false
}

// index takes the settings of an item's row, each once and in order.
func (r *waitingRow) index() {
	slices.SortFunc(r.keys, places.Key.Compare)
	r.keys = slices.Compact(r.keys)
	set := places.SetOf(slices.Values(r.keys))
	r.set = &set
}

// stateCard finds the settings of a card's row: those that state the card in one of texts, else the list.
func (r *waitingRow) stateCard(texts []placedText, more ...ingest.Sanitized) {
	if r.card == "" {
		return
	}
	for _, t := range texts {
		more = append(more, t.Body)
	}
	if r.keys = places.CardKeys(r.card, more...); len(r.keys) == 0 {
		r.keys = []places.Key{places.CardList}
	}
}

func touching(rows []waitingRow, k places.Key) []string {
	out := []string{}
	for _, r := range rows {
		if r.meets(k) {
			out = append(out, r.id)
		}
	}
	return out
}

// touched is the settings of a caller who does not pass: those that a row touches, taken from the
// rows and the library texts alone. Nothing is composed and nothing decided.
func (b *comparisonBody) touched(m standingMachine, rows []waitingRow) error {
	var library []places.Key
	for _, revision := range m.fragments {
		t, err := revisionText(revision, m.sources[revision])
		if isOverBounds(err) {
			continue // it names nothing, as a text that cannot be read
		}
		if err != nil {
			return err
		}
		library = append(library, namesOf(t)...)
	}
	found := map[places.Key]bool{}
	// An item's row touches the settings of the texts that it attaches and takes away.
	for _, r := range rows {
		if r.isItem() {
			for _, k := range r.keys {
				found[k] = true
			}
		}
	}
	// A row names the library's settings at or inside its own, and those that an item's row brings; a
	// block or a list around it does not replace it.
	library = slices.AppendSeq(library, maps.Keys(found))
	for _, r := range rows {
		if r.isItem() {
			continue
		}
		met := false
		for _, k := range library {
			if within(k, r.key) {
				found[k], met = true, true
			}
		}
		if !met {
			found[r.key] = true
		}
	}
	for _, k := range slices.SortedFunc(maps.Keys(found), places.Key.Compare) {
		b.Settings = append(b.Settings, comparisonSetting{configurationKey: configurationKey(k), Changes: touching(rows, k)})
	}
	return nil
}

// within reports whether k is the setting o or inside it.
func within(k, o places.Key) bool { return k.Meets(o) && len(k.Pointer) >= len(o.Pointer) }

// admitted is the change that a stored row makes, and whether the write would still take it: a row can
// be older than a rule of the write, and the cluster can have changed under it.
func admitted(r waitingRow, contract string, refs func() ([]places.Key, error), here func() error) (places.Change, bool, error) {
	c := places.Change{Act: places.Act(r.act), Key: r.key}
	if strings.Count(r.key.Pointer, "/") > ingest.MaxSteps || notBuiltChange(r.act, r.key.Document, r.key.Pointer) != "" {
		return c, false, nil
	}
	if _, ok := ingest.PointerTokens(r.key.Pointer); !ok {
		return c, false, nil
	}
	var value ingest.Unresolved
	if c.Act == places.ActSet {
		var err error
		if value, err = ingest.Read(strings.NewReader(r.text), ingest.MaxDocument); err != nil {
			return c, false, nil //nolint:nilerr // a text that the write would not take
		}
	}
	typed, err := admit(r.act, value, contract, r.key, refs, here)
	var no *refusal
	if errors.As(err, &no) {
		return c, false, nil
	}
	if c.Act == places.ActSet {
		c.Value = typed.Text
	}
	return c, err == nil, err
}

func (b *comparisonBody) doesNotFit(r waitingRow, message string) {
	if message == "" {
		what := strings.TrimSpace(r.key.Document + " " + r.key.Pointer)
		if r.card != "" {
			what = "card " + r.card
		}
		message = what + ": this change does not fit what the cluster holds now."
	}
	settings := []configurationKey{configurationKey(r.key)}
	if r.isItem() {
		settings = keysOf(r.keys)
	}
	b.Blocked = append(b.Blocked, comparisonBlocked{Kind: blockedDoesNotFit, Message: message, Settings: settings, Change: r.id})
}

// unread says why nothing is compared, and of which of the two readings.
func (b *comparisonBody) unread(reason, side string) error {
	b.Reason, b.Unreadable = reason, side
	return nil
}

// withChanges is the texts of a machine with the waiting changes in them: its own text edited, and
// after the stored ones an own text of all machines and of its role, where rows stand there. They
// never enter today's composition. written is the settings that rows wrote, by the position of the
// text that holds them, and applied the rows that are in the texts.
func (b *comparisonBody) withChanges(at places.Machine, stored []placedText, contract string, rows []waitingRow,
	refs func(place string) ([]places.Key, error)) (texts []placedText, written map[int][]places.Key, applied []waitingRow, ok bool, err error) {
	texts, written = slices.Clone(stored), map[int][]places.Key{}
	cards := &cardCheck{at: at, texts: stored}
	for _, stand := range []struct {
		row   string
		place places.Place
	}{{"machine", texts[0].At}, {"all", places.Place{Kind: places.All}}, {"worker", places.Place{Kind: places.Role, Name: "worker"}},
		{"controlplane", places.Place{Kind: places.Role, Name: "controlplane"}}} {
		var changes []places.Change
		var of []int // the rows of changes
		// The text that the rows of this place change: the own one that stands there, else an empty one.
		t, i := placedText{Text: places.Text{At: stand.place, Own: true, Keys: map[string]string{}}}, len(texts)
		var stands *ingest.Sanitized // its body, nil where the place has no own text
		if stand.row == "machine" {
			t, i = texts[0], 0
			stands = &stored[0].Body
		} else if n := slices.IndexFunc(texts, func(o placedText) bool { return o.Own && o.At == stand.place }); n > 0 {
			t, i = texts[n], n
			stands = &t.Body
		}
		for n, r := range rows {
			if r.place != stand.row || r.isItem() {
				continue
			}
			var c places.Change
			var fits bool
			if r.card != "" {
				c, fits, err = admittedCard(r, contract, cards)
			} else {
				c, fits, err = admitted(r, contract, func() ([]places.Key, error) { return refs(r.place) },
					func() error { return saysHere(stands, r.key) })
			}
			if err != nil {
				return nil, nil, nil, false, err
			}
			if !fits {
				b.doesNotFit(r, "")
				continue
			}
			changes, of = append(changes, c), append(of, n)
		}
		if len(changes) == 0 {
			continue
		}
		body, unfit, err := places.Edit(t.Body, changes)
		if errors.Is(err, places.ErrTooLong) {
			return nil, nil, nil, false, err
		}
		if err != nil {
			return nil, nil, nil, false, nil //nolint:nilerr // the text with the changes cannot be read
		}
		for _, m := range of {
			r := &rows[m]
			if n := slices.IndexFunc(unfit, func(u places.Unfit) bool {
				if u.Change.Card != nil {
					return u.Change.Card.Name == r.card
				}
				return r.card == "" && u.Change.Key == r.key
			}); n >= 0 {
				b.doesNotFit(*r, unfit[n].Reason)
				continue
			}
			r.in = []int{i}
			r.stateCard(stored, body)
			applied = append(applied, *r)
			if r.act != string(places.ActUnset) {
				written[i] = append(written[i], r.settingsOf()...)
			}
		}
		t.Body = body
		switch {
		case i < len(texts):
			texts[i] = t
		case len(body.Documents()) > 0:
			texts = append(texts, t)
		}
	}
	// The order in which the rows were listed, which is the order of the answer.
	slices.SortStableFunc(applied, func(a, b waitingRow) int { return strings.Compare(a.place, b.place) })
	return texts, written, applied, true, nil
}

func (b *comparisonBody) compare(m standingMachine, contract string, rows []waitingRow, items waitingItems,
	refs func(place string) ([]places.Key, error)) error {
	at, texts, err := storedTexts(m)
	if isOverBounds(err) { // as the configuration read answers it (§3.1.2)
		return b.unread(unreadText, unreadableStored)
	}
	if err != nil {
		return err
	}
	a, read, err := readTexts(at, texts)
	if err != nil {
		return err
	}
	for i := range rows {
		rows[i].stateCard(texts)
	}
	with, kept, added := items.apply(texts)
	// Where the items change the stored texts, those are read as the stored ones are: a new version in
	// the old one's position and what a detach leaves go on in today's order (persistence-api.md, "A
	// setting that today's order still decides").
	list := with[:len(with)-len(added)]
	// A version that loses one of its sources can stand further down, with none gone.
	base, reordered := read, len(kept) > 0 || !slices.EqualFunc(list, texts, func(a, b placedText) bool { return a.revision == b.revision })
	// Where the stored texts do not read, only what the items leave of them can: they are then read as
	// the stored ones were.
	unstored := read.unread
	if reordered && !items.overSize {
		if unstored == "" {
			base, err = readAsPlaces(at, list)
		} else {
			_, base, err = readTexts(at, list)
		}
		if err != nil {
			return err
		}
	}
	if unstored != "" && (base.unread != "" || !a.mark(0)) {
		return b.unread(unstored, unreadableStored)
	}
	// Where the changes then keep the result from being shown, such a machine is answered as without them.
	if unstored != "" {
		defer func() {
			if b.Unreadable == unreadableChanges {
				b.Reason, b.Unreadable = unstored, unreadableStored
			}
		}()
	}
	var stored []configurationSetting
	today := read.composed // of the stored texts, empty where they do not compose
	if unstored == "" {
		if stored, err = a.settings(read); err != nil {
			return err
		}
	} else {
		read, texts = base, list
	}
	for _, r := range items.refused {
		b.doesNotFit(*r, items.name(r.id)+": this change does not fit what the cluster holds now.")
	}
	if items.overSize {
		return b.unread(unreadText, unreadableChanges)
	}
	if base.unread != "" {
		return b.unread(base.unread, unreadableChanges)
	}
	// edit is withChanges over the texts with the items. done is that there are no such texts: err is then
	// the answer's.
	edit := func(into *comparisonBody, rows []waitingRow) (texts []placedText, written map[int][]places.Key, applied []waitingRow, done bool, err error) {
		texts, written, applied, ok, err := into.withChanges(at, with, contract, rows, refs)
		switch {
		case errors.Is(err, places.ErrTooLong):
			return nil, nil, nil, true, b.unread(unreadLarge, unreadableChanges)
		case err == nil && !ok:
			return nil, nil, nil, true, b.unread(unreadText, unreadableChanges)
		}
		return texts, written, applied, err != nil, err
	}
	edited, written, applied, done, err := edit(b, rows)
	if done {
		return err
	}
	// Today's order can decide a setting in the stored texts, or only in what the items leave of them.
	stoodAt, standsAt := read.opened(), base.opened()
	open := func(k places.Key) bool {
		_, stood := stoodAt(k)
		_, stands := standsAt(k)
		return stood || stands
	}
	clash, err := clashes(slices.Concat(texts, edited), open, rows)
	if err != nil {
		return b.unread(unreadText, unreadableChanges)
	}
	if len(clash) > 0 {
		if unstored != "" { // no stored side to list these settings with
			return b.unread(unstored, unreadableStored)
		}
		b.ordered(stored, rows, clash, open, read, base)
		return b.unread(unreadTodaysOrder, "")
	}
	hidden, err := places.At(texts[0].Text, a.marked[0])
	if err != nil {
		return b.unread(unreadText, unreadableStored)
	}
	next := placedAnswer{texts: edited, hidden: hidden, waiting: func(i int, k places.Key) bool {
		return kept[i] || added[i] || slices.ContainsFunc(written[i], func(w places.Key) bool { return within(k, w) })
	}}
	plain := make([]places.Text, len(edited))
	for i, t := range edited {
		plain[i] = t.Text
		if !next.markBy(i, ingest.SecretPathsPastDeletes) {
			return b.unread(unreadText, unreadableChanges)
		}
	}
	if next.marked[together], err = ingest.SecretPaths(base.composed.Text); err != nil {
		return err
	}
	decided, err := places.Decide(at, nil, plain)
	if err != nil {
		return b.unread(unreadText, unreadableChanges)
	}
	decided = decided.Lift()

	b.Blocked = append(b.Blocked, items.twoVersions(edited)...)
	for _, r := range items.rows {
		// Only a text that did not stand there: an attach of what stands changes none.
		if _, ok := items.attach[r.id]; ok && slices.ContainsFunc(r.in, func(i int) bool { return kept[i] || added[i] }) {
			applied = append(applied, *r)
		}
	}
	// The order of the list, which is the order of the answer and says which row a refusal names.
	nth := make(map[string]int, len(rows))
	for i, r := range rows {
		nth[r.id] = i
	}
	slices.SortFunc(applied, func(x, y waitingRow) int {
		return cmp.Or(strings.Compare(x.place, y.place), cmp.Compare(nth[x.id], nth[y.id]))
	})

	// A refusal that the stored places did not have, of its kind at its setting, blocks where a row
	// takes part in it, and where today's order did not decide the setting before. The rest goes on in
	// that order.
	type kind struct {
		key  places.Key
		rule places.Rule
	}
	had, openBefore := map[kind]bool{}, read.opened()
	if unstored == "" { // no stored places say what was refused before
		for _, f := range read.decided.Lift().Refusals {
			had[kind{f.Key, f.Rule}] = true
		}
	}
	taken, refused, held := next.moved(base.decided.Lift(), decided, kept, func(f places.Refusal) bool {
		_, ordered := openBefore(f.Key)
		return !had[kind{f.Key, f.Rule}] && (!ordered || partaking(f, applied) != "")
	})
	// What the rules refuse is known whatever an unset's reading and the read-back find.
	for _, k := range slices.SortedFunc(maps.Keys(refused), places.Key.Compare) {
		blocked := comparisonBlocked{Kind: blockedPlace, Message: strings.TrimSpace(k.Document+" "+k.Pointer) + ": " + refusedBy[refused[k].Rule],
			Settings: []configurationKey{configurationKey(k)}}
		blocked.Change = partaking(refused[k], applied)
		b.Blocked = append(b.Blocked, blocked)
	}
	would, openAt := base.result, base.opened()
	// An unset takes a value out of today's order. Where that order goes on deciding there, it is read
	// over the texts with the unsets alone, so that no other row's value gets in.
	var cleared []places.Key
	for _, r := range applied {
		if r.act == string(places.ActUnset) && r.place == "machine" {
			cleared = append(cleared, r.key)
		}
	}
	unset, met := map[places.Key]bool{}, places.SetOf(slices.Values(cleared))
	for k := range held {
		if met.Meets(k) {
			unset[k] = true
		}
	}
	if len(unset) > 0 {
		unsets := slices.DeleteFunc(slices.Clone(rows), func(r waitingRow) bool { return r.act != string(places.ActUnset) })
		// What has no place is said of the rows above.
		only, _, _, done, err := edit(new(comparisonBody), unsets)
		if done {
			return err
		}
		order, err := readAsPlaces(at, only[:len(list)])
		if err != nil {
			return err
		}
		if order.unread != "" {
			return b.unread(order.unread, unreadableChanges)
		}
		would = would.TakeAll(slices.Collect(maps.Keys(unset)), order.result)
		// Where the value is of that order, so is the text that it comes from.
		before, after := openAt, order.opened()
		openAt = func(k places.Key) (int, bool) {
			if atOrInside(unset, k) {
				return after(k)
			}
			return before(k)
		}
	}
	// A take of a setting takes what is inside it too: none is taken around a value that stays.
	for k, o := range winners(would) {
		if !o.Deletes() && atOrInside(held, k) {
			for b := range k.Blocks() {
				delete(taken, b)
			}
		}
	}
	would = would.TakeAll(slices.Collect(maps.Keys(taken)), decided)
	// What the rules refuse stands in no text: the rest is read back without it.
	rest := would
	rest.Refusals = nil
	got, reason := readBack(at, rest)
	if reason != "" {
		return b.unread(reason, unreadableChanges)
	}

	*b.Compared = unstored == ""
	if unstored != "" {
		// With no stored side there is nothing to differ from: each setting of the result is listed.
		b.Reason, b.Unreadable = unstored, unreadableStored
		read.today, reordered = places.Result{}, true
	}
	if err := b.settings(read, openAt, reordered, rows, stored, next, decided, would, got, taken, refused); err != nil {
		return err
	}
	if unstored != "" {
		for i := range b.Settings {
			b.Settings[i].Changed = nil
		}
		b.Settings = slices.DeleteFunc(b.Settings, func(s comparisonSetting) bool { return s.Would == nil && len(s.Changes) == 0 })
	}
	// Every side of what the machine would get names the profile that brings its text with the changes
	// at that text's place, also where the setting stays.
	brought := placedAnswer{texts: with}
	name := func(side *configurationSide) {
		for n := range with {
			if t := brought.text(n); !t.Own && t.Revision == side.Revision && t.Place == side.Place {
				side.Profile = t.Profile
				return
			}
		}
	}
	for i, s := range b.Settings {
		if s.Would == nil {
			continue
		}
		value := *s.Would // a setting that stays shares its sides with the stored value
		if value.From != nil {
			from := *value.From
			name(&from)
			value.From = &from
		}
		value.Beats, value.Same, value.Sides = slices.Clone(value.Beats), slices.Clone(value.Same), slices.Clone(value.Sides)
		for _, sides := range [][]configurationSide{value.Beats, value.Same, value.Sides} {
			for n := range sides {
				name(&sides[n])
			}
		}
		b.Settings[i].Would = &value
	}
	// A warning names a card by what a text of the machine says. Where one of them, stored or with the
	// changes, holds a secret as itself under a YAML anchor, that name can be the value: by an alias, as a
	// number, or written out of the alias by a change. Then no card is named.
	nameless := false
	for i, t := range a.texts {
		nameless = nameless || ingest.Anchored(t.Body, a.marked[i])
	}
	for i, t := range edited {
		nameless = nameless || ingest.Anchored(t.Body, next.marked[i])
	}
	b.warn(today, rest, nameless)
	return nil
}

// clashes is each setting that today's order decides and a row meets where one of texts writes a
// value and one a block or a setting inside one. A change there can take either, and what the other
// gives would be lost with it, so such a machine is not compared (persistence-api.md, "A setting that
// today's order still decides"). All that a text writes counts, also what the rules refuse in it.
// Nothing and an empty list are no value: many texts hold one. A delete gives neither a value nor a
// block, so what leaves out inside a value takes nothing.
func clashes(texts []placedText, open func(places.Key) bool, rows []waitingRow) ([]places.Key, error) {
	values, blocks := map[places.Key]bool{}, map[places.Key]bool{}
	read := map[string]bool{} // a text that no change touches stands in both lists
	for _, t := range texts {
		body := string(t.Body.Documents())
		if read[body] {
			continue
		}
		read[body] = true
		sides, err := places.Written(t.Text)
		if err != nil {
			return nil, err
		}
		for _, s := range sides {
			if s.Deletes() {
				continue
			}
			for b := range s.Key.Blocks() {
				blocks[b] = true
			}
			switch {
			case s.Node.Kind == yaml.MappingNode:
				blocks[s.Key] = true
			case s.Empty() || s.Node.Tag == "!!null":
			default:
				values[s.Key] = true
			}
		}
	}
	var out []places.Key
	for k := range values {
		if blocks[k] && open(k) && len(touching(rows, k)) > 0 {
			out = append(out, k)
		}
	}
	return out, nil
}

// ordered lists, for a machine that is not compared for today's order, the settings where the two stand
// (clash) and those that this order decides and a row meets, each with what is stored there and the
// rows that stand there. reads are the texts that open speaks of.
func (b *comparisonBody) ordered(stored []configurationSetting, rows []waitingRow, clash []places.Key, open func(places.Key) bool, reads ...readPlaces) {
	before, listed := map[places.Key]*comparedValue{}, map[places.Key]bool{}
	for _, k := range clash {
		listed[k] = true
	}
	for _, read := range reads {
		for k := range read.by {
			listed[k] = true
		}
	}
	for _, s := range stored {
		k := places.Key(s.configurationKey)
		before[k] = compared(s)
		if open(k) {
			listed[k] = true
		}
	}
	for _, k := range slices.SortedFunc(maps.Keys(listed), places.Key.Compare) {
		if at := touching(rows, k); len(at) > 0 {
			b.Settings = append(b.Settings, comparisonSetting{configurationKey: configurationKey(k), Stored: before[k], Changes: at})
		}
	}
}

// atOrInside is whether keys has k or a block that k is inside of.
func atOrInside(keys map[places.Key]bool, k places.Key) bool {
	for b := range k.Blocks() {
		if keys[b] {
			return true
		}
	}
	return keys[k]
}

// partaking is the first row whose own value, leave-out or attached text is a side of f, and a row that
// writes before one that leaves out, which can have lost and take no part. "" where no row is a side, as
// where a change removes what hid the refusal.
func partaking(f places.Refusal, rows []waitingRow) string {
	for _, deletes := range []bool{false, true} {
		for _, r := range rows {
			if r.act != string(places.ActUnset) && slices.ContainsFunc(f.Sides, func(s places.Side) bool {
				return s.Deletes() == deletes && slices.Contains(r.in, s.Text) && (r.isItem() || r.covers(s.Key))
			}) {
				return r.id
			}
		}
	}
	return ""
}

// moved is the settings at which the rules decide the texts with the changes otherwise than the
// stored ones, lose what the own text said, or give what a row wrote: there the stored result takes
// their decision, and nowhere else, so that a row that does not win moves nothing. A text at a position
// of kept is not one that a row wrote: today's order goes on deciding there. refused is the refusals of
// edited that blocks accepts, and held those of the others: what stands at or inside one of held is not
// taken, so that it destroys nothing that today's order gives. compare still drops the take of a block
// around a value that stays, which it knows only when it has read what an unset leaves there.
func (a placedAnswer) moved(stored, edited places.Result, kept map[int]bool, blocks func(places.Refusal) bool) (taken map[places.Key]bool, refused map[places.Key]places.Refusal, held map[places.Key]bool) {
	taken, refused, held = map[places.Key]bool{}, map[places.Key]places.Refusal{}, map[places.Key]bool{}
	was, is := winners(stored), winners(edited)
	// A block that holds settings is not taken by itself: that would take everything inside it.
	wasBlocks, isBlocks := holding(was), holding(is)
	block := func(k places.Key) bool { return wasBlocks[k] || isBlocks[k] }
	// The own text is the one stored text that a change edits. Where it was a source of a setting and is
	// none now, the setting takes the decision, also where the value reads the same.
	had, has := ownSources(stored), ownSources(edited)
	refusedNow := refusedAt(edited)
	// below is whether k is inside a value or a list of is, or inside a setting that the rules refuse with
	// the changes, where a delete takes nothing away, and none that goes puts anything back.
	below := func(k places.Key) bool {
		for b := range k.Blocks() {
			if _, ok := is[b]; ok {
				return true
			}
			if refusedNow[b] {
				return true
			}
		}
		return false
	}
	for k, s := range was {
		if o, ok := is[k]; (!ok && !(s.Deletes() && below(k)) || ok && (!s.Says(o) || had[k] && !has[k])) && !block(k) {
			taken[k] = true
		}
	}
	for k, s := range is {
		if _, ok := was[k]; (!ok || a.waiting(s.Text, s.Key) && !kept[s.Text]) && !(s.Deletes() && below(k)) && !block(k) {
			taken[k] = true
		}
	}
	// A setting that the stored places refused, and of which the changes leave nothing, has moved too.
	for _, f := range stored.Refusals {
		if o, ok := is[f.Key]; (!ok || o.Deletes()) && !refusedNow[f.Key] && !block(f.Key) {
			taken[f.Key] = true
		}
	}
	for _, f := range edited.Refusals {
		if blocks(f) {
			taken[f.Key], refused[f.Key] = true, f
		} else {
			held[f.Key] = true
		}
	}
	maps.DeleteFunc(taken, func(k places.Key, _ bool) bool { return atOrInside(held, k) })
	return taken, refused, held
}

// refusedAt is the keys that r refuses.
func refusedAt(r places.Result) map[places.Key]bool {
	out := make(map[places.Key]bool, len(r.Refusals))
	for _, f := range r.Refusals {
		out[f.Key] = true
	}
	return out
}

// ownSources is the settings of r that the own text, the first one, says something of.
func ownSources(r places.Result) map[places.Key]bool {
	out := map[places.Key]bool{}
	own := func(s places.Side) bool { return s.Text == 0 }
	for _, s := range r.Settings {
		if own(s.Winner) || slices.ContainsFunc(s.Beats, own) || slices.ContainsFunc(s.Same, own) {
			out[s.Key] = true
		}
	}
	return out
}

// holding is every key with a setting of all inside it. What is only left out there takes nothing
// away, so it makes a block of nothing: a value stays a value.
func holding(all map[places.Key]places.Side) map[places.Key]bool {
	out := map[places.Key]bool{}
	for k, s := range all {
		if s.Deletes() {
			continue
		}
		for b := range k.Blocks() {
			out[b] = true
		}
	}
	return out
}

func winners(r places.Result) map[places.Key]places.Side {
	out := make(map[places.Key]places.Side, len(r.Settings))
	for _, s := range r.Settings {
		out[s.Key] = s.Winner
	}
	return out
}

// readBack writes the result out, composes it alone and reads it again. got is what that says, and
// reason why it does not give what the result holds, "" where it does.
func readBack(at places.Machine, would places.Result) (got map[places.Key]places.Side, reason string) {
	now, reason := finished(at, would)
	if reason != "" {
		return nil, reason
	}
	// Talos can spell a value otherwise, as a number where it takes a text: such settings without the
	// rest show what Talos writes for them.
	if !gives(would, now, func(keys map[places.Key]bool) map[places.Key]places.Side {
		alone, reason := finished(at, would.Only(keys))
		if reason != "" {
			return nil
		}
		return winners(alone)
	}) {
		return nil, unreadDifferent
	}
	return winners(now), ""
}

// finished is what Talos makes of would, read again.
func finished(at places.Machine, would places.Result) (places.Result, string) {
	text, keys, err := would.WriteOut()
	if err != nil {
		return places.Result{}, unreadDifferent
	}
	var preview compile.Preview
	composed, err := preview.Compose([]compile.Part{{Text: text, Keys: keys}})
	if err != nil {
		return places.Result{}, unreadToday
	}
	now, err := places.Decide(at, nil, []places.Text{{Body: composed.Text, Keys: composed.Keys}})
	if err != nil {
		return places.Result{}, unreadDifferent
	}
	return now.Lift(), ""
}

// gives reports whether now, a finished text read again, says what would holds: every value of it,
// nothing where it leaves a setting out, and beside them no more than the empty lists and blocks that
// Talos writes. rendered is what Talos writes for some settings of would without the rest.
func gives(would, now places.Result, rendered func(map[places.Key]bool) map[places.Key]places.Side) bool {
	said, got := winners(would), winners(now)
	saidBlocks, gotBlocks := holding(said), holding(got)
	spelled := map[places.Key]bool{}
	for k, s := range said {
		if s.Deletes() || saidBlocks[k] {
			continue // a block is checked by what it holds
		}
		if o, ok := got[k]; ok && o.Says(s) || s.Empty() && gotBlocks[k] {
			continue
		}
		spelled[k] = true
	}
	if len(spelled) > 0 { // composed once, however many there are
		alone := rendered(spelled)
		if alone == nil {
			return false
		}
		// Talos can also write nothing for a value, as for an empty text.
		for k := range spelled {
			r, written := alone[k]
			if o, ok := got[k]; ok != written || ok && !o.Says(r) {
				return false
			}
		}
	}
	// Talos also writes an empty text for some settings that no text gives.
	for k, o := range got {
		if s, ok := said[k]; (!ok || s.Deletes()) && !gotBlocks[k] && !o.Empty() && !emptyText(o) {
			return false
		}
	}
	return true
}

// settings puts the two readings side by side, one entry for each setting of either, and one for a
// row that touches none of them. openAt says which text today's order takes a value from, of the stored
// texts with the items, and reordered that these can differ from the stored ones.
func (b *comparisonBody) settings(read readPlaces, openAt func(places.Key) (int, bool), reordered bool,
	rows []waitingRow, stored []configurationSetting,
	next placedAnswer, decided, would places.Result, got map[places.Key]places.Side, taken map[places.Key]bool,
	refused map[places.Key]places.Refusal) error {
	before := map[places.Key]*comparedValue{}
	keys := map[places.Key]bool{}
	for _, s := range stored {
		before[places.Key(s.configurationKey)], keys[places.Key(s.configurationKey)] = compared(s), true
	}
	has, is := winners(decided), winners(would)
	// What Talos writes for the stored result: what differs from it, and nothing else, is changed.
	today := winners(read.today)
	// An empty text that Talos writes by itself is nothing where the other side has nothing.
	dropUnsaid(today, winners(read.result), got)
	dropUnsaid(got, is, today)
	for k := range is {
		keys[k] = true
	}
	for k := range refused {
		keys[k] = true
	}
	around := holding(winners(read.result))
	maps.Copy(around, holding(is))
	for k := range refused {
		for b := range k.Blocks() {
			around[b] = true
		}
	}
	// A row that touches no setting has one of its own, and so has a block that a row writes. A card's row
	// has none, but its DHCPv4 document where that comes or goes.
	for _, r := range rows {
		if r.isItem() {
			continue // what it touches is a setting of a stored text or of an attached one
		}
		if r.card != "" {
			// A DHCPv4 document with nothing but its name says something by being there.
			k := places.Key{Document: "DHCPv4Config/" + r.card}
			_, was := today[k]
			if _, stands := got[k]; was != stands {
				keys[k] = true
			}
			continue
		}
		met := false
		for k := range keys {
			met = met || r.key.Meets(k)
		}
		if _, written := has[r.key]; !met || written || around[r.key] {
			keys[r.key] = true
		}
	}
	said, stays := decided.Sides(), holding(is)
	for _, k := range slices.SortedFunc(maps.Keys(keys), places.Key.Compare) {
		// A block around other settings says nothing by itself, unless a row or a refusal names it, or
		// a value that stood there goes.
		if _, ok := refused[k]; !ok && around[k] && !differs(today, got, k) && !slices.ContainsFunc(rows, func(r waitingRow) bool { return r.covers(k) }) {
			continue
		}
		out := comparisonSetting{configurationKey: configurationKey(k), Stored: before[k], Would: before[k], Changes: touching(rows, k)}
		gives, stands := is[k]
		// The empty block that a row writes beside other settings is not taken into the result, which
		// would take those settings with it. It is shown as the places give it.
		if win, says := has[k]; !stands && says && around[k] && win.Empty() {
			gives, stands = win, true
		}
		changed := false
		if f, ok := refused[k]; ok {
			sides, err := next.sides(decided, slices.Concat(f.Sides, f.Beside))
			if err != nil {
				return err
			}
			out.Would, changed = &comparedValue{DecidedBy: byUndecided, Sides: sides}, true
		} else if taken[k] || len(out.Changes) > 0 || reordered && differs(today, got, k) {
			changed = differs(today, got, k)
			var gets *places.Side
			if stands {
				gets = &gives
			}
			out.Would = nil
			win, says := has[k]
			var s configurationSetting
			var err error
			switch {
			// A block in which a value stays is not said to be left out.
			case says && (gets == nil && win.Deletes() && !stays[k] || gets != nil && win.Says(*gets)):
				n, _ := slices.BinarySearchFunc(decided.Settings, k, func(s places.Setting, k places.Key) int { return s.Key.Compare(k) })
				s, err = next.decided(decided, k, byPlace, win, slices.Concat(decided.Settings[n].Beats, decided.Settings[n].Same))
			// Where a place gives a value and the result has none, the setting reads as today's order leaves it.
			case gets != nil || says && !win.Deletes() && !stays[k]:
				i, ordered := openAt(k)
				if !ordered {
					i = together
				}
				s, err = next.today(decided, said(k), would, k, i, gets)
			default:
				b.Settings = append(b.Settings, out.with(changed))
				continue
			}
			if err != nil {
				return err
			}
			out.Would = compared(s)
		}
		b.Settings = append(b.Settings, out.with(changed))
	}
	return nil
}

// differs reports whether a machine gets another thing at k. Nothing, a delete and an empty list or
// block are the same to it, but for a DHCPv4 document: with nothing but its name it runs DHCP on its
// card.
func differs(was, is map[places.Key]places.Side, k places.Key) bool {
	a, stood := was[k]
	b, stands := is[k]
	document := k.Pointer == "" && strings.HasPrefix(k.Document, "DHCPv4Config/")
	stood, stands = stood && !a.Deletes() && (document || !a.Empty()), stands && !b.Deletes() && (document || !b.Empty())
	return stood != stands || stood && !a.Says(b)
}

func emptyText(s places.Side) bool {
	y, err := s.YAML()
	return err == nil && y == `""`
}

// dropUnsaid takes out of a composed text each empty text that said, what it was written from, does
// not give, where the other composed text has nothing.
func dropUnsaid(composed, said, other map[places.Key]places.Side) {
	for k, s := range composed {
		if _, ok := other[k]; ok {
			continue
		}
		if w, ok := said[k]; (!ok || w.Deletes()) && emptyText(s) {
			delete(composed, k)
		}
	}
}

var refusedBy = map[places.Rule]string{
	places.RuleDiffers:       "two equally strong texts give two values.",
	places.RuleListsDiffer:   "two places give two lists.",
	places.RuleDeletedAndSet: "one text leaves it out where another as strong sets it.",
	places.RuleValueAndBlock: "one text gives a value or a list where another gives settings inside it.",
}

func (s comparisonSetting) with(changed bool) comparisonSetting {
	s.Changed = &changed
	return s
}

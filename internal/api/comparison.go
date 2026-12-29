package api

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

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
)

// waitingRow is a row of a place that a machine is in.
type waitingRow struct {
	id, place, act, text string
	key                  places.Key
	revision             int64
	size                 int // bytes of the stored text, which is read only where it is compared
}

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
		body, err := comparisonOf(ctx, tx, q.cluster, all[0], may)
		return "", body, err
	})
}

func comparisonOf(ctx context.Context, tx *sql.Tx, cluster string, m standingMachine, may bool) (comparisonBody, error) {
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
	if !may {
		body.Withheld = true
		return body, body.touched(m, reaching)
	}
	body.Compared, body.Blocked, body.Refused = new(bool), []comparisonBlocked{}, []configurationFault{}
	for _, f := range m.faults {
		body.Refused = append(body.Refused, configurationFault{f.cause, f.profile, f.fragment, f.layer, f.revision, f.sources})
	}
	if m.importBase == "" {
		body.Reason = noBase
		return body, nil
	}
	total := 0
	for _, r := range reaching {
		total += r.size
	}
	if total > maxComparedText {
		return body, body.unread(unreadLarge, unreadableChanges)
	}
	if err := waitingTexts(ctx, tx, reaching); err != nil {
		return body, err
	}
	var contract string
	if err := tx.QueryRowContext(ctx, `SELECT contract FROM cluster WHERE id = $1`, cluster).Scan(&contract); err != nil {
		return body, err
	}
	return body, body.compare(m, contract, reaching)
}

func waitingRows(ctx context.Context, tx *sql.Tx, cluster, machine string) ([]waitingRow, error) {
	// By place and setting, not by time: the answer is the same in whatever order the rows were written.
	rows, err := tx.QueryContext(ctx, `SELECT id, place, act, coalesce(document, ''), coalesce(pointer, ''), octet_length(text), revision
		FROM waiting_change WHERE cluster = $1 AND (place <> 'machine' OR machine = $2)
		ORDER BY place, document, pointer, id`, cluster, machine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []waitingRow
	for rows.Next() {
		var r waitingRow
		if err := rows.Scan(&r.id, &r.place, &r.act, &r.key.Document, &r.key.Pointer, &r.size, &r.revision); err != nil {
			return nil, err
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

func touching(rows []waitingRow, k places.Key) []string {
	out := []string{}
	for _, r := range rows {
		if r.key.Meets(k) {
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
		if err != nil {
			return err
		}
		// The check of names of the configuration read: where a secret names a setting, no name is taken.
		if a := (placedAnswer{texts: []placedText{t}}); !a.mark(0) {
			continue
		}
		keys, err := places.Keys(t.Text)
		if err != nil {
			continue // a text that cannot be read as settings names none
		}
		library = append(library, keys...)
	}
	found := map[places.Key]bool{}
	// A row names the library's settings at or inside its own; a block or a list around it does not
	// replace it.
	for _, r := range rows {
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

// stillMakes is the change that a stored row makes, and whether it makes one: a row can be older
// than a rule of the write, and the cluster's Talos version can have changed under it.
func stillMakes(r waitingRow, contract string) (places.Change, bool, error) {
	c := places.Change{Act: places.Act(r.act), Key: r.key}
	if strings.Count(r.key.Pointer, "/") > ingest.MaxSteps {
		return c, false, nil
	}
	path, ok := ingest.PointerTokens(r.key.Pointer)
	if !ok {
		return c, false, nil
	}
	if c.Act == places.ActUnset {
		return c, true, nil // it adds no text, so there is nothing to decode
	}
	if _, rendered := compile.DecodeData[contract]; !rendered {
		return c, false, nil
	}
	decodes := func(doc []byte) (string, error) { return compile.Setting(contract, doc) }
	var typed ingest.Typed
	var err error
	switch c.Act {
	case places.ActSet:
		in, readErr := ingest.Read(strings.NewReader(r.text), ingest.MaxDocument)
		if readErr != nil {
			return c, false, nil //nolint:nilerr // a text that the write would not take
		}
		typed, err = ingest.Type(in, r.key.Document, path, decodes)
		c.Value = typed.Text
	case places.ActLeaveOut:
		typed, err = ingest.Untyped(r.key.Document, path, decodes)
	default: // attach and detach are not built
		return c, false, nil
	}
	return c, typed.Fault == "", err
}

func (b *comparisonBody) doesNotFit(r waitingRow, message string) {
	if message == "" {
		message = strings.TrimSpace(r.key.Document+" "+r.key.Pointer) + ": this change does not fit what the cluster holds now."
	}
	b.Blocked = append(b.Blocked, comparisonBlocked{Kind: blockedDoesNotFit, Message: message,
		Settings: []configurationKey{configurationKey(r.key)}, Change: r.id})
}

// unread says why nothing is compared, and of which of the two readings.
func (b *comparisonBody) unread(reason, side string) error {
	b.Reason, b.Unreadable = reason, side
	return nil
}

// withChanges is the texts of a machine with the waiting changes in them: its own text edited, and
// after the stored ones an own text of all machines and of its role, where rows stand there. They
// never enter today's composition. written is the settings that rows wrote, by the position of the
// text that holds them.
func (b *comparisonBody) withChanges(machine places.Machine, stored []placedText, contract string, rows []waitingRow) (
	texts []placedText, written map[int][]places.Key, ok bool, err error) {
	var secrets []places.Key
	for _, t := range stored {
		refs, err := places.References(t.Body)
		if err != nil {
			return nil, nil, false, err
		}
		secrets = append(secrets, refs...)
	}
	texts, written = slices.Clone(stored), map[int][]places.Key{}
	for _, at := range []struct {
		row   string
		place places.Place
	}{{"machine", texts[0].At}, {"all", places.Place{Kind: places.All}}, {"worker", places.Place{Kind: places.Role, Name: "worker"}},
		{"controlplane", places.Place{Kind: places.Role, Name: "controlplane"}}} {
		var changes []places.Change
		var of []waitingRow
		for _, r := range rows {
			if r.place != at.row {
				continue
			}
			c, fits, err := stillMakes(r, contract)
			if err != nil {
				return nil, nil, false, err
			}
			// The write's rule for a secret, over the texts of this machine: one can have been attached since.
			if !fits || slices.ContainsFunc(secrets, r.key.Meets) {
				b.doesNotFit(r, "")
				continue
			}
			changes, of = append(changes, c), append(of, r)
		}
		if len(changes) == 0 {
			continue
		}
		t, i := placedText{Text: places.Text{At: at.place, Own: true, Keys: map[string]string{}}}, len(texts)
		if at.row == "machine" {
			t, i = texts[0], 0
		}
		body, unfit, err := places.Edit(t.Body, changes)
		if err != nil {
			return nil, nil, false, nil //nolint:nilerr // the text with the changes cannot be read
		}
		for _, r := range of {
			n := slices.IndexFunc(unfit, func(u places.Unfit) bool { return u.Change.Key == r.key })
			switch {
			case n >= 0:
				b.doesNotFit(r, unfit[n].Reason)
			case r.act != string(places.ActUnset):
				written[i] = append(written[i], r.key)
			}
		}
		t.Body = body
		switch {
		case i == 0:
			texts[0] = t
		case len(body.Documents()) > 0:
			texts = append(texts, t)
		}
	}
	return texts, written, true, nil
}

func (b *comparisonBody) compare(m standingMachine, contract string, rows []waitingRow) error {
	at, texts, err := storedTexts(m)
	if err != nil {
		return err
	}
	a := placedAnswer{texts: texts}
	if _, ok := a.fragments(at); !ok || !a.mark(0) {
		return b.unread(unreadText, unreadableStored)
	}
	read, err := readAsPlaces(at, texts)
	if err != nil {
		return err
	}
	if read.unread != "" {
		return b.unread(read.unread, unreadableStored)
	}
	stored, err := a.settings(read)
	if err != nil {
		return err
	}

	edited, written, ok, err := b.withChanges(at, texts, contract, rows)
	if err != nil {
		return err
	}
	if !ok {
		return b.unread(unreadText, unreadableChanges)
	}
	hidden, err := places.At(texts[0].Text, a.marked[0])
	if err != nil {
		return b.unread(unreadText, unreadableStored)
	}
	next := placedAnswer{texts: edited, hidden: hidden, waiting: func(i int, k places.Key) bool {
		return slices.ContainsFunc(written[i], func(w places.Key) bool { return within(k, w) })
	}}
	plain := make([]places.Text, len(edited))
	for i, t := range edited {
		plain[i] = t.Text
		if !next.mark(i) {
			return b.unread(unreadText, unreadableChanges)
		}
	}
	next.marked[together] = a.marked[together]
	decided, err := places.Decide(at, nil, plain)
	if err != nil {
		return b.unread(unreadText, unreadableChanges)
	}
	decided = decided.Lift()

	taken, refused := next.moved(read.decided.Lift(), decided)
	would := read.result.TakeAll(slices.Collect(maps.Keys(taken)), decided)
	// What the rules refuse stands in no text: the rest is read back without it.
	rest := would
	rest.Refusals = nil
	if reason := readBack(at, rest); reason != "" {
		return b.unread(reason, unreadableChanges)
	}

	*b.Compared = true
	return b.settings(read, rows, stored, next, decided, would, taken, refused)
}

// moved is the settings at which the rules decide the texts with the changes otherwise than the
// stored ones, or give what a row wrote: there the stored result takes their decision, and nowhere
// else, so that a row that does not win moves nothing. refused is those of them that the rules
// refuse, also where the value that a row wrote is the one that stood there.
func (a placedAnswer) moved(stored, edited places.Result) (taken map[places.Key]bool, refused map[places.Key]places.Refusal) {
	taken, refused = map[places.Key]bool{}, map[places.Key]places.Refusal{}
	was, is := winners(stored), winners(edited)
	// A block that holds settings is not taken by itself: that would take everything inside it.
	wasBlocks, isBlocks := blocks(was), blocks(is)
	block := func(k places.Key) bool { return wasBlocks[k] || isBlocks[k] }
	for k, s := range was {
		if o, ok := is[k]; (!ok || !s.Says(o)) && !block(k) {
			taken[k] = true
		}
	}
	for k, s := range is {
		if _, ok := was[k]; (!ok || a.waiting(s.Text, s.Key)) && !block(k) {
			taken[k] = true
		}
	}
	same := func(x, y places.Refusal) bool {
		return x.Key == y.Key && x.Rule == y.Rule && len(x.Sides) == len(y.Sides) && !slices.ContainsFunc(x.Sides, func(s places.Side) bool {
			return !slices.ContainsFunc(y.Sides, func(o places.Side) bool { return o.Text == s.Text && o.Key == s.Key && o.Says(s) })
		})
	}
	for _, f := range edited.Refusals {
		if slices.ContainsFunc(f.Sides, func(s places.Side) bool { return a.waiting(s.Text, s.Key) }) ||
			!slices.ContainsFunc(stored.Refusals, func(o places.Refusal) bool { return same(f, o) }) {
			taken[f.Key], refused[f.Key] = true, f
		}
	}
	for _, f := range stored.Refusals {
		if !slices.ContainsFunc(edited.Refusals, func(o places.Refusal) bool { return same(f, o) }) {
			taken[f.Key] = true
		}
	}
	return taken, refused
}

// blocks is every key that has one of all inside it.
func blocks[V any](all map[places.Key]V) map[places.Key]bool {
	out := map[places.Key]bool{}
	for k := range all {
		for p := k.Pointer; p != ""; {
			p = p[:max(0, strings.LastIndexByte(p, '/'))]
			out[places.Key{Document: k.Document, Pointer: p}] = true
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

// readBack writes the result out, composes it alone and reads it again, and says why it does not give
// what it holds, "" where it does.
func readBack(at places.Machine, would places.Result) string {
	text, keys, err := would.WriteOut()
	if err != nil {
		return unreadDifferent
	}
	var preview compile.Preview
	composed, err := preview.Compose([]compile.Part{{Text: text, Keys: keys}})
	if err != nil {
		return unreadToday
	}
	now, err := places.Decide(at, nil, []places.Text{{Body: composed.Text, Keys: composed.Keys}})
	if err != nil {
		return unreadDifferent
	}
	if !gives(would, now.Lift()) {
		return unreadDifferent
	}
	return ""
}

// gives reports whether now, a finished text read again, says what would holds: every value of it,
// nothing where it leaves a setting out, and beside them no more than the empty lists and blocks that
// Talos writes.
func gives(would, now places.Result) bool {
	said, got := winners(would), winners(now)
	saidBlocks, gotBlocks := blocks(said), blocks(got)
	for k, s := range said {
		if s.Deletes() || saidBlocks[k] {
			continue // a block is checked by what it holds
		}
		if o, ok := got[k]; !(ok && o.Says(s)) && !(s.Empty() && gotBlocks[k]) {
			return false
		}
	}
	for k, o := range got {
		if s, ok := said[k]; (!ok || s.Deletes()) && !gotBlocks[k] && !o.Empty() {
			return false
		}
	}
	return true
}

// settings puts the two readings side by side, one entry for each setting of either, and one for a
// row that touches none of them.
func (b *comparisonBody) settings(read readPlaces, rows []waitingRow, stored []configurationSetting, next placedAnswer,
	decided, would places.Result, taken map[places.Key]bool, refused map[places.Key]places.Refusal) error {
	before := map[places.Key]*comparedValue{}
	keys := map[places.Key]bool{}
	for _, s := range stored {
		before[places.Key(s.configurationKey)], keys[places.Key(s.configurationKey)] = compared(s), true
	}
	has, is, was := winners(decided), winners(would), winners(read.result)
	for k := range is {
		keys[k] = true
	}
	for k := range refused {
		keys[k] = true
	}
	for _, r := range rows {
		met := false
		for k := range keys {
			met = met || r.key.Meets(k)
		}
		if !met {
			keys[r.key] = true
		}
	}
	around := blocks(keys)
	for _, k := range slices.SortedFunc(maps.Keys(keys), places.Key.Compare) {
		// A block around other settings says nothing by itself, unless a row or a refusal names it.
		if _, ok := refused[k]; !ok && around[k] && !slices.ContainsFunc(rows, func(r waitingRow) bool { return within(k, r.key) }) {
			continue
		}
		out := comparisonSetting{configurationKey: configurationKey(k), Stored: before[k], Would: before[k], Changes: touching(rows, k)}
		had, stood := was[k]
		gives, stands := is[k]
		changed := false
		if f, ok := refused[k]; ok {
			sides, err := next.sides(decided, slices.Concat(f.Sides, f.Beside))
			if err != nil {
				return err
			}
			out.Would, changed = &comparedValue{DecidedBy: byUndecided, Sides: sides}, true
		} else if taken[k] || len(out.Changes) > 0 {
			// What a machine gets differs: nothing and a delete are the same to it.
			gone, going := !stood || had.Deletes(), !stands || gives.Deletes()
			changed = gone != going || !gone && !had.Says(gives)
			var gets *places.Side
			if stands {
				gets = &gives
			}
			out.Would = nil
			i, open := read.openAt(k)
			win, says := has[k]
			var s configurationSetting
			var err error
			switch {
			case open && !taken[k]: // today's order still decides it
				s, err = next.today(decided, would, k, i, gets)
			case says && (gets == nil && win.Deletes() || gets != nil && win.Says(*gets)):
				n := slices.IndexFunc(decided.Settings, func(s places.Setting) bool { return s.Key == k })
				s, err = next.decided(decided, k, byPlace, win, slices.Concat(decided.Settings[n].Beats, decided.Settings[n].Same))
			case gets != nil:
				s, err = next.today(decided, would, k, together, gets)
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
	for _, k := range slices.SortedFunc(maps.Keys(refused), places.Key.Compare) {
		blocked := comparisonBlocked{Kind: blockedPlace, Message: strings.TrimSpace(k.Document+" "+k.Pointer) + ": " + refusedBy[refused[k].Rule],
			Settings: []configurationKey{configurationKey(k)}}
		if ids := touching(rows, k); len(ids) > 0 {
			blocked.Change = ids[0]
		}
		b.Blocked = append(b.Blocked, blocked)
	}
	return nil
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

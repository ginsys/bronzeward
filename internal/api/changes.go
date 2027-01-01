package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/provider"
)

// The changes that wait (persistence-api.md §3.7): one list for each cluster, which no publication,
// plan or release reads. This part writes the acts `set`, `unset` and `leave-out` of a setting that
// configures no network card, and `attach` and `detach` of a fragment (items.go); the list and Undo
// take a row of any act.

const (
	maxChangeDocument = 512
	maxChangePointer  = 1024
	maxChangeValue    = 64 << 10
	maxChanges        = 1000 // rows of one cluster
)

// cardKinds are the documents that configure a network card: a value for one waits for the address
// rules (§3.7 "Rules for typed values"), as do the old interface list's settings.
var cardKinds = []string{"LinkConfig", "BondConfig", "BridgeConfig", "DummyLinkConfig", "MacVLANConfig", "VLANConfig",
	"VRFConfig", "VXLANConfig", "VethConfig", "WireguardConfig", "DHCPv4Config", "DHCPv6Config", "Layer2VIPConfig",
	"HCloudVIPConfig", "EthernetConfig", "LinkAliasConfig"}

const cardList = "/machine/network/interfaces"

// ownText is §3.7's one fixed answer to a caller who does not pass, given before anything looks at
// a text.
func ownText() *refusal {
	return refuse(http.StatusForbidden, "forbidden", "You may not read this machine's own settings, so you cannot type here.").
		with("rule", "own-text")
}

type changeInput struct {
	Place        *string           `json:"place"`
	Machine      *string           `json:"machine"`
	Act          string            `json:"act"`
	Document     *string           `json:"document"`
	Pointer      *string           `json:"pointer"`
	Value        ingest.Unresolved `json:"value"`
	Card         *string           `json:"card"`
	Addresses    *[]string         `json:"addresses"`
	Gateways     textList          `json:"gateways"`
	DHCP         *bool             `json:"dhcp"`
	Was          *cardSeen         `json:"was"`
	Fragment     *string           `json:"fragment"`
	Profile      *string           `json:"profile"`
	Revision     *string           `json:"revision"`
	BaseRevision *int64            `json:"baseRevision"`
}

// document is the document that the body names, "" for none.
func (in *changeInput) document() string {
	if in.Document == nil {
		return ""
	}
	return *in.Document
}

func (in *changeInput) check(*API) error {
	switch {
	case (in.Place == nil) == (in.Machine == nil):
		return errors.New("exactly one of place and machine is given")
	case in.Place != nil && !slices.Contains([]string{"all", "controlplane", "worker"}, *in.Place):
		return errors.New("place is all, controlplane or worker")
	case in.Machine != nil && id.MustHave(*in.Machine, id.Machine) != nil:
		return errors.New("machine is a machine's identifier")
	case !slices.Contains([]string{"set", "unset", "leave-out", "attach", "detach"}, in.Act):
		return errors.New("act is set, unset, leave-out, attach or detach")
	case in.BaseRevision != nil && *in.BaseRevision < 1:
		return errors.New("baseRevision is a change's revision")
	case len(in.document()) > maxChangeDocument, in.Value.Size() > maxChangeValue,
		in.Pointer != nil && (len(*in.Pointer) > maxChangePointer || strings.Count(*in.Pointer, "/") > ingest.MaxSteps):
		return refuse(http.StatusUnprocessableEntity, "validation-failed", fmt.Sprintf(
			"a document is at most %d bytes, a pointer %d bytes and %d steps, and a value %d bytes",
			maxChangeDocument, maxChangePointer, ingest.MaxSteps, maxChangeValue)).
			with("rule", "too-long")
	case in.Fragment != nil || in.Profile != nil || in.Revision != nil || in.Act == "attach" || in.Act == "detach":
		return in.checkItem()
	case in.Card != nil:
		return in.checkCard()
	case in.Addresses != nil || in.Gateways != nil || in.DHCP != nil || in.Was != nil:
		return errors.New("addresses, gateways, dhcp and was are given with card only")
	case in.Act == "set" && in.Value.Size() == 0:
		return errors.New("value is required")
	case in.Act != "set" && in.Value.Size() > 0:
		return errors.New("value is given with set only")
	case in.Pointer == nil:
		return errors.New("pointer is required")
	case !utf8.ValidString(in.document()) || strings.ContainsFunc(in.document(), isControl):
		return errors.New("document is Kind or Kind/name, or empty")
	}
	// An empty name would be a second spelling of the document that has none.
	if kind, name, named := strings.Cut(in.document(), "/"); named && (kind == "" || name == "") {
		return errors.New("document is Kind or Kind/name, or empty")
	}
	if _, ok := ingest.PointerTokens(*in.Pointer); !ok || strings.ContainsFunc(*in.Pointer, isControl) {
		return errors.New("pointer is a JSON pointer")
	}
	return nil
}

// at is the place of a checked write, and its machine, "" for a wider place.
func (in *changeInput) at() (place, machine string) {
	if in.Machine != nil {
		return "machine", *in.Machine
	}
	return *in.Place, ""
}

// keyedDigest covers the value, which can hold a secret (§7.1); an act with no value has none.
func (in *changeInput) keyedDigest(ctx context.Context, h ingest.HMAC, material []byte, version int) (provider.Digest, error) {
	if in.Value.Size() == 0 {
		return ingest.FingerprintRequest(ctx, h, material, version)
	}
	return ingest.Fingerprint(ctx, h, material, in.Value, version)
}

func changeWrite() effectRoute {
	return effectRoute{action: "change.set", input: func() input { return &changeInput{} }, effect: writeChange,
		replayGuard: guardChangeReplay, keyed: "value"}
}

func changeUndo() effectRoute {
	return effectRoute{action: "change.undo", input: func() input { return &noBody{} }, effect: undoChange, base: id.Change}
}

// changeBody is a row as the list gives it to one caller.
type changeBody struct {
	ID           string  `json:"id"`
	Place        string  `json:"place"`
	Machine      string  `json:"machine,omitempty"`
	Act          string  `json:"act"`
	Document     *string `json:"document,omitempty"`
	Pointer      *string `json:"pointer,omitempty"`
	Card         *string `json:"card,omitempty"`
	Fragment     *string `json:"fragment,omitempty"`
	Profile      *string `json:"profile,omitempty"`
	ItemRevision *string `json:"itemRevision,omitempty"`
	Value        *string `json:"value,omitempty"`
	// ItemName and ItemRevisionNumber name the fragment or profile, and the revision that attach names.
	ItemName           *string   `json:"itemName,omitempty"`
	ItemRevisionNumber *int      `json:"itemRevisionNumber,omitempty"`
	Addresses          *[]string `json:"addresses,omitempty"`
	Gateways           *[]string `json:"gateways,omitempty"`
	DHCP               *bool     `json:"dhcp,omitempty"`
	Author             string    `json:"author"`
	At                 time.Time `json:"at"`
	Revision           int64     `json:"revision"`
}

const selectChange = `SELECT id, place, coalesce(machine, ''), act, document, pointer, card, fragment, profile, item_revision,
	text, author, at, revision,
	coalesce((SELECT name FROM fragment WHERE id = waiting_change.fragment),
		(SELECT name FROM profile WHERE id = waiting_change.profile)),
	coalesce((SELECT number FROM fragment_revision WHERE id = waiting_change.item_revision),
		(SELECT number FROM profile_revision WHERE id = waiting_change.item_revision))
	FROM waiting_change`

// scanChange reads a row of selectChange with its value, which the caller drops for a reader who
// may not have it.
func scanChange(r interface{ Scan(...any) error }) (changeBody, error) {
	var b changeBody
	var value string
	err := r.Scan(&b.ID, &b.Place, &b.Machine, &b.Act, &b.Document, &b.Pointer, &b.Card, &b.Fragment, &b.Profile,
		&b.ItemRevision, &value, &b.Author, &b.At, &b.Revision, &b.ItemName, &b.ItemRevisionNumber)
	if b.Act == "set" {
		b.typed(value)
	}
	b.At = b.At.UTC()
	return b, err
}

// changeAct is what an act records of a change (§10.5): the place, the act and the target.
type changeAct struct {
	Act      string  `json:"act"`
	Place    string  `json:"place"`
	Machine  string  `json:"machine,omitempty"`
	Document *string `json:"document,omitempty"`
	Pointer  *string `json:"pointer,omitempty"`
	Card     *string `json:"card,omitempty"`
	Fragment *string `json:"fragment,omitempty"`
	Profile  *string `json:"profile,omitempty"`
}

func actOf(b changeBody) *changeAct {
	return &changeAct{Act: b.Act, Place: b.Place, Machine: b.Machine, Document: b.Document, Pointer: b.Pointer,
		Card: b.Card, Fragment: b.Fragment, Profile: b.Profile}
}

// lockChanges takes the next number of the cluster's counter and with it the cluster's row, which
// orders the writes of one list (§5 rule 5): every read of the list after it sees the writes before.
// A refused write rolls the number back unseen.
func lockChanges(ctx context.Context, tx *sql.Tx, cluster string) (revision int64, contract string, err error) {
	err = tx.QueryRowContext(ctx, `UPDATE cluster SET change_counter = change_counter + 1 WHERE id = $1
		RETURNING change_counter, contract`, cluster).Scan(&revision, &contract)
	if errors.Is(err, sql.ErrNoRows) {
		err = refuse(http.StatusNotFound, "not-found", "no such cluster")
	}
	return revision, contract, err
}

// importBaseOf is the import base in use of a machine of the cluster, "" for none, and sql.ErrNoRows
// for a machine that is not there.
func importBaseOf(ctx context.Context, db querier, cluster, machine string) (rev string, err error) {
	err = db.QueryRowContext(ctx, `SELECT coalesce(`+importBaseInUse+`, '') FROM machine m
		LEFT JOIN machine_state st ON st.machine = m.id`+importBaseJoins+`
		WHERE m.cluster = $2 AND m.id = $3`, "", cluster, machine).Scan(&rev)
	return rev, err
}

// authorHere reports a person with `author` on the cluster.
func authorHere(q *request, cluster string) bool {
	held := q.principal.RolesOn(cluster)
	return q.principal.Kind == auth.Human &&
		slices.ContainsFunc(atLeast(auth.Author), func(r auth.Role) bool { return slices.Contains(held, r) })
}

// passes is §3.7's caller who passes, for the import base revision rev, "" where there is nothing
// to read: a person with `author` on the cluster who passes every check of the document's read.
func passes(ctx context.Context, db querier, q *request, cluster, rev string) (bool, error) {
	if !authorHere(q, cluster) {
		return false, nil
	}
	if rev == "" {
		return true, nil
	}
	err := checkImportBaseRead(ctx, db, q, rev)
	var ref *refusal
	if errors.As(err, &ref) {
		return false, nil
	}
	return err == nil, err
}

// passesFor is passes for a machine of the cluster, false for one that is not there.
func passesFor(ctx context.Context, db querier, q *request, cluster, machine string) (bool, error) {
	rev, err := importBaseOf(ctx, db, cluster, machine)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return passes(ctx, db, q, cluster, rev)
}

// guardChangeReplay refuses a repeat of a write at a machine by a caller who no longer passes: the
// stored answer holds the value (RULING-20261228-1157-291). The answer of attach and detach holds
// none.
func guardChangeReplay(ctx context.Context, db rowsQuerier, q *request) error {
	in := q.input.(*changeInput)
	_, machine := in.at()
	if machine == "" || in.Act == "attach" || in.Act == "detach" {
		return nil
	}
	ok, err := passesFor(ctx, db, q, q.r.PathValue("id"), machine)
	if err != nil {
		return err
	}
	if !ok {
		return ownText()
	}
	return nil
}

// writeChange is POST /clusters/{id}/changes. Its refusals answer in §3.7's order, and a refused
// write leaves nothing.
func writeChange(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	in, cluster := q.input.(*changeInput), q.r.PathValue("id")
	place, machine := in.at()
	// The machines whose texts the write reads are held, then their states, before the cluster's row (§5
	// rule 5): a hide locks a machine's row and a publication every state of the cluster, so what the
	// statements below read is of one state. They are not joined to these: a locking read that waited
	// checks only the locked row again.
	for _, lock := range []string{
		`SELECT FROM machine WHERE cluster = $1 AND ($2 = '' OR id = $2) ORDER BY id FOR SHARE`,
		`SELECT FROM machine_state s JOIN machine m ON m.id = s.machine
			WHERE m.cluster = $1 AND ($2 = '' OR m.id = $2) ORDER BY s.machine FOR SHARE OF s`,
	} {
		if _, err := tx.ExecContext(ctx, lock, cluster, machine); err != nil {
			return result{}, err
		}
	}
	revision, contract, err := lockChanges(ctx, tx, cluster)
	if err != nil {
		return result{}, err
	}
	var base string
	if machine != "" {
		base, err = importBaseOf(ctx, tx, cluster, machine)
		if errors.Is(err, sql.ErrNoRows) {
			return result{}, refuse(http.StatusNotFound, "not-found", "no such machine in this cluster")
		}
		if err != nil {
			return result{}, err
		}
	}
	if in.Act == "attach" || in.Act == "detach" {
		return writeItem(ctx, tx, q, in, cluster, place, machine, revision)
	}
	var pointer string
	if in.Pointer != nil {
		pointer = *in.Pointer
	}
	document := in.document()
	if in.Card != nil {
		if err := notBuiltCard(in); err != nil {
			return result{}, err
		}
	} else if what := notBuiltChange(in.Act, document, pointer); what != "" {
		return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed", what).with("rule", "not-built")
	}
	if machine != "" {
		ok, err := passes(ctx, tx, q, cluster, base)
		if err != nil {
			return result{}, err
		}
		if !ok {
			return result{}, ownText()
		}
	}
	if in.Card != nil {
		return writeCard(ctx, tx, q, in, cluster, machine, contract, revision)
	}
	target := places.Key{Document: document, Pointer: pointer}
	held, err := heldAt(ctx, tx, cluster, place, machine, target)
	if err != nil {
		return result{}, err
	}
	if err := unmoved(held.same, in.BaseRevision); err != nil {
		return result{}, err
	}
	if held.other != "" {
		return result{}, refuse(http.StatusConflict, "conflict", "a change that waits holds this setting or is inside it; undo it first").
			with("rule", "overlaps").with("change", held.other)
	}
	typed, err := admit(in.Act, in.Value, contract, target,
		func() ([]places.Key, error) { return referencesAt(ctx, tx, q, cluster, place, machine) },
		func() error { return somethingHere(ctx, tx, cluster, base, target) })
	if err != nil {
		return result{}, err
	}

	b := changeBody{Place: place, Machine: machine, Act: in.Act, Document: &document, Pointer: &pointer,
		Author: q.principal.ID, Revision: revision}
	// At a wider place only a person with `author` reads a value; at a machine the writer passed.
	if in.Act == "set" && (machine != "" || authorHere(q, cluster)) {
		b.Value = &typed.Text
	}
	return storeChange(ctx, tx, cluster, held.same, b, typed.Text)
}

// notBuiltChange says what of a change is not built yet, "" for none.
func notBuiltChange(act, document, pointer string) string {
	kind, _, _ := strings.Cut(document, "/")
	// The block that holds the old interface list takes a value only when it is empty, and goes
	// with the list otherwise.
	if slices.Contains(cardKinds, kind) || document == "" && (pointer == cardList ||
		strings.HasPrefix(pointer, cardList+"/") || act != "set" && pointer == "/machine/network") {
		return "a network card is not configured here yet"
	}
	return ""
}

// admit judges whether act may stand at target with value, for the write and for the comparison, in
// the write's order of refusals: a *refusal says that it may not. refs gives what holds a reference in
// a text of the change's place, and here refuses where the place's own text says nothing.
func admit(act string, value ingest.Unresolved, contract string, target places.Key,
	refs func() ([]places.Key, error), here func() error) (ingest.Typed, error) {
	pointer := target.Pointer
	no := func(rule, message string) (ingest.Typed, error) {
		return ingest.Typed{}, refuse(http.StatusUnprocessableEntity, "validation-failed", message).with("rule", rule)
	}
	if target.Document == "" && (pointer == "" || pointer == "/machine" || pointer == "/machine/type") {
		return no("role-not-here", "A machine's role is not changed here.")
	}
	path, _ := ingest.PointerTokens(pointer) // the caller has read it
	_, rendered := compile.DecodeData[contract]
	decodes := func(doc []byte) (string, error) {
		if !rendered {
			return "", nil
		}
		return compile.Setting(contract, doc)
	}
	var typed ingest.Typed
	var err error
	switch act {
	case "set":
		typed, err = ingest.Type(value, target.Document, path, decodes)
	case "leave-out":
		typed, err = ingest.Untyped(target.Document, path, decodes)
	default: // unset adds no text, so there is nothing to decode
		typed, err = ingest.Untyped(target.Document, path, func([]byte) (string, error) { return "", nil })
	}
	if err != nil {
		return ingest.Typed{}, err
	}
	// For a version this build does not render, no stored text is read.
	secret := typed.Fault == ingest.TypedSecret
	if !secret && rendered {
		// A reference that was found wins over the refusal that can come with the keys.
		held, err := refs()
		secret = slices.ContainsFunc(held, target.Meets)
		if !secret && err != nil {
			return ingest.Typed{}, err
		}
	}
	if secret {
		return no(string(ingest.TypedSecret), "Passwords and keys cannot be typed here yet.")
	}
	if act == "unset" && rendered {
		if err := here(); err != nil {
			return ingest.Typed{}, err
		}
	}
	switch {
	case typed.Fault == ingest.TypedNotASetting:
		return ingest.Typed{}, refuse(http.StatusUnprocessableEntity, "validation-failed", "Type the value itself.").
			with("rule", string(typed.Fault)).with("path", pointer)
	case typed.Fault == ingest.TypedTooLarge:
		return ingest.Typed{}, refuse(http.StatusUnprocessableEntity, "validation-failed",
			"This value is too large to be kept at this place.").
			with("rule", string(typed.Fault)).with("path", pointer)
	case !rendered: // nothing decodes the value
		return no(string(compile.RuleContract), "This build cannot check values for this cluster's Talos version.")
	case typed.Fault == ingest.TypedNotDecodable:
		reason := typed.Reason
		if reason == "" {
			reason = "Talos cannot read this value."
		}
		return no(string(typed.Fault), reason)
	}
	return typed, nil
}

// heldChanges are the rows of one place and document that meet a setting.
type heldChanges struct {
	same  *changeBody // the row of the setting itself
	other string      // a row of a setting that holds it, or is held by it
}

func heldAt(ctx context.Context, tx *sql.Tx, cluster, place, machine string, target places.Key) (heldChanges, error) {
	var out heldChanges
	// Not the values: a full list holds megabytes of them, and this runs under the cluster's lock.
	rows, err := tx.QueryContext(ctx, `SELECT id, pointer, author, at, revision FROM waiting_change
		WHERE cluster = $1 AND place = $2 AND coalesce(machine, '') = $3 AND document = $4 AND pointer IS NOT NULL
		ORDER BY revision`, cluster, place, machine, target.Document)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var b changeBody
		var pointer string
		if err := rows.Scan(&b.ID, &pointer, &b.Author, &b.At, &b.Revision); err != nil {
			return out, err
		}
		b.At = b.At.UTC()
		switch {
		case pointer == target.Pointer:
			out.same = &b
		case out.other == "" && target.Meets(places.Key{Document: target.Document, Pointer: pointer}):
			out.other = b.ID
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return out, err
	}
	// A card of the machine holds the old list, which is in the document of no name.
	if out.other != "" || machine == "" || target.Document != "" || !places.CardList.Meets(target) {
		return out, nil
	}
	err = tx.QueryRowContext(ctx, `SELECT id FROM waiting_change WHERE cluster = $1 AND machine = $2 AND card IS NOT NULL
		ORDER BY revision LIMIT 1`, cluster, machine).Scan(&out.other)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return out, err
}

// unmoved is §3.7's stale-base: base is the revision of the row that is there now, and none is given
// where there is none. The answer names the row, never its value.
func unmoved(row *changeBody, base *int64) error {
	if row == nil && base == nil || row != nil && base != nil && *base == row.Revision {
		return nil
	}
	ref := refuse(http.StatusConflict, "conflict", "the change at this place and target is not the one you saw; read the list again").
		with("rule", "stale-base")
	if row != nil {
		ref = ref.with("change", row.ID).with("revision", row.Revision).with("author", row.Author).with("at", row.At)
	}
	return ref
}

// somethingHere is §3.7's nothing-here: the place's stored own text says something at or inside
// target. base is the import base in use of the machine, "" for none and for a wider place, which has
// no stored text of its own. A text that cannot be read as settings refuses nothing: the comparison
// is to tell why it cannot.
func somethingHere(ctx context.Context, tx *sql.Tx, cluster, base string, target places.Key) error {
	if base == "" {
		return saysHere(nil, target)
	}
	r := &snapshotReader{ctx: ctx, tx: tx, j: publishJob{cluster: cluster}}
	sources, err := r.readSources([]snapshotMachine{{importBase: base}})
	if err != nil {
		return err
	}
	body, err := ingest.Stored(sources[base].document, sources[base].declarations)
	if err != nil {
		return fmt.Errorf("source %s: %w", base, err)
	}
	return saysHere(&body, target)
}

// saysHere is somethingHere for a stored own text that is read, nil for none.
func saysHere(body *ingest.Sanitized, target places.Key) error {
	under := ""
	if body != nil {
		says, block, err := places.Says(*body, target)
		if err != nil || says {
			return nil //nolint:nilerr // see somethingHere
		}
		under = block
	}
	message := "This place says nothing of its own here."
	if under != "" {
		message = "This place leaves out " + under + " as a whole. Take that out first."
	}
	return refuse(http.StatusConflict, "conflict", message).with("rule", "nothing-here")
}

// referencesAt is what holds a reference in a text that counts for a machine of the place: every
// attached fragment, those that a waiting row attaches included, and every import base for which the
// caller passes, never another.
func referencesAt(ctx context.Context, tx *sql.Tx, q *request, cluster, place, machine string) ([]places.Key, error) {
	_, sources, err := sourcesAt(ctx, tx, q, cluster, place, machine)
	if err != nil {
		return nil, err
	}
	r, _, roles, err := clusterRoles(ctx, tx, cluster)
	if err != nil {
		return nil, err
	}
	attached, err := attachedAt(ctx, tx, cluster, place, machine, roles)
	if err != nil {
		return nil, err
	}
	var out []places.Key
	var over *ingest.Refusal
	look := func(sources map[string]storedSource) error {
		bodies, tooBig, err := storedSources(sources)
		if err != nil {
			return err
		}
		over = cmp.Or(over, tooBig)
		for _, revision := range slices.Sorted(maps.Keys(bodies)) {
			refs, err := places.References(bodies[revision])
			if err != nil {
				return fmt.Errorf("source %s: %w", revision, err)
			}
			out = append(out, refs...)
		}
		return nil
	}
	if err := look(sources); err != nil {
		return nil, err
	}
	// One attached text at a time, so that one is in memory: the list can bring 1,000 of them.
	for _, revision := range slices.Compact(attached) {
		if _, read := sources[revision]; read {
			continue
		}
		more, err := r.readRevisions([]string{revision})
		if err != nil {
			return nil, err
		}
		if err := look(more); err != nil {
			return nil, err
		}
	}
	if over != nil {
		return out, textOverBound(over)
	}
	return out, nil
}

// sourcesAt are the machines of the place, each with its attached fragments and with its import base
// where the caller passes for it, and the texts of those.
func sourcesAt(ctx context.Context, tx *sql.Tx, q *request, cluster, place, machine string) ([]snapshotMachine, map[string]storedSource, error) {
	r := &snapshotReader{ctx: ctx, tx: tx, j: publishJob{cluster: cluster}}
	if err := r.readStates(); err != nil {
		return nil, nil, err
	}
	machines, err := r.clusterMachines()
	if err != nil {
		return nil, nil, err
	}
	machines = slices.DeleteFunc(machines, func(m snapshotMachine) bool {
		switch place {
		case "all":
			return false
		case "machine":
			return m.machine != machine
		}
		return m.role != place
	})
	for i := range machines {
		machines[i].assignment = r.states["assignment"][machines[i].machine].revision
	}
	sel, _, err := r.loadSelections(machines)
	if err != nil {
		return nil, nil, err
	}
	for i := range machines {
		m := &machines[i]
		m.fragments = slices.DeleteFunc(sel.compose(r, m.assignment), func(frv string) bool { return frv == "" })
		if m.importBase == "" {
			continue
		}
		ok, err := passes(ctx, tx, q, cluster, m.importBase)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			m.importBase = ""
		}
	}
	sources, err := r.readSources(machines)
	return machines, sources, err
}

// storedSources reads every text, in one order, so that the answer is the same every time: over is the
// first one over a bound, which is left out.
func storedSources(sources map[string]storedSource) (bodies map[string]ingest.Sanitized, over *ingest.Refusal, err error) {
	bodies = map[string]ingest.Sanitized{}
	for _, revision := range slices.Sorted(maps.Keys(sources)) {
		s := sources[revision]
		body, err := ingest.Stored(s.document, s.declarations)
		if r, ok := ingest.OverBounds(err); ok {
			over = cmp.Or(over, r)
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("source %s: %w", revision, err)
		}
		bodies[revision] = body
	}
	return bodies, over, nil
}

// textOverBound refuses a write that cannot look at a stored text. The source is not named: this route
// names none, and the caller may not read every one.
func textOverBound(over *ingest.Refusal) *refusal {
	return refuse(http.StatusUnprocessableEntity, "validation-failed",
		"A stored text that counts here is too large or too deeply nested to be read, so this change cannot be checked.").
		with("rule", string(over.Rule))
}

// undoChange is DELETE /clusters/{id}/changes/{change}: the row goes, whoever wrote it.
func undoChange(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	cluster, change := q.r.PathValue("id"), q.r.PathValue("change")
	if _, _, err := lockChanges(ctx, tx, cluster); err != nil {
		return result{}, err
	}
	b, err := scanChange(tx.QueryRowContext(ctx, selectChange+` WHERE id = $1 AND cluster = $2`, change, cluster))
	if errors.Is(err, sql.ErrNoRows) {
		return result{}, refuse(http.StatusNotFound, "not-found", "no such change")
	}
	if err != nil {
		return result{}, err
	}
	var base *int64
	if n, err := strconv.ParseInt(q.r.URL.Query().Get(baseQuery), 10, 64); err == nil {
		base = &n
	}
	if err := unmoved(&b, base); err != nil {
		return result{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM waiting_change WHERE id = $1`, b.ID); err != nil {
		return result{}, err
	}
	return result{status: http.StatusNoContent, subjects: []string{cluster, b.ID}, change: actOf(b)}, nil
}

// listChanges is GET /clusters/{id}/changes, oldest first. A value goes to a caller who may read
// it: at a machine one who passes, at a wider place a person with `author`.
func listChanges(a *API, w http.ResponseWriter, q *request) {
	cluster := q.r.PathValue("id")
	// One state for the rows and for who may read their values.
	readInOn(readSnapshot, a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		if err := clusterExists(ctx, tx, cluster); err != nil {
			return "", nil, err
		}
		limit, after, ref := pageSeq(q)
		if ref != nil {
			return "", nil, ref
		}
		out, err := pageRows(ctx, tx, q, limit, after, selectChange+` WHERE revision > $1::bigint AND cluster = $3 ORDER BY revision LIMIT $2`,
			func(r *sql.Rows) (changeBody, string, error) {
				b, err := scanChange(r)
				return b, strconv.FormatInt(b.Revision, 10), err
			}, cluster)
		if err != nil {
			return "", nil, err
		}
		may := map[string]bool{"": authorHere(q, cluster)} // by machine, "" for a wider place
		for i := range out.Items {
			m := out.Items[i].Machine
			ok, seen := may[m]
			if !seen {
				if ok, err = passesFor(ctx, tx, q, cluster, m); err != nil {
					return "", nil, err
				}
				may[m] = ok
			}
			if !ok {
				out.Items[i].hide()
			}
		}
		return "", out, nil
	})
}

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// A library profile saved with no draft and no cluster (persistence-api.md §3.1.3, "A profile"): its
// pins are revisions of library fragments, and no two of its fragments speak of one setting.

// maxProfileText bounds the pinned texts of one profile together: the check reads them all at once.
const maxProfileText = 4 << 20

type libraryProfileInput struct {
	Fragments    []string   `json:"fragments"`
	BaseRevision baseMember `json:"baseRevision"`

	names []string // each pin's fragment, in the order of Fragments, set by prepare
}

func (in *libraryProfileInput) check(*API) error {
	if err := checkPins(in.Fragments); err != nil {
		return err
	}
	return in.BaseRevision.check(id.ProfileRevision)
}

// prepareLibraryProfile reads the pins and holds them to the profile rule before the act's
// transaction: a revision never changes. A replay needs no check.
func prepareLibraryProfile(ctx context.Context, a *API, q *request) error {
	in := q.input.(*libraryProfileInput)
	var replay bool
	var name string
	var stored []pinText
	if err := a.inTx(ctx, func(tx *sql.Tx) error {
		replay, stored = false, nil
		k, err := libraryKey(ctx, tx, q, "profile")
		if err != nil {
			return err
		}
		name = k.name
		if err := a.lockKey(ctx, tx, q); err != nil {
			return err
		}
		switch rec, err := lookup(ctx, tx, q, false); {
		case err != nil:
			return err
		case rec != nil:
			replay = true
			return nil
		}
		stored, _, err = readPins(ctx, tx, name, in.Fragments, nil, maxProfileText)
		return err
	}); err != nil || replay {
		return err
	}
	in.names = make([]string, len(stored))
	for i, p := range stored {
		in.names[i] = p.name
	}
	return holdPins(name, stored)
}

// holdPins holds the pinned texts of the profile name to the profile rule.
func holdPins(name string, stored []pinText) error {
	texts := make([]places.Text, len(stored))
	var unread []int
	for i, p := range stored {
		// A library revision holds no reference (§3.1.1).
		body, err := ingest.Stored(p.document, ingest.Declarations{Embedded: p.embedded})
		if err != nil {
			unread = append(unread, i)
		}
		texts[i] = places.Text{At: places.Place{Kind: places.All}, Body: body}
	}
	var over []places.Overlap
	if unread == nil {
		over, unread = places.Overlaps(texts)
	}
	refusal := func(detail, rule string) *refusal {
		return refuse(http.StatusUnprocessableEntity, "validation-failed", detail).with("rule", rule).with("profile", name)
	}
	fragments := func(at []int) []string {
		out := make([]string, len(at))
		for i, n := range at {
			out[i] = stored[n].name
		}
		return out
	}
	if unread != nil {
		return refusal("a pinned text cannot be read, holds a document twice, or names a document in another version than another pin",
			"profile-unreadable").with("fragments", fragments(unread))
	}
	if over != nil {
		settings := make([]map[string]any, len(over))
		for i, o := range over {
			settings[i] = map[string]any{"document": o.Key.Document, "pointer": o.Key.Pointer, "fragments": fragments(o.Texts)}
		}
		return refusal("two fragments of the profile speak of one setting", "profile-overlap").with("settings", settings)
	}
	return nil
}

// pinText is a pinned revision as stored.
type pinText struct {
	name, document string
	embedded       []ingest.Embedded
}

// readPins reads the revisions pins names, in their order, and the bytes of their texts. It refuses
// one that is no revision of a library fragment, two of one fragment, more text than maxProfileText,
// and more than room, what a save of several profiles has left, the last two before a text is read.
// saved, where not nil, is a text not stored yet: it takes the place of the pin of its name, and a
// profile with no such pin is refused.
func readPins(ctx context.Context, tx *sql.Tx, profile string, pins []string, saved *pinText, room int) ([]pinText, int, error) {
	const library = ` FROM fragment_revision WHERE cluster IS NULL AND id = ANY (string_to_array($1, ','))`
	all := strings.Join(pins, ",")
	names, size := map[string]string{}, map[string]int{}
	if err := eachRow(ctx, tx, `SELECT id, name, octet_length(document)`+library, all, func(r *sql.Rows) error {
		var frv, name string
		var n int
		if err := r.Scan(&frv, &name, &n); err != nil {
			return err
		}
		names[frv], size[frv] = name, n
		return nil
	}); err != nil {
		return nil, 0, err
	}
	seen := map[string]bool{}
	total, path := 0, "fragments"
	for i, frv := range pins {
		name, ok := names[frv]
		switch {
		case !ok:
			return nil, 0, pinRefusal("a pin of a library profile must be a revision of a library fragment", profile, i, frv)
		case seen[name]:
			return nil, 0, pinRefusal("two pins are of one fragment", profile, i, frv).
				with("rule", "library-pin-conflict").with("fragment", name)
		}
		n := size[frv]
		if saved != nil && name == saved.name {
			n = len(saved.document)
		}
		seen[name], total = true, total+n
	}
	tooLarge := func(detail, rule string) *refusal {
		return refuse(http.StatusUnprocessableEntity, "validation-failed", detail).
			with("rule", rule).with("profile", profile).with("path", path)
	}
	if saved != nil {
		path = "profiles"
		if !seen[saved.name] {
			return nil, 0, refuse(http.StatusUnprocessableEntity, "validation-failed",
				"a profile saved with a fragment holds a revision of it").with("rule", "profile-not-holding").with("profile", profile)
		}
	}
	switch {
	case total > maxProfileText:
		return nil, 0, tooLarge(fmt.Sprintf("the pinned texts of a profile hold at most %d bytes together", maxProfileText),
			"profile-too-large")
	case total > room:
		return nil, 0, tooLarge(fmt.Sprintf("the pinned texts of the profiles saved with a fragment hold at most %d bytes together",
			maxProfileText), "profiles-too-large")
	}

	// The text saved replaces is not fetched.
	replaced := func(frv string) bool { return saved != nil && names[frv] == saved.name }
	read := map[string]pinText{}
	kept := strings.Join(slices.DeleteFunc(slices.Clone(pins), replaced), ",")
	if err := eachRow(ctx, tx, `SELECT id, document, embedded`+library, kept, func(r *sql.Rows) error {
		var frv string
		var p pinText
		var embedded []byte
		if err := r.Scan(&frv, &p.document, &embedded); err != nil {
			return err
		}
		if err := json.Unmarshal(embedded, &p.embedded); err != nil {
			return err
		}
		p.name = names[frv]
		read[frv] = p
		return nil
	}); err != nil {
		return nil, 0, err
	}
	out := make([]pinText, len(pins))
	for i, frv := range pins {
		if out[i] = read[frv]; replaced(frv) {
			out[i] = *saved
		}
	}
	return out, total, nil
}

// writeProfile writes a revision of the library profile name holding pins, in their order, and
// moves head, which the caller locked or found absent, to it: the head's id, and the revision's id
// and number.
func writeProfile(ctx context.Context, tx *sql.Tx, author string, head libraryHead, name string, pins []string) (string, string, int, error) {
	prv := id.New(id.ProfileRevision)
	var number int
	if err := tx.QueryRowContext(ctx, `INSERT INTO profile_revision (id, cluster, name, author, created_at)
		VALUES ($1, NULL, $2, $3, now()) RETURNING number`, prv, name, author).Scan(&number); err != nil {
		return "", "", 0, err
	}
	// One statement: a save of several profiles holds their heads while it writes their pins.
	if _, err := tx.ExecContext(ctx, `INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision)
		SELECT $1, NULL, t.n - 1, t.frv FROM unnest(string_to_array($2, ',')) WITH ORDINALITY AS t(frv, n)`,
		prv, strings.Join(pins, ",")); err != nil {
		return "", "", 0, err
	}
	h := &sourceHead{kind: "profile", key: name, head: head.id, revision: prv, base: head.counter, shared: true}
	moved, err := moveHead(ctx, tx, "", h)
	switch {
	case err != nil:
		return "", "", 0, err
	case moved != nil: // another save or a publication introduced the name meanwhile
		return "", "", 0, staleSave(name, "")
	}
	return h.head, prv, number, nil
}

// saveLibraryProfile writes the revision and moves the head (§3.1.3, "The transaction"): the pinned
// heads and then the profile's, one pass in id order (frg_ before prf_), then the name's revision
// number lock, then, in the caller, the act.
func saveLibraryProfile(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*libraryProfileInput)
	k, err := libraryKey(ctx, tx, q, "profile")
	if err != nil {
		return result{}, err
	}
	// takable are the revisions a pin may name: each pinned fragment's head, and what the profile holds.
	takable := map[string]bool{}
	take := func(r *sql.Rows) error {
		var frv sql.NullString
		if err := r.Scan(&frv); err != nil {
			return err
		}
		takable[frv.String] = true
		return nil
	}
	if err := eachRow(ctx, tx, `SELECT head_revision_id FROM fragment
		WHERE owner = 'library' AND name = ANY (string_to_array($1, ',')) ORDER BY id FOR SHARE`,
		strings.Join(in.names, ","), take); err != nil {
		return result{}, err
	}
	head, err := lockLibraryHead(ctx, tx, "profile", k.name)
	if err != nil {
		return result{}, err
	}
	if string(in.BaseRevision) != head.revision {
		return result{}, staleSave(k.name, head.id)
	}
	if err := eachRow(ctx, tx, `SELECT fragment_revision FROM profile_revision_fragment WHERE revision = $1`,
		head.revision, take); err != nil {
		return result{}, err
	}
	for i, frv := range in.Fragments {
		if !takable[frv] {
			return result{}, pinRefusal("a pin is neither its fragment's newest revision nor one the profile holds now",
				k.name, i, frv).with("rule", "pin-not-head")
		}
	}

	prf, prv, _, err := writeProfile(ctx, tx, q.principal.ID, head, k.name, in.Fragments)
	if err != nil {
		return result{}, err
	}
	body, err := scanProfile(tx.QueryRowContext(ctx, selectProfile+` WHERE id = $1`, prf))
	if err != nil {
		return result{}, err
	}
	res := result{status: http.StatusOK, etag: etag(body.HeadRevision, body.token), body: body, subjects: []string{prf, prv}}
	if head.id == "" {
		res.status, res.location = http.StatusCreated, prefix+"/profiles/"+prf
	}
	return res, nil
}

package api

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/provider"
)

// Saving in the library (persistence-api.md §3.1.3): a save writes the revision and moves the shared
// head in one transaction, with no draft. No cluster reads the head, so nothing else changes.

// The actions are written out here: the web client's test of its words reads them as literals.
func librarySave() effectRoute {
	return effectRoute{action: "library.fragment.save", input: func() input { return &libraryInput{} },
		prepare: prepareLibrary, effect: saveLibrary, keyed: "document"}
}

func libraryRemoval() effectRoute {
	return effectRoute{action: "library.fragment.remove", input: func() input { return &noBody{} },
		base: id.FragmentRevision, effect: removeLibrary("fragment")}
}

func libraryProfileSave() effectRoute {
	return effectRoute{action: "library.profile.save", input: func() input { return &libraryProfileInput{} },
		prepare: prepareLibraryProfile, effect: saveLibraryProfile}
}

func libraryProfileRemoval() effectRoute {
	return effectRoute{action: "library.profile.remove", input: func() input { return &noBody{} },
		base: id.ProfileRevision, effect: removeLibrary("profile")}
}

type libraryInput struct {
	Contract     contractMember    `json:"contract"`
	Document     ingest.Unresolved `json:"document"`
	BaseRevision baseMember        `json:"baseRevision"`
	Profiles     []holderInput     `json:"profiles"`

	stored  ingest.Sanitized // the checked text in its stored form, set by prepare
	checked string           // the contract prepare checked it against, "" where it had none to check
	holders []holder         // the profiles to write, in name order, set by prepare
}

func (in *libraryInput) check(*API) error {
	if in.Document.Size() == 0 {
		return errors.New("document is required")
	}
	if err := checkHolders(in.Profiles); err != nil {
		return err
	}
	return in.BaseRevision.check(id.FragmentRevision)
}

// keyedDigest is the document's HMAC, as a draft fragment's (§7.1).
func (in *libraryInput) keyedDigest(ctx context.Context, h ingest.HMAC, material []byte, version int) (provider.Digest, error) {
	return ingest.Fingerprint(ctx, h, material, in.Document, version)
}

func libraryKey(ctx context.Context, tx *sql.Tx, q *request, kind string) (sourceKey, error) {
	k, err := keyOf(ctx, tx, q, lockedDraft{}, kind)
	k.shared = true
	return k, err
}

// prepareLibrary checks the text before the act's transaction. Nothing is claimed and nothing is
// written to the provider: a text that would need either is refused. A replay needs no check, and a
// key that another body spent gets that answer rather than a check's.
func prepareLibrary(ctx context.Context, a *API, q *request) error {
	in := q.input.(*libraryInput)
	var replay bool
	var contract, name string
	if err := a.inTx(ctx, func(tx *sql.Tx) error {
		replay, contract = false, ""
		k, err := libraryKey(ctx, tx, q, "fragment")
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
		kept, err := keptContract(ctx, tx, k.name)
		contract = kept.String
		return err
	}); err != nil || replay {
		return err
	}
	// The effect reads the contract again under the name's lock, and refuses one left out or another
	// one. A new name's contract that this server does not render is left to that refusal.
	if contract == "" {
		supported, err := compile.SupportedContracts()
		if err != nil {
			return err
		}
		if slices.Contains(supported, in.Contract.value) {
			contract = in.Contract.value
		}
	}
	cand, err := a.extractLibrary(in.Document)
	if err != nil {
		return err
	}
	stored, err := cand.Commit(ctx, func(context.Context, string, provider.Value) error {
		return errors.New("a library save writes no provider object")
	})
	if err != nil {
		return err
	}
	if err := checkLibraryText(stored, contract); err != nil {
		var ref *refusal
		if errors.As(err, &ref) { // its paths are the stored text's, and the caller has the submitted one
			if paths, ok := ref.extra["paths"].([]string); ok {
				ref.with("paths", cand.Submitted(paths))
			}
		}
		return err
	}
	in.stored, in.checked = stored, contract
	if len(in.Profiles) == 0 {
		return nil
	}
	if a.o.beforeHolders != nil {
		a.o.beforeHolders()
	}
	err = prepareHolders(ctx, a, q, pinText{name: name, document: string(stored.Documents()), embedded: stored.Declarations().Embedded})
	var ref *refusal
	if !errors.As(err, &ref) {
		return err
	}
	// An identical request may have committed since the lookup above and moved what these checks read.
	// The key's lock waits for one still in its transaction; its record then answers in place of ref.
	if lookupErr := a.inTx(ctx, func(tx *sql.Tx) error {
		if err := a.lockKey(ctx, tx, q); err != nil {
			return err
		}
		rec, err := lookup(ctx, tx, q, false)
		replay = rec != nil
		return err
	}); lookupErr != nil || replay {
		return lookupErr
	}
	return err
}

// secretRules are the extraction's refusals that say the text holds a secret value or a written
// reference, which a library fragment holds neither of (§3.1.3).
var secretRules = []ingest.Rule{ingest.RuleUndeclaredName, ingest.RuleReservedText, ingest.RuleSchemaIndirect,
	ingest.RuleMarkKind, ingest.RuleGuardValue, ingest.RuleGuardSubstring}

// extractLibrary runs ingress on a library text, with no marks and no declarations, and refuses one
// that holds a secret. A refusal names paths, never a value.
func (a *API) extractLibrary(text ingest.Unresolved) (*ingest.Candidate, error) {
	cand, err := ingest.Extract(ingest.Request{Input: text})
	var r *ingest.Refusal
	switch {
	case errors.As(err, &r) && slices.Contains(secretRules, r.Rule):
		return nil, libraryRefusal("library-reference", r.Paths)
	case errors.As(err, &r):
		return nil, libraryProblem(r.Detail, string(r.Rule), r.Paths)
	case err != nil:
		return nil, err
	case cand.HasReferences():
		return nil, libraryRefusal("library-reference", cand.Extracted())
	}
	return cand, nil
}

// checkLibraryText is the rest of §3.1.3's checks, in its order, on the text as it will be stored:
// no setting stated two ways, a load as a patch, and the decode with contract, where one is known.
func checkLibraryText(s ingest.Sanitized, contract string) error {
	decided, err := decideAlone(s)
	var versions *places.VersionError
	switch {
	case errors.As(err, &versions): // no document fails on its own
		return libraryRefusal("fragment-unreadable", places.Paths(s, versions.Key))
	case err != nil:
		return libraryRefusal("fragment-unreadable", firstAlone(s, func(one ingest.Sanitized) bool {
			_, err := decideAlone(one)
			return err != nil
		}))
	case len(decided.Refusals) > 0:
		keys := make([]places.Key, len(decided.Refusals))
		for i, r := range decided.Refusals {
			keys[i] = r.Key
		}
		return libraryRefusal("fragment-unreadable", places.Paths(s, keys...))
	}
	switch err := loadPatch(s); {
	case errors.Is(err, ingest.ErrPatchLoad):
		return libraryRefusal("rejected", firstAlone(s, func(one ingest.Sanitized) bool { return loadPatch(one) != nil }))
	case err != nil:
		// A null alone loads as a JSON patch, which says nothing a composition could take.
		var r *ingest.Refusal
		if !errors.As(err, &r) {
			return err
		}
		return libraryRefusal("fragment-unreadable", firstAlone(s, func(one ingest.Sanitized) bool { return loadPatch(one) != nil }))
	}
	if contract == "" {
		return nil
	}
	var e *compile.Error
	switch err := compile.CheckFields(contract, s.Documents()); {
	case errors.As(err, &e):
		return libraryRefusal(string(e.Rule), e.Paths)
	default:
		return err
	}
}

func decideAlone(s ingest.Sanitized) (places.Result, error) {
	return places.Decide(places.Machine{}, nil, []places.Text{{At: places.Place{Kind: places.All}, Body: s}})
}

func loadPatch(s ingest.Sanitized) error {
	r, err := ingest.Resolve(s, nil)
	if err != nil {
		return err
	}
	_, err = r.Patch()
	return err
}

// firstAlone is the path of the first document of s that fails on its own, or none.
func firstAlone(s ingest.Sanitized, fails func(ingest.Sanitized) bool) []string {
	d := yaml.NewDecoder(bytes.NewReader(s.Documents()))
	for n := 0; ; n++ {
		var doc yaml.Node
		if err := d.Decode(&doc); err != nil {
			return nil
		}
		b, err := yaml.Marshal(&doc)
		if err != nil {
			return nil
		}
		one, err := ingest.Stored(string(b), ingest.Declarations{})
		if err == nil && fails(one) {
			return []string{ingest.Path{Doc: n}.String()}
		}
	}
}

// libraryRefusals says what each rule of a library save's own checks means.
var libraryRefusals = map[string]string{
	"library-reference":          "a library fragment holds no secret value and no reference",
	"fragment-unreadable":        "a setting is stated two ways, or a document twice, and no composition could tell which holds",
	"rejected":                   "Talos does not load this text as a patch",
	string(compile.RuleDecode):   "the fragment's Talos version knows no such field",
	string(compile.RuleContract): "the fragment's Talos version is not one this server renders",
}

func libraryRefusal(rule string, paths []string) *refusal {
	return libraryProblem("", rule, paths)
}

// libraryProblem is a check's refusal as the draft fragment route answers one, without its claim.
func libraryProblem(detail, rule string, paths []string) *refusal {
	said := libraryRefusals[rule]
	if said == "" {
		said = "compilation refused the input"
		if detail != "" {
			said += ": " + detail
		}
	}
	if paths == nil {
		paths = []string{}
	}
	return refuse(http.StatusUnprocessableEntity, "validation-failed", said).with("rule", rule).with("paths", paths)
}

// libraryHead is the shared head of a name, locked. id is "" where the name has none, revision
// where the name is new or taken out, layer for a profile.
type libraryHead struct {
	id, revision, layer string
	counter             int
}

func lockLibraryHead(ctx context.Context, tx *sql.Tx, kind, name string) (h libraryHead, err error) {
	var revision sql.NullString
	layer := "layer"
	if kind != "fragment" {
		layer = "''"
	}
	err = tx.QueryRowContext(ctx, `SELECT id, head_revision_id, head_revision, `+layer+` FROM `+headKinds[kind].table+`
		WHERE owner = 'library' AND name = $1 FOR UPDATE`, name).Scan(&h.id, &revision, &h.counter, &h.layer)
	if errors.Is(err, sql.ErrNoRows) {
		return libraryHead{layer: "global"}, nil
	}
	h.revision = revision.String
	return h, err
}

// staleSave refuses a save or removal whose base is not the revision the head holds now, as a
// draft's write does (§3.1). The refusal gives no revision.
func staleSave(name, head string) *refusal {
	r := refuse(http.StatusConflict, "conflict",
		"baseRevision must name the revision the head holds now, and be absent where it holds none: read it, then write from what it holds").
		with("rule", "stale-base").with("name", name)
	if head != "" {
		r = r.with("head", head)
	}
	return r
}

// saveLibrary writes the revision and moves the head (§3.1.3, "The transaction"): the head locked
// and then the named profiles' (frg_ before prf_), then the revision number locks, the fragment's and
// each profile's in name order, then, in the caller, the act.
func saveLibrary(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*libraryInput)
	k, err := libraryKey(ctx, tx, q, "fragment")
	if err != nil {
		return result{}, err
	}
	head, err := lockLibraryHead(ctx, tx, "fragment", k.name)
	if err != nil {
		return result{}, err
	}
	if string(in.BaseRevision) != head.revision {
		return result{}, staleSave(k.name, head.id)
	}
	var profiles map[string]libraryHead
	if len(in.holders) > 0 {
		if profiles, err = lockHolders(ctx, tx, in.holders); err != nil {
			return result{}, err
		}
	}
	contract, ref, err := revisionContract(ctx, tx, in.Contract, k)
	switch {
	case err != nil:
		return result{}, err
	case ref != nil:
		return result{}, ref
	}
	// A draft or another save can have stored the name's first revision since prepare read it. The text is
	// not checked under these locks (§3.1.3): the next attempt reads that contract first.
	if contract != in.checked {
		return result{}, refuse(http.StatusServiceUnavailable, "transient-conflict",
			"the name got its contract while the request ran; "+notCommitted)
	}
	frv, err := insertFragmentRevision(ctx, tx, sql.NullString{}, k.name, head.layer, in.stored, q.principal.ID, contract)
	if err != nil {
		return result{}, err
	}
	h := &sourceHead{kind: "fragment", key: k.name, head: head.id, revision: frv, base: head.counter, shared: true}
	moved, err := moveHead(ctx, tx, "", h)
	switch {
	case err != nil:
		return result{}, err
	case moved != nil: // another save or a publication introduced the name meanwhile
		return result{}, staleSave(k.name, "")
	}
	subjects := []string{h.head, frv}
	var saved []savedProfileBody
	for _, p := range in.holders {
		p.pins[p.at] = frv
		moved, prv, number, err := writeProfile(ctx, tx, q.principal.ID, profiles[p.name], p.name, p.pins)
		if err != nil {
			return result{}, err
		}
		subjects = append(subjects, moved, prv)
		saved = append(saved, savedProfileBody{Name: p.name, Revision: prv, Number: number})
	}
	body, err := scanFragment(tx.QueryRowContext(ctx, selectFragment+` WHERE id = $1`, h.head))
	if err != nil {
		return result{}, err
	}
	if err := withHeldBy(ctx, tx, readableBy(q), body); err != nil {
		return result{}, err
	}
	body.Profiles = saved
	res := result{status: http.StatusOK, etag: etag(body.HeadRevision, body.token), body: body, subjects: subjects}
	if head.id == "" {
		res.status, res.location = http.StatusCreated, prefix+"/fragments/"+h.head
	}
	return res, nil
}

// removeLibrary takes a fragment or a profile out: its head stays with no revision (§3.1.1, a
// library removal).
func removeLibrary(kind string) func(context.Context, *API, *sql.Tx, *request) (result, error) {
	return func(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
		k, err := libraryKey(ctx, tx, q, kind)
		if err != nil {
			return result{}, err
		}
		head, err := lockLibraryHead(ctx, tx, kind, k.name)
		switch {
		case err != nil:
			return result{}, err
		case head.revision == "":
			return result{}, refuse(http.StatusNotFound, "not-found", "no such "+kind+" in the library")
		case q.r.URL.Query().Get(baseQuery) != head.revision:
			return result{}, staleSave(k.name, head.id)
		}
		h := &sourceHead{kind: kind, key: k.name, head: head.id, base: head.counter, shared: true}
		moved, err := moveHead(ctx, tx, "", h)
		switch {
		case err != nil:
			return result{}, err
		case moved != nil: // the head is locked, so it has not moved; a 204 here would report no change as done
			return result{}, staleSave(k.name, "")
		}
		return result{status: http.StatusNoContent, subjects: []string{head.id}}, nil
	}
}

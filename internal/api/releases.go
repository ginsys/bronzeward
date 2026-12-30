package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// rendererBody is a release's renderer and contract record (compilation.md §10.2).
type rendererBody struct {
	Contract          string `json:"contract"`
	MachineryVersion  string `json:"machineryVersion"`
	MachineryChecksum string `json:"machineryChecksum"`
	KubernetesVersion string `json:"kubernetesVersion"`
}

// releaseSourceBody is one head a release used: the revision it left the head at (null: removed)
// and the head revision (PA §6.2), null for a shared head, which the release leaves where it was
// or whose counter is not the cluster's (§3.1.1). A shared source records the cluster's adoption
// instead: its counter and the revision adopted before this release (null: none). Both are null on
// a cluster source and on a fragment only a shared profile revision pins, which the cluster has no
// adoption of.
type releaseSourceBody struct {
	Kind             string  `json:"kind"`
	Scope            string  `json:"scope"`
	Head             string  `json:"head"`
	Revision         *string `json:"revision"`
	Number           *int    `json:"number"` // Revision's number (§3.1), null with it
	HeadRevision     *int    `json:"headRevision"`
	Previous         *string `json:"previous"`
	AdoptionRevision *int    `json:"adoptionRevision"`
}

// releaseMachineBody is one machine a release covers, with the mode it was validated in and the
// route of its review data.
type releaseMachineBody struct {
	Machine                string       `json:"machine"`
	Mode                   string       `json:"mode"`
	Review                 string       `json:"review"`
	PublicationObservation string       `json:"publicationObservation"`
	Hostname               hostnameBody `json:"hostname"`
}

// hostnameBody is where a release machine's hostname came from (compilation.md §6.1 item 2) and,
// for machine-name only, the name used. It is a fact about the release, never read again from the
// machine, whose name may have changed since.
type hostnameBody struct {
	Source   string   `json:"source"`
	Name     string   `json:"name,omitempty"`
	NodeName nodeName `json:"nodeName,omitzero"`
}

// nodeName is a release machine's recorded Kubernetes node name (persistence-api.md §9.3), in the
// three states the answer tells apart: absent (not recorded: a release made before the record), null
// (recorded and not compared) and a string. It is comparable, so a body compares as a value.
type nodeName struct {
	state nodeNameState
	value string
}

type nodeNameState uint8

const (
	nodeNameAbsent nodeNameState = iota // the zero value: omitted from the answer
	nodeNameNull
	nodeNameSet
)

func (n nodeName) MarshalJSON() ([]byte, error) {
	if n.state == nodeNameSet {
		return json.Marshal(n.value)
	}
	return []byte("null"), nil
}

func (n *nodeName) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*n = nodeName{state: nodeNameNull}
		return nil
	}
	*n = nodeName{state: nodeNameSet}
	return json.Unmarshal(b, &n.value)
}

// releaseBody is PA §9.2's release resource, as its read example answers it. It holds no
// ciphertext and no digest (§9.1).
type releaseBody struct {
	ID            string               `json:"id"`
	Cluster       string               `json:"cluster"`
	Draft         string               `json:"draft"`
	DraftRevision int                  `json:"draftRevision"`
	Operation     string               `json:"operation"`
	PublishedBy   createdBy            `json:"publishedBy"`
	PublishedAt   time.Time            `json:"publishedAt"`
	Renderer      rendererBody         `json:"renderer"`
	Sources       []releaseSourceBody  `json:"sources"`
	Machines      []releaseMachineBody `json:"machines"`
}

// reviewBody is one release machine's redacted review data (compilation.md §8.2, §8.3, §11), as
// publication stored it: the redacted configuration and the provenance records. A configuration
// that could not be redacted shows nothing and says so.
type reviewBody struct {
	Release       string  `json:"release"`
	Machine       string  `json:"machine"`
	Mode          string  `json:"mode"`
	Configuration *string `json:"configuration"`
	Notice        string  `json:"notice,omitempty"`
	// Hidden is true when a hide withholds the configuration from this caller (§3.2.1).
	Hidden     bool               `json:"hidden,omitempty"`
	Hostname   hostnameBody       `json:"hostname"`
	Provenance []provenanceRecord `json:"provenance"`
}

// provenanceRecord is one row of the provenance record (compilation.md §8.2), as T3 stores it and
// the review answers it: the reference at its pinned version, its declared encoding, a mapping
// member's position (absent for a scalar reference), the source revision with the SHA-256 of its
// stored sanitized text, the occurrence's redacted path and its position among the revision's
// occurrences, and exactly one outcome: the redacted output path, or the fragment revision that
// overrode it.
type provenanceRecord struct {
	Reference    string            `json:"reference"`
	Version      int64             `json:"version"`
	Encoding     string            `json:"encoding,omitempty"`
	Member       *int              `json:"member,omitempty"`
	Source       provenanceSource  `json:"source"`
	Output       string            `json:"output,omitempty"`
	OverriddenBy *provenanceOrigin `json:"overriddenBy,omitempty"`
}

type provenanceOrigin struct {
	Revision string `json:"revision"`
	Digest   string `json:"digest"`
}

type provenanceSource struct {
	Revision   string `json:"revision"`
	Digest     string `json:"digest"`
	Path       string `json:"path"`
	Occurrence int    `json:"occurrence"`
}

// errProvenance is a stored provenance record that is not §8.2's. Its content is never named, since
// a field it should not hold could hold anything.
var errProvenance = errors.New("a stored provenance record does not have the provenance record's shape")

// errHostname is a stored hostname record that is not §9.2's. Its content is never named, as a
// provenance record's is not.
var errHostname = errors.New("a stored hostname record does not have the hostname record's shape")

// projectHostname is a stored hostname record as the release and review answer it: a source of the
// enumeration, a name for machine-name alone, and the recorded node name: absent where it was not
// recorded, null where it was recorded and is not compared. A node name with no record of it, or an
// empty one, is errHostname too, answered 500.
func projectHostname(source string, name sql.NullString, recorded bool, node sql.NullString) (hostnameBody, error) {
	var body hostnameBody
	switch {
	case source == "machine-name" && name.Valid && name.String != "":
		body = hostnameBody{Source: source, Name: name.String}
	case !name.Valid && slices.Contains([]string{"configuration", "none", "legacy-stable", "unrecorded"}, source):
		body = hostnameBody{Source: source}
	default:
		return hostnameBody{}, errHostname
	}
	switch {
	case !recorded && !node.Valid:
	case recorded && !node.Valid:
		body.NodeName = nodeName{state: nodeNameNull}
	case recorded && node.String != "":
		body.NodeName = nodeName{state: nodeNameSet, value: node.String}
	default:
		return hostnameBody{}, errHostname
	}
	return body, nil
}

// projectProvenance decodes stored provenance into §8.2's fields alone and checks each record's
// shape, so a field outside them, or a record of another shape, is refused, never forwarded. The
// projection must encode back to the stored value exactly: the decoder matches a field name in any
// case and reads a null as absent, and either would otherwise answer a record that was not stored.
// A source is the machine's own import base or one of the release's fragment source revisions, and
// an override one of those fragment revisions (compilation §8.2). fragments holds the release's own
// texts too, which a later release compiles from (persistence-api.md §11.1).
func projectProvenance(stored []byte, importBase string, fragments []string) ([]provenanceRecord, error) {
	dec := json.NewDecoder(bytes.NewReader(stored))
	dec.DisallowUnknownFields()
	var out []provenanceRecord
	if err := dec.Decode(&out); err != nil || out == nil {
		return nil, errProvenance
	}
	var was, is any
	again, err := json.Marshal(out)
	if err != nil || json.Unmarshal(stored, &was) != nil || json.Unmarshal(again, &is) != nil || !reflect.DeepEqual(was, is) {
		return nil, errProvenance
	}
	for _, r := range out {
		if !ingest.ValidReference(r.Reference) || len(r.Reference) > 256 || r.Version < 1 ||
			(r.Encoding != "" && r.Encoding != "base64") || (r.Member != nil && *r.Member < 0) ||
			(r.Source.Revision != importBase && !slices.Contains(fragments, r.Source.Revision)) ||
			!sha256Hex(r.Source.Digest) || !storedPath(r.Source.Path) || r.Source.Occurrence < 0 ||
			(r.Output == "") == (r.OverriddenBy == nil) || (r.Output != "" && !storedPath(r.Output)) ||
			(r.OverriddenBy != nil && (!slices.Contains(fragments, r.OverriddenBy.Revision) || !sha256Hex(r.OverriddenBy.Digest))) {
			return nil, errProvenance
		}
	}
	return out, nil
}

// storedPath is a path as compilation §8.3 stores one: a path, its value tokens redacted, or
// <redacted> whole when it did not parse.
func storedPath(s string) bool {
	if s == "<redacted>" {
		return true
	}
	_, err := ingest.ParsePath(s)
	return err == nil
}

func sha256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// withheldNotice says that a configuration is not shown (compilation.md §8.3).
const withheldNotice = "the configuration could not be redacted, so it is not shown"

// hiddenNotice says that a hide withholds it (persistence-api.md §3.2.1).
const hiddenNotice = "a warden hid the stored copy this release was compiled from, so the configuration is not shown"

const selectRelease = `SELECT id, cluster, draft, draft_revision, operation, published_by, published_role, published_at,
		contract, machinery_version, machinery_checksum, kubernetes_version
	FROM release`

func scanRelease(r interface{ Scan(...any) error }) (*releaseBody, error) {
	b := &releaseBody{Sources: []releaseSourceBody{}, Machines: []releaseMachineBody{}}
	err := r.Scan(&b.ID, &b.Cluster, &b.Draft, &b.DraftRevision, &b.Operation, &b.PublishedBy.Principal, &b.PublishedBy.Role,
		&b.PublishedAt, &b.Renderer.Contract, &b.Renderer.MachineryVersion, &b.Renderer.MachineryChecksum,
		&b.Renderer.KubernetesVersion)
	b.PublishedAt = b.PublishedAt.UTC()
	return b, err
}

// withReleaseParts reads the sources of rs, in head order, and their machines, in machine order.
// A release's rows are immutable and written with it (PA §3), so a second statement reads the
// same rows the first saw.
func withReleaseParts(ctx context.Context, tx *sql.Tx, rs []*releaseBody) error {
	if len(rs) == 0 {
		return nil
	}
	byID := map[string]*releaseBody{}
	var ids []string
	for _, r := range rs {
		byID[r.ID] = r
		ids = append(ids, r.ID)
	}
	err := eachRow(ctx, tx, `SELECT release, kind, COALESCE(fragment, profile, assignment) AS head,
			COALESCE(fragment_revision, profile_revision, assignment_revision),
			COALESCE((SELECT number FROM fragment_revision r WHERE r.id = release_source.fragment_revision),
				(SELECT number FROM profile_revision r WHERE r.id = release_source.profile_revision),
				(SELECT number FROM assignment_revision r WHERE r.id = release_source.assignment_revision)),
			head_revision, scope,
			COALESCE(previous_fragment_revision, previous_profile_revision), adoption_revision
		FROM release_source WHERE release = ANY (string_to_array($1, ',')) ORDER BY release, head, 4`,
		strings.Join(ids, ","), func(row *sql.Rows) error {
			var rel string
			var s releaseSourceBody
			if err := row.Scan(&rel, &s.Kind, &s.Head, &s.Revision, &s.Number, &s.HeadRevision, &s.Scope, &s.Previous,
				&s.AdoptionRevision); err != nil {
				return err
			}
			byID[rel].Sources = append(byID[rel].Sources, s)
			return nil
		})
	if err != nil {
		return err
	}
	return eachRow(ctx, tx, `SELECT release, machine, mode, publication_observation, hostname_source, hostname_name,
			node_name_recorded, node_name FROM release_machine
		WHERE release = ANY (string_to_array($1, ',')) ORDER BY release, machine`,
		strings.Join(ids, ","), func(row *sql.Rows) error {
			var rel, source string
			var name, node sql.NullString
			var recorded bool
			var m releaseMachineBody
			if err := row.Scan(&rel, &m.Machine, &m.Mode, &m.PublicationObservation, &source, &name, &recorded, &node); err != nil {
				return err
			}
			var err error
			if m.Hostname, err = projectHostname(source, name, recorded, node); err != nil {
				return err
			}
			m.Review = prefix + "/releases/" + rel + "/machines/" + m.Machine + "/review"
			byID[rel].Machines = append(byID[rel].Machines, m)
			return nil
		})
}

func listReleases(a *API, w http.ResponseWriter, q *request) {
	readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		out, err := listRows(ctx, tx, q, id.Release, selectRelease+` WHERE id > $1 AND `+readable{}.term("cluster", 3)+` ORDER BY id LIMIT $2`,
			func(r *sql.Rows) (*releaseBody, string, error) {
				b, err := scanRelease(r)
				return b, b.ID, err
			}, readableBy(q).args()...)
		if err != nil {
			return "", nil, err
		}
		return "", out, withReleaseParts(ctx, tx, out.Items)
	})
}

var getRelease = item(id.Release, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
	b, err := scanRelease(tx.QueryRowContext(ctx, selectRelease+` WHERE id = $1`, v))
	if err != nil {
		return "", nil, err
	}
	return "", b, withReleaseParts(ctx, tx, []*releaseBody{b})
})

// getReview answers one release machine's review data. A release that does not cover the machine,
// as an unknown release or machine, is 404.
func getReview(a *API, w http.ResponseWriter, q *request) {
	rel, m := q.r.PathValue("id"), q.r.PathValue("m")
	readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		if q.r.URL.RawQuery != "" {
			return "", nil, refuse(http.StatusBadRequest, "invalid-request", "an item read takes no query")
		}
		if id.MustHave(rel, id.Release) != nil || id.MustHave(m, id.Machine) != nil {
			return "", nil, refuse(http.StatusNotFound, "not-found", "no such resource")
		}
		var b reviewBody
		var provenance []byte
		var importBase, fragments, source string
		var hostname, node sql.NullString
		var recorded bool
		// The permitted reader holds warden on the release's cluster (§10.6).
		var cluster string
		switch err := tx.QueryRowContext(ctx, `SELECT cluster FROM release WHERE id = $1`, rel).Scan(&cluster); {
		case errors.Is(err, sql.ErrNoRows):
			return "", nil, refuse(http.StatusNotFound, "not-found", "no such resource")
		case err != nil:
			return "", nil, err
		}
		// A hidden base's configuration and provenance never leave the database for a caller who is
		// not a permitted reader (persistence and API §3.2.1).
		err := tx.QueryRowContext(ctx, `SELECT release, machine, mode, CASE WHEN NOT w.hidden THEN redacted END,
				CASE WHEN w.hidden THEN '[]' ELSE provenance::text END, import_base_revision,
				COALESCE((SELECT string_agg(revision, ',') FROM (
					SELECT fragment_revision AS revision FROM release_source s WHERE s.release = m.release AND fragment_revision IS NOT NULL
					UNION ALL SELECT own_text FROM release_own_text o WHERE o.release = m.release) a), ''), hostname_source, hostname_name,
				node_name_recorded, node_name, w.hidden
			FROM release_machine m, LATERAL (SELECT NOT $3::boolean AND import_base_hidden(m.import_base_revision) AS hidden) w
			WHERE release = $1 AND machine = $2`, rel, m, permittedReader(q, cluster)).Scan(&b.Release, &b.Machine, &b.Mode,
			&b.Configuration, &provenance, &importBase, &fragments, &source, &hostname, &recorded, &node, &b.Hidden)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, refuse(http.StatusNotFound, "not-found", "no such resource")
		}
		if err != nil {
			return "", nil, err
		}
		if b.Hostname, err = projectHostname(source, hostname, recorded, node); err != nil {
			return "", nil, err
		}
		switch {
		case b.Hidden:
			b.Notice = hiddenNotice
		case b.Configuration == nil:
			b.Notice = withheldNotice
		}
		var frv []string // no fragment revision splits to none, never to one empty revision
		if fragments != "" {
			frv = strings.Split(fragments, ",")
		}
		if b.Provenance, err = projectProvenance(provenance, importBase, frv); err != nil {
			return "", nil, err
		}
		return "", b, nil
	})
}

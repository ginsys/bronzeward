package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/clusterid"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos/signer"
)

// POST /clusters/{id}/first-keys supplies or replaces a cluster's Talos CA key from a first key
// (persistence-api.md §3.4). It is a keyed route (§7.1): the document is HMACed into the
// fingerprint and never stored, logged, returned or quoted. Everything that touches Talos or the
// provider runs in prepare, before the transaction: the document is extracted, a certificate signed
// from the key is tried at the endpoint, and only then is the key written to the provider with
// check-and-set against the version read. The transaction records the act and its FirstKeyAct row.
// A refusal or a failed try writes nothing, and the stored key stays as it was.
func firstKeySupply() effectRoute {
	return effectRoute{action: "cluster.first-key", input: func() input { return &firstKeyInput{} },
		prepare: prepareFirstKey, effect: recordFirstKey, keyed: "document"}
}

type firstKeyInput struct {
	Kind     string           `json:"kind"`
	Document firstKeyDocument `json:"document"`
	Endpoint string           `json:"endpoint"`
}

func (in *firstKeyInput) check(*API) error {
	if err := in.checkKey(); err != nil {
		return err
	}
	ep, err := talosEndpoint(in.Endpoint)
	if err != nil {
		return errors.New("endpoint must be an IP literal (an IPv6 literal in brackets) with an optional port from 1 to 65535")
	}
	in.Endpoint = ep
	return nil
}

// checkKey is what a first key's input must hold whatever the endpoint's grammar: a known kind, a
// document and an endpoint.
func (in *firstKeyInput) checkKey() error {
	switch signer.Kind(in.Kind) {
	case signer.MachineConfig, signer.SecretsBundle, signer.Talosconfig:
	default:
		return errors.New("kind must be one of machine-config, secrets-bundle, talosconfig")
	}
	if in.Document.size() == 0 {
		return errors.New("document is required")
	}
	if in.Endpoint == "" {
		return errors.New("endpoint is required (persistence-api.md §3.4)")
	}
	return nil
}

// keyedDigest covers the document. FingerprintMarks length-prefixes each string it is given and
// HMACs the lot, which is all a single document needs; the document's own type keeps its bytes here.
func (in *firstKeyInput) keyedDigest(ctx context.Context, h ingest.HMAC, material []byte, version int) (provider.Digest, error) {
	return ingest.FingerprintMarks(ctx, h, material, []string{string(in.Document.bytes())}, version)
}

// firstKeyDocument is a first key as supplied: a machine configuration, a secrets bundle or a
// talosconfig. Every fmt verb prints a placeholder and the marshallers fail, and its text sits behind
// a pointer to a string for the reason ingest.Unresolved's does. Only this file reads it.
type firstKeyDocument struct{ s *string }

var errFirstKeyDocument = errors.New("the document must be a non-empty JSON string of valid UTF-8 within the size limit")

// UnmarshalJSON takes the body's document member under ingest.Unresolved's limits: one JSON string
// of at most ingest.MaxDocument decoded bytes, valid UTF-8, with no U+FFFD and no U+0000. Every
// refusal is one fixed error that quotes nothing.
func (d *firstKeyDocument) UnmarshalJSON(b []byte) error {
	*d = firstKeyDocument{}
	var s string
	if !utf8.Valid(b) || len(b) == 0 || b[0] != '"' || json.Unmarshal(b, &s) != nil {
		return errFirstKeyDocument
	}
	if len(s) == 0 || len(s) > ingest.MaxDocument || strings.ContainsRune(s, utf8.RuneError) || strings.ContainsRune(s, 0) {
		return errFirstKeyDocument
	}
	d.s = &s
	return nil
}

func (d firstKeyDocument) size() int {
	if d.s == nil {
		return 0
	}
	return len(*d.s)
}

func (d firstKeyDocument) bytes() []byte {
	if d.s == nil {
		return nil
	}
	return []byte(*d.s)
}

const firstKeyDocumentText = "[first key]"

var errFirstKeyRender = errors.New("a first key is not marshalled")

func (firstKeyDocument) String() string               { return firstKeyDocumentText }
func (firstKeyDocument) GoString() string             { return firstKeyDocumentText }
func (firstKeyDocument) Format(f fmt.State, _ rune)   { io.WriteString(f, firstKeyDocumentText) }
func (firstKeyDocument) MarshalJSON() ([]byte, error) { return nil, errFirstKeyRender }
func (firstKeyDocument) MarshalText() ([]byte, error) { return nil, errFirstKeyRender }

// storedKey is what prepare left for the transaction: the version identities of the stored key and
// secrets set, the parts the set lacks, whether a key was replaced and the CA certificate's SHA-256
// fingerprint. It holds no value.
type storedKey struct {
	version     provider.CAKeyVersion
	secrets     provider.SecretsSetVersion
	missing     []string
	replaced    bool
	fingerprint string
}

// firstKeyParts is what a first key was read into.
type firstKeyParts struct {
	ca  provider.CAKey
	set provider.SecretsSet
}

// prepareFirstKey runs the whole supply but the act: cluster, signer, extraction, the try, the reads
// of the versions being replaced and the two writes against them, the secrets set first so that no
// key is stored without its set. The order puts every refusal it can ahead of the first write.
func prepareFirstKey(ctx context.Context, a *API, q *request) error {
	in := q.input.(*firstKeyInput)
	cluster := q.r.PathValue("id")
	notFound := refuse(http.StatusNotFound, "not-found", "no such cluster")
	if id.MustHave(cluster, id.Cluster) != nil {
		return notFound
	}
	// The cluster's Talos cluster ID, stored canonical, is what the endpoint's own must equal.
	var talosClusterID string
	switch err := a.db.QueryRowContext(ctx, `SELECT talos_cluster_id FROM cluster WHERE id = $1`, cluster).Scan(&talosClusterID); {
	case errors.Is(err, sql.ErrNoRows):
		return notFound.with("cluster", cluster)
	case err != nil:
		return fmt.Errorf("%w: %w", errUnavailable, err)
	}
	if a.d.sg == nil {
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable",
			"no signer identity is configured (provider.signerTokenFile); nothing was committed")
	}
	// A talosconfig is read at the endpoint, which may accept the connection and stall: bound the
	// extraction like every node read (Try is bounded by its certificate's lifetime).
	parts, err := nodeRead(ctx, a.o.nodeTimeout, func(c context.Context) (firstKeyParts, error) {
		ca, set, err := signer.ExtractFirstKey(c, signer.Kind(in.Kind), in.Document.bytes(), in.Endpoint)
		return firstKeyParts{ca, set}, err
	})
	ca := parts.ca
	if err == nil {
		err = signer.Try(ctx, ca, in.Endpoint, talosClusterID, time.Now())
	}
	if err != nil {
		return firstKeyRefusal(err)
	}
	// The try compared the node's cluster ID. A document that names its own cluster must name the
	// same one, or its set is another cluster's (§3.4).
	if own := parts.set.Member(provider.SetClusterID); own != "" {
		if canonical, ok := clusterid.Canonical(own); ok {
			own = canonical
		}
		if own != talosClusterID {
			return firstKeyRefusal(&signer.Refusal{Rule: signer.RuleClusterMismatch})
		}
	}
	fp, ok := caFingerprint(ca)
	if !ok {
		// The signer signed from this certificate and key, so a certificate that is not PEM is
		// a defect here and not a refusal of the document.
		return errors.New("the extracted CA certificate is not PEM")
	}
	// A replacement is written against the version read, so two supplies racing for one cluster
	// cannot both win: the second finds the path moved and is refused (409), nothing written.
	prev, err := a.d.sg.ReadCAKey(ctx, cluster)
	cas, replaced := 0, false
	switch {
	case errors.Is(err, provider.ErrAbsent):
	case err != nil:
		return providerRefusal(err)
	default:
		cas, replaced = prev.Version().Version, true
	}
	// A service needs the right for what this supply would do, and the read just made says which
	// (§3.4). The write is against that read, so a key stored since is not replaced under the
	// first-key right.
	if ref := keyRightRefusal(q, replaced); ref != nil {
		return ref
	}
	set, err := a.writeSecretsSet(ctx, cluster, parts.set)
	if err != nil {
		return err
	}
	v, err := a.d.sg.WriteCAKey(ctx, cluster, ca, cas)
	switch {
	case errors.Is(err, provider.ErrExists) && !replaced:
		return a.refusedFirstWrite(ctx, cluster, err)
	case err != nil:
		return writeRefusal(err)
	}
	q.stored = &storedKey{version: v, secrets: set, missing: parts.set.Missing(), replaced: replaced, fingerprint: fp}
	return nil
}

// writeSecretsSet stores the set as the next version at the cluster's secrets set path. It runs
// before the CA key's write, so every refusal here has stored no key.
func (a *API) writeSecretsSet(ctx context.Context, cluster string, set provider.SecretsSet) (provider.SecretsSetVersion, error) {
	none := provider.SecretsSetVersion{}
	cas, err := a.d.sg.ReadSecretsSetVersion(ctx, cluster)
	switch {
	case errors.Is(err, provider.ErrAbsent):
		cas = 0
	case providerFailed(err):
		return none, refuse(http.StatusServiceUnavailable, "dependency-unavailable",
			"the provider could not read the version of the cluster's secrets set (the signer's policy needs secret/data/access/talos-secrets/*); nothing was stored")
	case err != nil:
		return none, err
	}
	v, err := a.d.sg.WriteSecretsSet(ctx, cluster, set, cas)
	switch {
	case errors.Is(err, provider.ErrExists):
		// At version 0, a set that still reads as none is a deleted or destroyed latest version.
		if cas == 0 {
			if _, rerr := a.d.sg.ReadSecretsSetVersion(ctx, cluster); rerr != nil {
				return none, refuse(http.StatusServiceUnavailable, "dependency-unavailable",
					"the provider holds versions of the cluster's secrets set path and gave no readable latest one (a deleted or destroyed latest version reads so); nothing was stored")
			}
		}
		return none, refuse(http.StatusConflict, "conflict", "the cluster's secrets set changed while this first key was supplied; nothing was stored")
	case providerFailed(err):
		return none, refuse(http.StatusServiceUnavailable, "dependency-unavailable",
			"the provider did not confirm the write of the cluster's secrets set; the secrets set may have been stored, where nothing uses it, and no CA key was written; supply the first key again")
	}
	return v, err
}

// providerFailed is whether the provider did not answer a request as asked: unreachable, refused, or
// answered with something the client cannot read.
func providerFailed(err error) bool {
	return errors.Is(err, provider.ErrUnavailable) || errors.Is(err, provider.ErrDenied) ||
		errors.Is(err, provider.ErrProtocol) || errors.Is(err, provider.ErrStatus)
}

// keyRightRefusal is the 403 of a service that may not make this supply: `first-key` stores the key
// of a cluster with none, `key-replacement` replaces one. A human needs the route's role only.
func keyRightRefusal(q *request, replaced bool) error {
	need, detail := auth.FirstKey, "no readable CA key is stored for the cluster, so this credential needs the permission to supply a first key; nothing was stored"
	if replaced {
		need, detail = auth.KeyReplacement, "a CA key is already stored for the cluster, so this credential needs the permission to replace one; nothing was stored"
	}
	if q.principal.Kind != auth.Service || slices.Contains(q.principal.Permissions, need) {
		return nil
	}
	return lacksPermission(q.route, detail, need)
}

// refusedFirstWrite settles a refused check-and-set write at version 0, made because no key was
// read. A key that now reads was stored by another supply, so this one lost a race (409). Otherwise
// the path has versions and its latest is deleted or destroyed, or the provider did not say: 503.
// Either way this request stored no key; its secrets set is stored.
func (a *API) refusedFirstWrite(ctx context.Context, cluster string, refused error) error {
	if _, err := a.d.sg.ReadCAKey(ctx, cluster); err == nil {
		return writeRefusal(refused)
	}
	return refuse(http.StatusServiceUnavailable, "dependency-unavailable",
		"the provider holds versions of the cluster's CA key path and gave no readable latest one (a deleted or destroyed latest version reads so); "+noKeyStored)
}

// noKeyStored ends a refusal of the CA key's write, which follows the secrets set's.
const noKeyStored = "no CA key was stored; the secrets set was, with no act, where nothing uses it"

// firstKeyRefusal is the answer to a failed extraction or try: the signer's own rules are 422, and a
// node that did not answer or did not accept the key is 503. Neither quotes the document.
func firstKeyRefusal(err error) error {
	var rf *signer.Refusal
	switch {
	case errors.As(err, &rf):
		return refuse(http.StatusUnprocessableEntity, "validation-failed", "the first key is refused; nothing was stored").with("rule", rf.Rule)
	case errors.Is(err, signer.ErrUnavailable):
		return refuse(http.StatusServiceUnavailable, "talos-access-unavailable",
			"the endpoint did not answer, or did not accept a certificate signed from the key; check the key and the endpoint; nothing was stored")
	}
	return err
}

// providerRefusal is the answer to a failed read of the stored key, which changes nothing: an
// unavailable provider, a refused policy or an answer that is not the provider's is 503.
func providerRefusal(err error) error {
	if providerFailed(err) {
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the provider could not read the CA key; nothing was stored")
	}
	return err
}

// writeRefusal is the answer to a failed write of the CA key. Only a check-and-set refusal says the
// key was not written, so a moved path is 409 with no key stored. Every other failure leaves the write
// unknown (the provider may have stored the version and lost or garbled its answer), so it is 503
// and says what a failed commit says: the key may be stored without its act.
func writeRefusal(err error) error {
	switch {
	case errors.Is(err, provider.ErrExists):
		return refuse(http.StatusConflict, "conflict", "the cluster's CA key changed while this first key was supplied; "+noKeyStored)
	case providerFailed(err):
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the provider did not confirm the write; "+keyWithoutAct).
			with(keyMayBeStored, true)
	}
	return err
}

const keyWithoutAct = "the CA key may have been stored without its act (the secrets set was stored); it is not used until a supply is recorded; read GET /clusters/{id}/talos-access and supply again (where it was stored, an automation needs the key-replacement permission for that)"

// keyWithoutActGone is keyWithoutAct for a cluster a deletion removed while the key was supplied.
const keyWithoutActGone = "no such cluster: it was deleted while this first key was supplied; the CA key and the secrets set may have been stored under the cluster's paths, where nothing uses them; the operator checks those paths as after any deletion"

// keyMayBeStored is the member of every problem that says keyWithoutAct. A client reads it before
// the code, since the code may be one that is otherwise answered before anything is stored: a
// recovery entry that commits during the request refuses a service token 401 (§3.4).
const keyMayBeStored = "keyMayBeStored"

// keyStoredWithoutAct is the problem for a first key whose transaction failed after prepare stored
// the key. It keeps ref's status, code and members, and adds keyMayBeStored; ref's own detail stays
// only where the request itself was refused (an epoch mismatch), and otherwise gives way to the
// true account.
func keyStoredWithoutAct(ref *refusal, refused bool) *refusal {
	r := *ref
	switch {
	case ref.status == http.StatusNotFound:
		// The cluster was deleted while the key was supplied: there is nothing to supply again, and the
		// key is the operator's to remove with the deletion's other leftovers (§3.6).
		r.detail = keyWithoutActGone
	case refused && r.detail != "":
		r.detail += "; " + keyWithoutAct
	default:
		r.detail = keyWithoutAct
	}
	return r.with(keyMayBeStored, true)
}

// caFingerprint is the SHA-256 of the DER of the CA certificate's first PEM block, in lower-case hex.
func caFingerprint(k provider.CAKey) (string, bool) {
	b, _ := pem.Decode(k.Crt())
	if b == nil || b.Type != "CERTIFICATE" {
		return "", false
	}
	sum := sha256.Sum256(b.Bytes)
	return hex.EncodeToString(sum[:]), true
}

// firstKeyBody is the answer (§3.4): the stored key's version identity, whether it replaced one and
// the parts of the secrets set the document did not hold. The paths are the cluster's and are not
// told; the document, the certificate, the key and the set's values are never in it.
type firstKeyBody struct {
	Cluster        string       `json:"cluster"`
	Kind           string       `json:"kind"`
	CAKeyVersion   caKeyVersion `json:"caKeyVersion"`
	Replaced       bool         `json:"replaced"`
	SecretsMissing []string     `json:"secretsMissing"`
}

type caKeyVersion struct {
	Version     int       `json:"version"`
	CreatedTime time.Time `json:"createdTime"`
}

// recordFirstKey writes the FirstKeyAct row for the supply prepare stored. The act is the
// transaction's own; no machine or cluster row changes.
func recordFirstKey(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*firstKeyInput)
	cluster := q.r.PathValue("id")
	s := q.stored
	if s == nil {
		return result{}, errors.New("a first key reached its transaction with nothing stored")
	}
	created := s.version.CreatedTime.UTC()
	if _, err := tx.ExecContext(ctx, `INSERT INTO first_key_act (act, cluster, kind, replaced, ca_fingerprint, key_path, key_version, key_created_time,
		secrets_path, secrets_version, secrets_created_time, secrets_missing)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		q.actID, cluster, in.Kind, s.replaced, s.fingerprint, s.version.Path, s.version.Version, created,
		s.secrets.Path, s.secrets.Version, s.secrets.CreatedTime.UTC(), s.missing); err != nil {
		// A deletion committed after prepare wrote the key (persistence-api.md §3.6): the cluster is gone.
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23503" && pe.ConstraintName == "first_key_act_cluster_fkey" {
			return result{}, refuse(http.StatusNotFound, "not-found", "no such cluster")
		}
		return result{}, err
	}
	return result{status: http.StatusOK, subjects: []string{cluster}, body: firstKeyBody{Cluster: cluster, Kind: in.Kind,
		CAKeyVersion: caKeyVersion{Version: s.version.Version, CreatedTime: created}, Replaced: s.replaced, SecretsMissing: s.missing}}, nil
}

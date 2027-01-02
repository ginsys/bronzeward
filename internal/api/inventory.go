package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ginsys/bronzeward/internal/clusterid"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/talos"
)

// Inventory (POST /clusters, POST /machines) and draft creation are T11 (§5): the key lock, the
// installation state FOR SHARE (which lookup takes), the effect, then the act and the record.

func clusterCreation() effectRoute {
	return effectRoute{action: "cluster.create", input: func() input { return &clusterInput{} }, effect: createCluster}
}

func machineInventory() effectRoute {
	return effectRoute{action: "machine.inventory", input: func() input { return &machineInput{} }, effect: inventoryMachine}
}

func draftCreation() effectRoute {
	return effectRoute{action: "draft.create", input: func() input { return &draftInput{} }, effect: createDraft}
}

// effectRoute is what a mutating route adds to its §9.2 row.
type effectRoute struct {
	action  string
	input   func() input
	prepare func(ctx context.Context, a *API, q *request) error // route.prepare
	// replayGuard is route.replayGuard.
	replayGuard func(ctx context.Context, db rowsQuerier, q *request) error
	effect      effectFunc
	keyed       string    // route.keyed
	scoped      bool      // route.scoped
	base        id.Prefix // route.base
	adopted     bool      // route.adopted
}

func (er effectRoute) on(rt *route) *route {
	rt.action, rt.input, rt.prepare, rt.effect, rt.keyed = er.action, er.input, er.prepare, er.effect, er.keyed
	rt.replayGuard = er.replayGuard
	if rt.scoped = er.scoped; rt.scoped {
		rt.query = append(rt.query, scopeQuery)
	}
	if rt.base = er.base; rt.base != "" {
		rt.query = append(rt.query, baseQuery)
	}
	if rt.adopted = er.adopted; rt.adopted {
		rt.query = append(rt.query, adoptedQuery)
	}
	return rt
}

// text checks a free-text member: present, not blank, at most max bytes of UTF-8, no control
// characters. Its errors name the member, never the value (§9.4).
func text(member, v string, max int) error {
	switch {
	case strings.TrimSpace(v) == "":
		return fmt.Errorf("%s must be given and not blank", member)
	case len(v) > max || !utf8.ValidString(v) || strings.ContainsFunc(v, isControl):
		return fmt.Errorf("%s must be at most %d bytes of text without control characters", member, max)
	}
	return nil
}

func isControl(r rune) bool { return r < 0x20 || (r >= 0x7f && r < 0xa0) }

type clusterInput struct {
	Name           string `json:"name"`
	Endpoint       string `json:"endpoint"`
	Contract       string `json:"contract"`
	TalosClusterID string `json:"talosClusterId"`
}

var (
	contractShape = regexp.MustCompile(`^v[0-9]{1,4}\.[0-9]{1,4}$`)
	endpointShape = regexp.MustCompile(`^https://[^/?#@\s\x00-\x1f\x7f]+$`)
	// hostShape is a DNS name (an IPv4 address included): dot-separated labels of letters, digits
	// and inner hyphens, each at most 63 bytes.
	hostShape = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)
)

func (in *clusterInput) check(*API) error {
	if err := text("name", in.Name, 128); err != nil {
		return err
	}
	if !validEndpoint(in.Endpoint) {
		return errors.New("endpoint must be https://<host>[:<port>], with no path, query, fragment or user information")
	}
	if !contractShape.MatchString(in.Contract) {
		return errors.New("contract must be a Talos contract minor, as v1.14")
	}
	supported, err := compile.SupportedContracts()
	if err != nil {
		return fmt.Errorf("the supported contracts are not known: %w", err)
	}
	if !slices.Contains(supported, in.Contract) {
		return fmt.Errorf("contract %s is not supported: this server renders only %s", in.Contract, strings.Join(supported, ", "))
	}
	if _, ok := clusterid.Canonical(in.TalosClusterID); !ok {
		return errors.New("talosClusterId must be the cluster ID `talosctl get info` prints: 32 bytes in padded base64, in the standard or the URL-safe alphabet (persistence-api.md §7.3)")
	}
	return nil
}

// nodeIDShape is a Talos node ID as `talosctl get identity` prints it: opaque printable ASCII
// without spaces, compared byte for byte and never normalised (persistence-api.md §7.3).
var nodeIDShape = regexp.MustCompile(`^[!-~]{1,128}$`)

// validEndpoint accepts the cluster's Kubernetes API endpoint as https://host[:port] only; the
// database's check is the same shape.
func validEndpoint(s string) bool {
	if len(s) > 512 || !endpointShape.MatchString(s) {
		return false
	}
	// url.Parse refuses a port that is not decimal. The authority itself is checked here: a DNS
	// name or a bracketed IPv6 address without a zone, then a port in range if there is a colon,
	// and nothing else, so that it rebuilds to exactly what was given.
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	h := u.Hostname()
	authority := h
	if strings.HasPrefix(u.Host, "[") {
		if !strings.Contains(h, ":") || net.ParseIP(h) == nil {
			return false
		}
		authority = "[" + h + "]"
	} else if len(h) > 253 || !hostShape.MatchString(h) {
		return false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
		authority += ":" + p
	}
	return u.Host == authority
}

type clusterBody struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Endpoint       string `json:"endpoint"`
	Contract       string `json:"contract"`
	TalosClusterID string `json:"talosClusterId"`
}

// createCluster records a cluster. The Talos cluster ID's unique index is §7.3's cluster key, met
// as the SMBIOS UUID's is in inventoryMachine: a second cluster from one secrets bundle is refused
// naming the first. The ID is recorded in its standard spelling whichever one the operator read,
// so the URL-safe spelling of a recorded ID names the same cluster.
func createCluster(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*clusterInput)
	clusterID, ok := clusterid.Canonical(in.TalosClusterID)
	if !ok {
		return result{}, errors.New("the Talos cluster ID passed the check and is no cluster ID")
	}
	b := clusterBody{ID: id.New(id.Cluster), Name: in.Name, Endpoint: in.Endpoint, Contract: in.Contract, TalosClusterID: clusterID}
	var inserted string
	err := tx.QueryRowContext(ctx, `INSERT INTO cluster (id, name, endpoint, contract, talos_cluster_id, created_at)
		VALUES ($1, $2, $3, $4, $5, now()) ON CONFLICT DO NOTHING RETURNING id`,
		b.ID, b.Name, b.Endpoint, b.Contract, b.TalosClusterID).Scan(&inserted)
	if errors.Is(err, sql.ErrNoRows) {
		var existing string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM cluster WHERE talos_cluster_id = $1`, b.TalosClusterID).Scan(&existing); err != nil {
			return result{}, err
		}
		return result{}, refuse(http.StatusConflict, "conflict", "a cluster with this Talos cluster ID is already recorded").with("cluster", existing)
	}
	if err != nil {
		return result{}, err
	}
	return result{status: http.StatusCreated, location: prefix + "/clusters/" + b.ID, body: b, subjects: []string{b.ID}}, nil
}

// machineInput carries exactly one identity key (persistence-api.md §7.3): the SMBIOS UUID when the
// machine reports one, otherwise its Talos node ID. Absent and null are the same.
type machineInput struct {
	Cluster       string  `json:"cluster"`
	SMBIOSUUID    *string `json:"smbiosUuid"`
	TalosNodeID   *string `json:"talosNodeId"`
	Serial        *string `json:"serial"`
	Name          *string `json:"name"`
	Platform      string  `json:"platform"`
	TalosEndpoint string  `json:"talosEndpoint"`
}

// platforms are the platform modes a machine's configuration validates in (compilation §6 step 8).
var platforms = map[string]bool{"metal": true, "container": true, "cloud": true}

var uuidShape = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (in *machineInput) check(*API) error {
	if id.MustHave(in.Cluster, id.Cluster) != nil {
		return errors.New("cluster must be a cl identifier")
	}
	switch {
	case (in.SMBIOSUUID == nil) == (in.TalosNodeID == nil):
		return errors.New("exactly one of smbiosUuid and talosNodeId is required (persistence-api.md §7.3)")
	case in.SMBIOSUUID != nil:
		// SMBIOS's nil and all-ones values are accepted as a UUID: each is recorded once (§7.3).
		u := strings.ToLower(*in.SMBIOSUUID)
		if !uuidShape.MatchString(u) {
			return errors.New("smbiosUuid must be a UUID in its 8-4-4-4-12 hexadecimal form")
		}
		in.SMBIOSUUID = &u
	case !nodeIDShape.MatchString(*in.TalosNodeID):
		return errors.New("talosNodeId must be the node ID `talosctl get identity` prints: 1 to 128 printable ASCII characters without spaces")
	}
	if in.Serial != nil {
		if err := text("serial", *in.Serial, 128); err != nil {
			return err
		}
	}
	if in.Name != nil {
		if err := machineName(*in.Name); err != nil {
			return err
		}
	}
	if !platforms[in.Platform] {
		return errors.New("platform must be metal, container or cloud (persistence-api.md §3.3)")
	}
	ep, err := talosEndpoint(in.TalosEndpoint)
	if err != nil {
		return err
	}
	in.TalosEndpoint = ep
	return nil
}

// talosEndpoint checks a machine's Talos endpoint and returns its stored form, host:port
// (persistence-api.md §3.3). The error never quotes the value.
func talosEndpoint(s string) (string, error) {
	if s == "" {
		return "", errors.New("talosEndpoint is required (persistence-api.md §3.3)")
	}
	ep, err := talos.ParseEndpoint(s)
	if err != nil {
		return "", errors.New("talosEndpoint must be an IP literal (an IPv6 literal in brackets) with an optional port from 1 to 65535")
	}
	return ep, nil
}

// hardware holds the machine's identity key, exactly one of the two non-null, and its serial.
type hardware struct {
	SMBIOSUUID  *string `json:"smbiosUuid"`
	TalosNodeID *string `json:"talosNodeId"`
	Serial      *string `json:"serial"`
}

// applied is the machine's Applied release and source, with that release's import base revision for
// the machine (§3.2): one row of release_machine, null only for a release that does not cover it.
type applied struct {
	Release    string  `json:"release"`
	Source     string  `json:"source"`
	ImportBase *string `json:"importBase"`
}

// observedBody is the Observed value of a machine (execution-recovery.md §1): the latest
// observation that read the configuration, and the release among Applied and Desired whose
// artifact it matched, null when it matched neither. The digest itself stays in the database
// (choice §17.38).
type observedBody struct {
	Observation string    `json:"observation"`
	At          time.Time `json:"at"`
	Release     *string   `json:"release"`
}

// runningTalos is the Talos version a machine answered, and when (API revision 74).
type runningTalos struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
}

// machineBody is §9.3's machine resource; openDrift is the machine's open drift record, or null.
// PendingConvergence states whether the Desired artifact differs from the Applied one; it names
// no digest (choice §17.38). FormOnly states that the Desired release's compiled configuration is
// pending and differs from the machine's adopted configuration in comments and encoding only.
// ContentEqual states that publication found the Desired release equal in content to the Applied
// one, with the same sources, so the machine is not pending on it (choice §17.87).
type machineBody struct {
	ID      string  `json:"id"`
	Cluster string  `json:"cluster"`
	Name    *string `json:"name"`
	// Role is the machine's Talos type, "controlplane" or "worker", as the document of the newest
	// import base revision written for it names it, published or not; null for a machine with no
	// import base, or where that one was imported before the role was stored or its document names
	// neither type or names two different types (API revision 14).
	Role               *string  `json:"role"`
	Hardware           hardware `json:"hardware"`
	Platform           string   `json:"platform"`
	TalosEndpoint      string   `json:"talosEndpoint"`
	Desired            *string  `json:"desired"`
	Applied            *applied `json:"applied"`
	PendingConvergence bool     `json:"pendingConvergence"`
	FormOnly           bool     `json:"formOnly"`
	ContentEqual       bool     `json:"contentEqual"`
	// The version numbers of §3.8: the Desired release's; what the machine runs, null where nothing
	// is Applied or where it runs what it was imported with, which RunsAsImported says.
	ShouldRunVersion *int `json:"shouldRunVersion"`
	RunsVersion      *int `json:"runsVersion"`
	RunsAsImported   bool `json:"runsAsImported"`
	// RunningTalos is the version the machine ran when a read last got it; null when none did.
	RunningTalos *runningTalos  `json:"runningTalos"`
	Observed     *observedBody  `json:"observed"`
	Frozen       bool           `json:"frozen"`
	ScopeState   string         `json:"scopeState"`
	OpenDrift    *openDriftBody `json:"openDrift"`
}

// inventoryMachine records a machine with its MachineState. The unique indexes on the SMBIOS UUID and
// the Talos node ID are §7.3's natural keys: a concurrent request for the same key waits on this
// one's uncommitted row, and whichever inserts second finds the committed machine and is refused
// naming it. A machine
// inventoried in recovery mode starts pre-restore unaccounted (§12.2; execution and recovery §7.4),
// read from the installation state this transaction holds FOR SHARE.
func inventoryMachine(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*machineInput)
	if err := clusterExists(ctx, tx, in.Cluster); err != nil {
		return result{}, err
	}
	b := machineBody{ID: id.New(id.Machine), Cluster: in.Cluster, Name: in.Name,
		Hardware: hardware{SMBIOSUUID: in.SMBIOSUUID, TalosNodeID: in.TalosNodeID, Serial: in.Serial},
		Platform: in.Platform, TalosEndpoint: in.TalosEndpoint, ScopeState: "normal"}
	if q.recovery {
		b.ScopeState = "pre-restore-unaccounted"
	}
	// No conflict target: a fresh identifier can meet three unique indexes, the two identity keys'
	// (the request carries exactly one key) and the machine's name within its cluster. Which one
	// stopped the insert is read afterwards, the identity key first: a recorded key is a `conflict`
	// naming that machine, and only when none holds it is the name another machine's (§3.5).
	var inserted string
	err := tx.QueryRowContext(ctx, `INSERT INTO machine (id, cluster, name, smbios_uuid, talos_node_id, serial, scope_state, talos_endpoint, platform, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now()) ON CONFLICT DO NOTHING RETURNING id`,
		b.ID, b.Cluster, in.Name, b.Hardware.SMBIOSUUID, b.Hardware.TalosNodeID, b.Hardware.Serial, b.ScopeState, b.TalosEndpoint, b.Platform).Scan(&inserted)
	if errors.Is(err, sql.ErrNoRows) {
		var existing, existingCluster string
		switch err := tx.QueryRowContext(ctx, `SELECT id, cluster FROM machine WHERE smbios_uuid = $1 OR talos_node_id = $2`,
			b.Hardware.SMBIOSUUID, b.Hardware.TalosNodeID).Scan(&existing, &existingCluster); {
		case err == nil:
			ref := refuse(http.StatusConflict, "conflict", "a machine with this identity key is already inventoried")
			// The machine is named only to a caller that may read its cluster (§10.6 "Other clusters' names").
			if readableBy(q).reads(existingCluster) {
				ref = ref.with("machine", existing)
			}
			return result{}, ref
		case !errors.Is(err, sql.ErrNoRows):
			return result{}, err
		}
		holder := ""
		if in.Name != nil {
			var err error
			if holder, err = nameHolder(ctx, tx, b.Cluster, *in.Name); err != nil {
				return result{}, err
			}
		}
		if holder == "" { // the holder renamed away after the insert was refused
			return result{}, nameRace()
		}
		return result{}, nameInUse(holder)
	}
	if err != nil {
		return result{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO machine_state (machine) VALUES ($1)`, b.ID); err != nil {
		return result{}, err
	}
	return result{status: http.StatusCreated, location: prefix + "/machines/" + b.ID, body: b, subjects: []string{b.ID}}, nil
}

// clusterExists refuses a cluster the database does not hold. No cluster is ever deleted (§3),
// so the answer holds for the rest of the transaction.
func clusterExists(ctx context.Context, tx *sql.Tx, cluster string) error {
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM cluster WHERE id = $1)`, cluster).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return refuse(http.StatusNotFound, "not-found", "no such cluster").with("cluster", cluster)
	}
	return nil
}

type draftInput struct {
	Cluster string `json:"cluster"`
	Title   string `json:"title"`
}

func (in *draftInput) check(*API) error {
	if id.MustHave(in.Cluster, id.Cluster) != nil {
		return errors.New("cluster must be a cl identifier")
	}
	return text("title", in.Title, 256)
}

type draftEntry struct {
	Kind     string `json:"kind"`
	Machine  string `json:"machine"`
	Revision string `json:"revision"`
}

// draftBody is §9.3's draft resource, with its title.
type draftBody struct {
	ID       string `json:"id"`
	Cluster  string `json:"cluster"`
	Title    string `json:"title"`
	State    string `json:"state"`
	Revision int    `json:"revision"`
	Entries  []any  `json:"entries"` // draftEntry, then sourceEntry values
}

var tokenEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// etagToken is the random part of a strong ETag, replaced on every write (§4.1, choice §17.2).
func etagToken() string {
	var b [16]byte
	rand.Read(b[:]) // never returns an error (crypto/rand, Go 1.24+)
	return tokenEncoding.EncodeToString(b[:])
}

func etag(revision int, token string) string { return `"` + strconv.Itoa(revision) + "-" + token + `"` }

func createDraft(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*draftInput)
	if err := clusterExists(ctx, tx, in.Cluster); err != nil {
		return result{}, err
	}
	b := draftBody{ID: id.New(id.Draft), Cluster: in.Cluster, Title: in.Title, State: "open", Revision: 1, Entries: []any{}}
	token := etagToken()
	if _, err := tx.ExecContext(ctx, `INSERT INTO draft (id, cluster, title, state, revision, etag_token, created_at)
		VALUES ($1, $2, $3, 'open', 1, $4, now())`, b.ID, b.Cluster, b.Title, token); err != nil {
		return result{}, err
	}
	return result{status: http.StatusCreated, location: prefix + "/drafts/" + b.ID, etag: etag(1, token), body: b, subjects: []string{b.ID}}, nil
}
